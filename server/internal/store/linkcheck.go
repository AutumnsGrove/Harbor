package store

import (
	"context"
	"fmt"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// Link check bookkeeping (phase 11, design §11): the staggered re-fetch of
// older saved links. These methods own the selection, the per-day cap count and
// the verdict write; the linkcheck package owns the fetch, the text hash and
// the transition rules.

// DueLinkChecks returns ready URL items older than savedBefore and not checked
// since checkedBefore, in a stable order: never-checked first, then oldest
// checked, then oldest saved, then seq. Stamping each item as it is checked
// makes the next pass (or a restart after a crash) pick up exactly where the
// last one stopped.
func (s *Store) DueLinkChecks(ctx context.Context, savedBefore, checkedBefore time.Time, limit int) ([]model.Item, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+itemColumns+`
		FROM items
		WHERE deleted_at IS NULL
		  AND url IS NOT NULL AND trim(url) <> ''
		  AND state = 'ready'
		  AND saved_at <= ?
		  AND (last_checked_at IS NULL OR last_checked_at <= ?)
		ORDER BY COALESCE(last_checked_at, '') ASC, saved_at ASC, seq ASC
		LIMIT ?`, Stamp(savedBefore), Stamp(checkedBefore), limit)
	if err != nil {
		return nil, fmt.Errorf("listing due link checks: %w", err)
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

// CountLinkChecksBetween counts items whose last_checked_at falls in [start,
// end). The checker spends its <=50/day cap from this count, so a restart
// midday cannot reset the budget.
func (s *Store) CountLinkChecksBetween(ctx context.Context, start, end time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM items WHERE last_checked_at IS NOT NULL AND last_checked_at >= ? AND last_checked_at < ?`,
		Stamp(start), Stamp(end)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("counting link checks for the day: %w", err)
	}
	return n, nil
}

// ApplyLinkCheck writes one verdict and its check time, and advances the
// observed-text baseline when observedHash is non-empty (a 2xx with readable
// text). It deliberately leaves updated_at (the edit clock), content_text, the
// archive row and the item's state alone: a checker run is not an edit and a
// dead page keeps the archive it has.
func (s *Store) ApplyLinkCheck(ctx context.Context, itemID, status, observedHash string, now time.Time) error {
	switch status {
	case model.LinkOK, model.LinkDead, model.LinkError:
	default:
		return fmt.Errorf("store: %q is not a link status", status)
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE items SET link_status = ?, last_checked_at = ?,
		  last_text_hash = CASE WHEN ? <> '' THEN ? ELSE last_text_hash END
		WHERE id = ? AND deleted_at IS NULL`,
		status, Stamp(now.UTC()), observedHash, observedHash, itemID)
	if err != nil {
		return fmt.Errorf("recording link check for %s: %w", itemID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		// The row was purged or soft-deleted while the check was in flight.
		return ErrNotFound
	}
	return nil
}
