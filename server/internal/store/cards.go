// Card reads: an item without its article text. Every list in the app (Home, a
// Space, search results, Recently deleted, Needs attention) draws cards, and a
// card shows nothing from the three text columns, which are nearly all of a
// library's bytes. The items_card index (0013) holds the rest of the row, so
// these reads never touch the table.
package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// cardColumns is itemColumns with the three texts read as empty, so scanItem
// serves both and the two cannot drift apart.
var cardColumns = strings.NewReplacer(
	"content_text", "''", "content_md", "''", "transcript_text", "''",
).Replace(itemColumns)

// fromCards pins the covering index. Without statistics the planner prefers the
// rowid lookup, which reads the row; with INDEXED BY a missing index is an error
// a test sees rather than a slow page nobody can explain.
const fromCards = ` FROM items INDEXED BY items_card `

// GetCard is GetItem without the article text.
func (s *Store) GetCard(ctx context.Context, id string) (model.Item, error) {
	return scanItemRow(s.db.QueryRowContext(ctx,
		`SELECT `+cardColumns+fromCards+`WHERE seq = (SELECT seq FROM items WHERE id = ?)`, id))
}

// listCards reads one page of cards, newest saved first. The page is chosen from
// the narrow indexes first and only its rows are then read; where is trusted SQL
// over items and args its bound values.
func (s *Store) listCards(ctx context.Context, where []string, args []any, limit int) ([]model.Item, error) {
	page := `SELECT seq FROM items`
	if len(where) > 0 {
		page += ` WHERE ` + strings.Join(where, " AND ")
	}
	page += ` ORDER BY saved_at DESC, seq DESC LIMIT ?`
	return s.queryCards(ctx, limit, `SELECT `+cardColumns+fromCards+
		`WHERE seq IN (`+page+`) ORDER BY saved_at DESC, seq DESC`, append(append([]any{}, args...), limit)...)
}

func (s *Store) queryCards(ctx context.Context, sizeHint int, query string, args ...any) ([]model.Item, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing items: %w", err)
	}
	defer rows.Close()
	items := make([]model.Item, 0, sizeHint)
	for rows.Next() {
		item, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
