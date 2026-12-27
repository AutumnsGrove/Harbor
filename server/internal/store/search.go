// Keyword search over items_fts (phase 10): the FTS MATCH string is built by
// internal/search.Query, and every filter is a bound argument.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// SearchFilter narrows a keyword search. Lists OR within themselves; fields
// AND. After is inclusive, Before exclusive, on saved_at's date.
type SearchFilter struct {
	Kinds   []model.Kind
	Tags    []string
	Sources []model.Source
	After   string
	Before  string
}

// SearchHit is one keyword result with its FTS5 snippet (plain text, no markup).
type SearchHit struct {
	ID      string
	Snippet string
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

// canonicalTagName resolves a tag name or alias to the canonical spelling. A
// name that matches nothing stays as typed (it then matches zero hits); any
// other error is returned rather than degrading to an empty search.
func (s *Store) canonicalTagName(ctx context.Context, name string) (string, error) {
	var canonical string
	err := s.db.QueryRowContext(ctx, `
		SELECT t.name FROM tags t WHERE t.name = ?1
		UNION ALL
		SELECT t2.name FROM tag_aliases a JOIN tags t2 ON t2.id = a.tag_id WHERE a.alias = ?1
		LIMIT 1`, name).Scan(&canonical)
	if errors.Is(err, sql.ErrNoRows) {
		return name, nil
	}
	if err != nil {
		return "", fmt.Errorf("resolving tag %q: %w", name, err)
	}
	return canonical, nil
}

// searchFilterWhere builds the bound WHERE clauses for a SearchFilter, with i
// qualifying the items row. The caller's args slice is appended to.
func (s *Store) searchFilterWhere(ctx context.Context, f SearchFilter, args *[]any) ([]string, error) {
	var where []string
	if len(f.Kinds) > 0 {
		where = append(where, "i.kind IN ("+placeholders(len(f.Kinds))+")")
		for _, k := range f.Kinds {
			*args = append(*args, string(k))
		}
	}
	if len(f.Sources) > 0 {
		where = append(where, "i.source IN ("+placeholders(len(f.Sources))+")")
		for _, src := range f.Sources {
			*args = append(*args, string(src))
		}
	}
	if len(f.Tags) > 0 {
		names := make([]string, 0, len(f.Tags))
		for _, raw := range f.Tags {
			name := NormaliseTag(raw)
			if name == "" {
				continue
			}
			canonical, err := s.canonicalTagName(ctx, name)
			if err != nil {
				return nil, err
			}
			names = append(names, canonical)
		}
		if len(names) > 0 {
			where = append(where, "EXISTS (SELECT 1 FROM item_tags it JOIN tags t ON t.id = it.tag_id"+
				" WHERE it.item_id = i.id AND t.name IN ("+placeholders(len(names))+"))")
			for _, n := range names {
				*args = append(*args, n)
			}
		}
	}
	if strings.TrimSpace(f.After) != "" {
		where = append(where, "i.saved_at >= ?")
		*args = append(*args, strings.TrimSpace(f.After))
	}
	if strings.TrimSpace(f.Before) != "" {
		where = append(where, "i.saved_at < ?")
		*args = append(*args, strings.TrimSpace(f.Before))
	}
	return where, nil
}

// SearchFTS returns the keyword hits ordered by bm25 then id. An empty match
// is not an error. Filters are bound, never interpolated.
//
// The bm25 weights follow the FTS5 column order (title, summary, content_text,
// transcript_text, note, tags_text): a spoken transcript match ranks below a
// match in the page's own text (phase 7, plans/07 test 5), so a phrase said in
// a video never outranks the article that printed it.
func (s *Store) SearchFTS(ctx context.Context, match string, f SearchFilter, limit int) ([]SearchHit, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	args := []any{match}
	where := []string{"items_fts MATCH ?", "i.deleted_at IS NULL"}
	filterWhere, err := s.searchFilterWhere(ctx, f, &args)
	if err != nil {
		return nil, err
	}
	where = append(where, filterWhere...)
	args = append(args, limit)

	query := `SELECT i.id, snippet(items_fts, -1, '', '', ' … ', 18)
		FROM items_fts JOIN items i ON i.seq = items_fts.rowid
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY bm25(items_fts, 1.0, 1.0, 1.0, 0.1, 1.0, 1.0), i.id LIMIT ?`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("keyword search: %w", err)
	}
	defer rows.Close()
	var out []SearchHit
	for rows.Next() {
		var hit SearchHit
		if err := rows.Scan(&hit.ID, &hit.Snippet); err != nil {
			return nil, err
		}
		out = append(out, hit)
	}
	return out, rows.Err()
}

// FilterSearchIDs returns the ids that are live and satisfy the filter,
// preserving the caller's order. The vector list uses it before fusion so a
// filtered search never ranks items the filter excludes.
func (s *Store) FilterSearchIDs(ctx context.Context, ids []string, f SearchFilter) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(ids)+8)
	for _, id := range ids {
		args = append(args, id)
	}
	where := []string{"i.deleted_at IS NULL", "i.id IN (" + placeholders(len(ids)) + ")"}
	filterWhere, err := s.searchFilterWhere(ctx, f, &args)
	if err != nil {
		return nil, err
	}
	where = append(where, filterWhere...)
	rows, err := s.db.QueryContext(ctx,
		`SELECT i.id FROM items i WHERE `+strings.Join(where, " AND "), args...)
	if err != nil {
		return nil, fmt.Errorf("filtering search ids: %w", err)
	}
	defer rows.Close()
	keep := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		keep[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if keep[id] {
			out = append(out, id)
		}
	}
	return out, nil
}

// ItemsByIDs reads items in one query; the caller restores its own order (the
// search ranking). Unknown ids are simply absent.
func (s *Store) ItemsByIDs(ctx context.Context, ids []string) (map[string]model.Item, error) {
	out := make(map[string]model.Item, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+itemColumns+` FROM items WHERE deleted_at IS NULL AND id IN (`+placeholders(len(ids))+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("reading search items: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out[item.ID] = item
	}
	return out, rows.Err()
}
