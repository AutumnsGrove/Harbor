// Needs attention: items whose enrichment gave up. It reads the item rows, not
// the logs, so a restart does not hide a failure (design.md §6).
//
// Phase 14 (plans/14-quiet-chrome.md): a failure can be dismissed without
// changing its state — dismissed rows leave the list and the count, and a retry
// or a new failure clears the dismissal.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// AttentionRetryCap is how many failures "Retry all" re-queues in one press
// (plans/14-quiet-chrome.md): the rest stay waiting and the caller reports them.
const AttentionRetryCap = 200

// AttentionPageDefault and AttentionPageMax cap one page of the list; the badge
// uses FailedCount, not the page length.
const (
	AttentionPageDefault = 100
	AttentionPageMax     = 200
)

// FailedItems is the Needs attention list: undismissed failed, live items,
// newest saved first.
func (s *Store) FailedItems(ctx context.Context, limit int) ([]model.Item, error) {
	if limit <= 0 {
		limit = AttentionPageDefault
	}
	if limit > AttentionPageMax {
		limit = AttentionPageMax
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+itemColumns+` FROM items
		WHERE state = 'failed' AND deleted_at IS NULL AND attention_dismissed_at IS NULL
		ORDER BY saved_at DESC, seq DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("failed items: %w", err)
	}
	defer rows.Close()

	items := make([]model.Item, 0, limit)
	for rows.Next() {
		item, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// FailedCount counts every undismissed failure, so the hazard badge and the
// dry runs do not depend on how many fit in one page.
func (s *Store) UndismissedFailedCount(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM items
		WHERE state = 'failed' AND deleted_at IS NULL AND attention_dismissed_at IS NULL`).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting failed items: %w", err)
	}
	return n, nil
}

// DismissAttention hides one failed save from Needs attention. The row stays
// failed; a retry or a new failure clears the column again.
func (s *Store) DismissAttention(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE items
		SET attention_dismissed_at = COALESCE(attention_dismissed_at, ?)
		WHERE id = ? AND deleted_at IS NULL AND state = 'failed'`, Stamp(time.Now().UTC()), id)
	if err != nil {
		return fmt.Errorf("dismissing %s: %w", id, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("dismissing %s: %w", id, err)
	}
	if affected > 0 {
		return nil
	}
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM items WHERE id = ? AND deleted_at IS NULL`, id).Scan(&exists); err != nil {
		return fmt.Errorf("dismissing %s: %w", id, err)
	}
	if exists == 0 {
		return ErrNotFound
	}
	// Not failed (already fixed, queued or ready): dismissing is a no-op.
	return nil
}

// DismissAllAttention dismisses every undismissed failure and reports how many.
func (s *Store) DismissAllAttention(ctx context.Context) (int, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE items
		SET attention_dismissed_at = ?
		WHERE state = 'failed' AND deleted_at IS NULL AND attention_dismissed_at IS NULL`, Stamp(time.Now().UTC()))
	if err != nil {
		return 0, fmt.Errorf("dismissing failed items: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("dismissing failed items: %w", err)
	}
	return int(n), nil
}

// RetryFailed re-queues up to limit undismissed failures, newest saved first.
// It returns how many were retried and how many undismissed failures are still
// waiting afterwards (the full remainder, not just what the probe saw), so the
// UI can say so when the cap bites.
func (s *Store) RetryFailed(ctx context.Context, limit int) (retried, remaining int, err error) {
	if limit <= 0 || limit > AttentionRetryCap {
		limit = AttentionRetryCap
	}
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		var waiting int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM items
			WHERE state = 'failed' AND deleted_at IS NULL AND attention_dismissed_at IS NULL`).Scan(&waiting); err != nil {
			return fmt.Errorf("counting failures to retry: %w", err)
		}
		rows, err := tx.QueryContext(ctx, `SELECT id FROM items
			WHERE state = 'failed' AND deleted_at IS NULL AND attention_dismissed_at IS NULL
			ORDER BY saved_at DESC, seq DESC LIMIT ?`, limit)
		if err != nil {
			return fmt.Errorf("selecting failures to retry: %w", err)
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, id := range ids {
			result, err := tx.ExecContext(ctx, `UPDATE items
				SET state = 'queued', attempts = 0, next_attempt_at = NULL, last_error = '', queue_mode = '',
				    attention_dismissed_at = NULL
				WHERE id = ? AND state = 'failed' AND deleted_at IS NULL`, id)
			if err != nil {
				return fmt.Errorf("retrying %s: %w", id, err)
			}
			if n, err := result.RowsAffected(); err == nil && n > 0 {
				retried++
			}
		}
		remaining = waiting - retried
		if remaining < 0 {
			remaining = 0
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return retried, remaining, nil
}

// ForceItem re-queues any live item for an explicit item-page fetch or
// summarize (plans/17). A queued or enriching row is left alone (changed is
// false) so a double tap does not reset work already in flight.
func (s *Store) ForceItem(ctx context.Context, id, mode string) (model.Item, bool, error) {
	if mode != model.QueueModeFetch && mode != model.QueueModeSummarize {
		return model.Item{}, false, fmt.Errorf("store: %q is not a queue mode", mode)
	}
	var out model.Item
	changed := false
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		item, err := getItemTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if item.DeletedAt != nil {
			return ErrDeletedItem
		}
		if item.Kind == model.KindImage && item.PromptVersion == model.ImageVersion {
			return ErrImageText
		}
		if item.State == model.StateQueued || item.State == model.StateEnriching {
			out = item
			return nil
		}
		now := time.Now().UTC()
		if _, err := tx.ExecContext(ctx, `UPDATE items
			SET state = 'queued', priority = 0, attempts = 0, next_attempt_at = NULL,
			    last_error = '', prompt_version = '', extract_error = '',
			    link_status = 'ok', last_checked_at = NULL, attention_dismissed_at = NULL,
			    queue_mode = ?, updated_at = ?
			WHERE id = ?`, mode, Stamp(now), id); err != nil {
			return fmt.Errorf("forcing %s: %w", id, err)
		}
		out, err = getItemTx(ctx, tx, id)
		changed = err == nil
		return err
	})
	if err != nil {
		return model.Item{}, false, err
	}
	return out, changed, nil
}

// RetryItem puts an item back in the queue immediately: attempts reset, no
// backoff, and the old reason cleared so a successful pass leaves no stale
// trace. It takes a *failed* item, and also a row filed without its page — a
// walled save, a dead link, or a video filed from its public listing — whose
// marker is a prompt_version distinct from a prompt's (design §6). That is how
// a wall that has since lifted is found out about, and why the marker, the
// reason and a 'dead' verdict are cleared here: a page that answers now is not
// a page that is still dead. A transcript that was not ok is made due again,
// so a video gets another chance at its captions instead of waiting out the
// freshness window. Retrying also clears a Needs attention dismissal: the
// failure is being asked about again.
//
// An ordinary ready item, or one already queued or enriching, is left alone —
// retrying a success would re-enrich it and overwrite a summary that already
// exists. A soft-deleted or missing item is ErrNotFound.
func (s *Store) RetryItem(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE items
		SET state = 'queued', attempts = 0, next_attempt_at = NULL, last_error = '', queue_mode = '',
		    attention_dismissed_at = NULL,
		    prompt_version = CASE WHEN state = 'failed' THEN prompt_version ELSE '' END,
		    extract_error = CASE WHEN state = 'failed' THEN extract_error ELSE '' END,
		    link_status = CASE WHEN state = 'failed' THEN link_status ELSE 'ok' END,
		    last_checked_at = CASE WHEN state = 'failed' THEN last_checked_at ELSE NULL END,
		    transcript_fetched_at = CASE WHEN transcript_state <> 'ok' THEN NULL ELSE transcript_fetched_at END
		WHERE id = ? AND deleted_at IS NULL
		  AND (state = 'failed' OR (state = 'ready' AND (prompt_version LIKE 'wall.%' OR prompt_version LIKE 'dead.%' OR prompt_version LIKE 'oembed.%')))`, id)
	if err != nil {
		return fmt.Errorf("retrying %s: %w", id, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("retrying %s: %w", id, err)
	}
	if affected == 0 {
		var exists int
		err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM items WHERE id = ? AND deleted_at IS NULL`, id).Scan(&exists)
		if err != nil {
			return fmt.Errorf("retrying %s: %w", id, err)
		}
		if exists == 0 {
			return ErrNotFound
		}
		// Queued, enriching or ready: already on its way or already done, so
		// retrying is a no-op rather than a re-enrichment.
		return nil
	}
	return nil
}
