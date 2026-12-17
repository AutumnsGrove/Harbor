// Cover feels (phase 15, plans/15-something-to-look-at.md): the backfill's
// selection and write, plus the cost average the dry run estimates with.
package store

import (
	"context"
	"fmt"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// needingFeelWhere is the one definition of "will draw a feel": live and
// ready, no stored pick yet, not a text card (note, tweet) or a photo (image),
// no og:image/cover in og_json, and no uploaded media row. Covered items are
// skipped so the dry-run count and the paid calls are only rows the UI shows.
const needingFeelWhere = `
	state = 'ready' AND deleted_at IS NULL AND cover_feel = ''
	AND kind NOT IN ('note', 'tweet', 'image')
	AND (CASE WHEN json_valid(og_json)
		THEN COALESCE(TRIM(json_extract(og_json, '$.image')), '') = ''
		 AND COALESCE(TRIM(json_extract(og_json, '$.cover')), '') = ''
		ELSE 1 END)
	AND NOT EXISTS (SELECT 1 FROM media m WHERE m.item_id = items.id)`

// CountNeedingFeel counts the items `harbor feel` would ask about. It reads the
// same predicate as ItemsNeedingFeel, so the dry run and the real run agree.
func (s *Store) CountNeedingFeel(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM items WHERE `+needingFeelWhere).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting items needing a cover feel: %w", err)
	}
	return n, nil
}

// ItemsNeedingFeel returns up to limit rows that will draw a feel, newest saved
// first. limit <= 0 means every row.
func (s *Store) ItemsNeedingFeel(ctx context.Context, limit int) ([]model.Item, error) {
	query := `SELECT ` + itemColumns + ` FROM items WHERE ` + needingFeelWhere +
		` ORDER BY saved_at DESC, seq DESC`
	args := []any{}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing items needing a cover feel: %w", err)
	}
	defer rows.Close()
	var out []model.Item
	for rows.Next() {
		item, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// SetCoverFeel writes the model's pick only when the row has none: the first
// answer sticks and a person's pick on the item page is never overwritten. It
// reports whether a row was written.
func (s *Store) SetCoverFeel(ctx context.Context, id string, feel model.Feel) (bool, error) {
	if !feel.Valid() {
		return false, fmt.Errorf("store: %q is not a cover feel", feel)
	}
	result, err := s.db.ExecContext(ctx,
		`UPDATE items SET cover_feel = ? WHERE id = ? AND deleted_at IS NULL AND cover_feel = ''`,
		string(feel), id)
	if err != nil {
		return false, fmt.Errorf("setting cover feel for %s: %w", id, err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("setting cover feel for %s: %w", id, err)
	}
	return n > 0, nil
}

// UsageMeanCost returns the mean recorded cost per call for one surface and how
// many calls stand behind it. `harbor feel`'s dry run uses the `feel` mean once
// calls exist and falls back to `classify` before the first one.
func (s *Store) UsageMeanCost(ctx context.Context, surface string) (mean float64, calls int, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT COALESCE(AVG(cost_usd), 0), count(*) FROM usage_calls WHERE surface = ?`, surface).
		Scan(&mean, &calls)
	if err != nil {
		return 0, 0, fmt.Errorf("reading mean %s cost: %w", surface, err)
	}
	return mean, calls, nil
}
