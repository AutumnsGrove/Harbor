// Bulk actions and hard deletes (phase 9, J3 + I4). Every batch is one
// transaction: the UI shows one result, so a half-applied batch would be a lie.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// MaxBulkBatch bounds one bulk request. It is also the UI's selection cap.
const MaxBulkBatch = 200

// MaxBulkRefresh is the cap on one Refresh batch: every item is a future model
// call, and 200 of them is a bill nobody confirmed (plans/09 Risks).
const MaxBulkRefresh = 50

// ErrEmptyBatch refuses an action with no ids.
var ErrEmptyBatch = errors.New("store: a bulk action needs at least one item")

// ErrBatchTooLarge refuses a batch over its cap before anything changes.
var ErrBatchTooLarge = errors.New("store: bulk batch is too large")

func checkBatch(ids []string) error {
	if len(ids) == 0 {
		return ErrEmptyBatch
	}
	if len(ids) > MaxBulkBatch {
		return fmt.Errorf("%w: at most %d items per batch", ErrBatchTooLarge, MaxBulkBatch)
	}
	return nil
}

// uniqueIDs drops duplicates while preserving order. A duplicated id would make
// the FTS retraction run twice on the same snapshot, which FTS5 treats as a
// corrupt index, and would over-report what changed.
func uniqueIDs(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func bulkItemsTx(ctx context.Context, tx *sql.Tx, ids []string) ([]model.Item, error) {
	items := make([]model.Item, 0, len(ids))
	for _, id := range ids {
		item, err := getItemTx(ctx, tx, id)
		if err != nil {
			return nil, fmt.Errorf("item %q: %w", id, err)
		}
		items = append(items, item)
	}
	return items, nil
}

// BulkDelete soft-deletes every item in the batch. Already-deleted items are
// skipped, so the count is what changed.
func (s *Store) BulkDelete(ctx context.Context, ids []string) (int, error) {
	ids = uniqueIDs(ids)
	if err := checkBatch(ids); err != nil {
		return 0, err
	}
	changed := 0
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		items, err := bulkItemsTx(ctx, tx, ids)
		if err != nil {
			return err
		}
		now := Stamp(time.Now().UTC())
		for _, item := range items {
			if item.DeletedAt != nil {
				continue
			}
			if err := ftsDelete(ctx, tx, item); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE items SET deleted_at = ? WHERE id = ?`, now, item.ID); err != nil {
				return fmt.Errorf("soft delete %s: %w", item.ID, err)
			}
			changed++
		}
		return nil
	})
	if err == nil && changed > 0 {
		s.notifyEmbeddingsRemoved(ids)
	}
	return changed, err
}

// BulkTag unions tags into every item in the batch through the same write path
// as the composer and the AI prompt, and refreshes tags_text + FTS per item.
func (s *Store) BulkTag(ctx context.Context, ids []string, names []string, source model.TagSource) (int, error) {
	ids = uniqueIDs(ids)
	if err := checkBatch(ids); err != nil {
		return 0, err
	}
	if !source.Valid() {
		return 0, fmt.Errorf("store: %q is not a tag source", source)
	}
	if len(names) == 0 {
		return 0, errors.New("store: a bulk tag action needs at least one tag")
	}
	changed := 0
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		items, err := bulkItemsTx(ctx, tx, ids)
		if err != nil {
			return err
		}
		for _, before := range items {
			if before.DeletedAt == nil {
				if err := ftsDelete(ctx, tx, before); err != nil {
					return err
				}
			}
			if _, err := ensureTagsTx(ctx, tx, before.ID, names, source); err != nil {
				return err
			}
			if err := refreshTagsText(ctx, tx, before.Seq); err != nil {
				return err
			}
			if before.DeletedAt == nil {
				fresh, err := getItemTx(ctx, tx, before.ID)
				if err != nil {
					return err
				}
				if err := ftsInsert(ctx, tx, fresh); err != nil {
					return err
				}
			}
			changed++
		}
		return nil
	})
	return changed, err
}

// BulkAddToSpace pins every item in a manual Space. A rule-driven Space refuses
// the batch, like a single pin does.
func (s *Store) BulkAddToSpace(ctx context.Context, ids []string, spaceID string) (int, error) {
	ids = uniqueIDs(ids)
	if err := checkBatch(ids); err != nil {
		return 0, err
	}
	changed := 0
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		space, err := scanSpace(tx.QueryRowContext(ctx,
			`SELECT `+spaceColumns+` FROM spaces WHERE id = ?`, spaceID))
		if err != nil {
			return err
		}
		if space.Kind != model.SpaceManual {
			return ErrNotManual
		}
		if _, err := bulkItemsTx(ctx, tx, ids); err != nil {
			return err
		}
		for _, id := range ids {
			res, err := tx.ExecContext(ctx,
				`INSERT INTO space_items (space_id, item_id) VALUES (?, ?)
				 ON CONFLICT(space_id, item_id) DO NOTHING`, spaceID, id)
			if err != nil {
				return fmt.Errorf("filing %s in Space %s: %w", id, spaceID, err)
			}
			if n, _ := res.RowsAffected(); n > 0 {
				changed++
			}
		}
		return nil
	})
	return changed, err
}

// BulkRefresh re-queues items for enrichment and, for URL items, queues a fresh
// priority archive job in the same transaction, capped at MaxBulkRefresh. An item
// already queued or enriching is skipped, so a second click does not double the
// jobs (and a batch larger than the cap is refused before anything changes).
func (s *Store) BulkRefresh(ctx context.Context, ids []string) (int, error) {
	ids = uniqueIDs(ids)
	if err := checkBatch(ids); err != nil {
		return 0, err
	}
	if len(ids) > MaxBulkRefresh {
		return 0, fmt.Errorf("%w: at most %d items per refresh batch", ErrBatchTooLarge, MaxBulkRefresh)
	}
	changed := 0
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		items, err := bulkItemsTx(ctx, tx, ids)
		if err != nil {
			return err
		}
		nowTime := time.Now().UTC()
		now := Stamp(nowTime)
		for _, item := range items {
			if item.DeletedAt != nil {
				continue
			}
			if item.State == model.StateQueued || item.State == model.StateEnriching {
				continue
			}
			// A local image item (image.v1) has no page or text to refresh, and
			// re-queueing it would clear the marker the text pipeline guards on.
			if item.Kind == model.KindImage && item.PromptVersion == model.ImageVersion {
				continue
			}
			// The same marker cleanup RetryItem does, so a ready wall or dead row
			// does not keep its badge after a successful refresh, and a failed row
			// keeps the reason it failed for. priority -1 is the settled bulk
			// backlog priority (open-questions N4): a refresh must not push old
			// items ahead of a freshly saved link.
			if _, err := tx.ExecContext(ctx, `UPDATE items
				SET state = 'queued', priority = -1, attempts = 0, last_error = '', queue_mode = '',
				    next_attempt_at = NULL, updated_at = ?,
				    prompt_version = CASE WHEN state = 'failed' THEN prompt_version ELSE '' END,
				    extract_error = CASE WHEN state = 'failed' THEN extract_error ELSE '' END,
				    link_status = CASE WHEN state = 'failed' THEN link_status ELSE 'ok' END,
				    last_checked_at = CASE WHEN state = 'failed' THEN last_checked_at ELSE NULL END
				WHERE id = ?`, now, item.ID); err != nil {
				return fmt.Errorf("re-queueing %s: %w", item.ID, err)
			}
			// A Refresh also re-archives a URL item in the same transaction: the
			// archive loop renders it at priority (a manual action never waits
			// on the scheduled browser budget), and the Worker's content-hash
			// rule keeps an unchanged page from rewriting R2 or the archive row.
			if item.URL != nil && strings.TrimSpace(*item.URL) != "" {
				if err := enqueueArchiveTx(ctx, tx, item.ID, false, nowTime); err != nil {
					return err
				}
			}
			changed++
		}
		return nil
	})
	return changed, err
}
