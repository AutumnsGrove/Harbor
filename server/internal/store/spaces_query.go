// Spaces beyond what an import needs: CRUD, rule evaluation, membership and the
// embedding scan that `similar_to_item` resolves through (phase 9).
package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/google/uuid"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// ErrSystemSpace refuses deleting or renaming a seeded system Space: the slug
// is what the composer and the import look for.
var ErrSystemSpace = errors.New("store: a system Space cannot be changed this way")

// ErrNotManual refuses a membership edit on a rule-driven Space: an auto Space
// chooses its members by rule, and a pinned item would contradict that rule.
var ErrNotManual = errors.New("store: only manual Spaces take membership by hand")

// SpacePatch is an edit. A nil field is left alone.
type SpacePatch struct {
	Name     *string
	Kind     *model.SpaceKind
	RuleJSON *string
}

// ListSpaces returns every Space, system ones included, in creation order.
func (s *Store) ListSpaces(ctx context.Context) ([]model.Space, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, slug, name, kind, rule_json, created_at FROM spaces ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("listing spaces: %w", err)
	}
	defer rows.Close()
	var out []model.Space
	for rows.Next() {
		space, err := scanSpace(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, space)
	}
	return out, rows.Err()
}

// CreateSpace inserts a Space. The rule is the caller's to validate; the store
// keeps the JSON as written.
func (s *Store) CreateSpace(ctx context.Context, name string, kind model.SpaceKind, ruleJSON string) (model.Space, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return model.Space{}, errors.New("store: a Space needs a name")
	}
	if !kind.Valid() {
		return model.Space{}, fmt.Errorf("store: %q is not a Space kind", kind)
	}
	if strings.TrimSpace(ruleJSON) == "" {
		ruleJSON = "{}"
	}
	id := uuid.NewString()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO spaces (id, name, kind, rule_json) VALUES (?, ?, ?, ?)`,
		id, name, string(kind), ruleJSON); err != nil {
		return model.Space{}, fmt.Errorf("creating Space %q: %w", name, err)
	}
	return s.spaceByID(ctx, id)
}

// GetSpace reads one Space by id.
func (s *Store) GetSpace(ctx context.Context, id string) (model.Space, error) {
	return s.spaceByID(ctx, id)
}

// UpdateSpace applies a patch. System Spaces keep their name and kind; their
// rule may still be adjusted where it makes sense to the caller.
func (s *Store) UpdateSpace(ctx context.Context, id string, p SpacePatch) (model.Space, error) {
	var out model.Space
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		space, err := scanSpace(tx.QueryRowContext(ctx,
			`SELECT id, slug, name, kind, rule_json, created_at FROM spaces WHERE id = ?`, id))
		if err != nil {
			return err
		}
		if space.Slug != nil && (p.Name != nil || p.Kind != nil) {
			return ErrSystemSpace
		}
		if p.Name != nil {
			name := strings.TrimSpace(*p.Name)
			if name == "" {
				return errors.New("store: a Space needs a name")
			}
			space.Name = name
		}
		if p.Kind != nil {
			if !p.Kind.Valid() {
				return fmt.Errorf("store: %q is not a Space kind", *p.Kind)
			}
			space.Kind = *p.Kind
		}
		if p.RuleJSON != nil {
			space.RuleJSON = *p.RuleJSON
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE spaces SET name = ?, kind = ?, rule_json = ? WHERE id = ?`,
			space.Name, string(space.Kind), space.RuleJSON, id); err != nil {
			return fmt.Errorf("updating Space %s: %w", id, err)
		}
		out, err = scanSpace(tx.QueryRowContext(ctx,
			`SELECT id, slug, name, kind, rule_json, created_at FROM spaces WHERE id = ?`, id))
		return err
	})
	return out, err
}

// DeleteSpace removes a Space and its memberships; the items stay. A system
// Space (slug non-NULL) is refused rather than deleted out from under a save.
func (s *Store) DeleteSpace(ctx context.Context, id string) error {
	space, err := s.spaceByID(ctx, id)
	if err != nil {
		return err
	}
	if space.Slug != nil {
		return ErrSystemSpace
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM spaces WHERE id = ?`, id); err != nil {
		return fmt.Errorf("deleting Space %s: %w", id, err)
	}
	return nil
}

// SpaceMemberCount is the manual membership count.
func (s *Store) SpaceMemberCount(ctx context.Context, spaceID string) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM space_items si JOIN items i ON i.id = si.item_id
		 WHERE si.space_id = ? AND i.deleted_at IS NULL`, spaceID).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting items in Space %s: %w", spaceID, err)
	}
	return n, nil
}

// ListSpaceMembers pages a manual Space, newest saved first, matching the home
// grid's order.
func (s *Store) ListSpaceMembers(ctx context.Context, spaceID string, opts ListOptions) ([]model.Item, error) {
	where := []string{"deleted_at IS NULL", "id IN (SELECT item_id FROM space_items WHERE space_id = ?)"}
	return s.listItemsWhere(ctx, where, []any{spaceID}, opts)
}

// AddSpaceMember pins an item in a manual Space. It is idempotent and refuses
// rule-driven Spaces rather than storing a membership the rule would ignore.
func (s *Store) AddSpaceMember(ctx context.Context, spaceID, itemID string) error {
	space, err := s.spaceByID(ctx, spaceID)
	if err != nil {
		return err
	}
	if space.Kind != model.SpaceManual {
		return ErrNotManual
	}
	if _, err := s.GetItem(ctx, itemID); err != nil {
		return fmt.Errorf("filing unknown item %q in Space %q: %w", itemID, spaceID, err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO space_items (space_id, item_id) VALUES (?, ?)
		 ON CONFLICT(space_id, item_id) DO NOTHING`, spaceID, itemID); err != nil {
		return fmt.Errorf("filing %s in Space %s: %w", itemID, spaceID, err)
	}
	return nil
}

// RemoveSpaceMember unpins an item; removing one that is not pinned is a no-op.
func (s *Store) RemoveSpaceMember(ctx context.Context, spaceID, itemID string) error {
	space, err := s.spaceByID(ctx, spaceID)
	if err != nil {
		return err
	}
	if space.Kind != model.SpaceManual {
		return ErrNotManual
	}
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM space_items WHERE space_id = ? AND item_id = ?`, spaceID, itemID); err != nil {
		return fmt.Errorf("unfiling %s from Space %s: %w", itemID, spaceID, err)
	}
	return nil
}

// CountMatching counts live items satisfying a typed clause built by
// spaces.Rule.Where. The clause is never assembled here; an empty clause
// matches every live item.
func (s *Store) CountMatching(ctx context.Context, clause string, args []any) (int, error) {
	query := `SELECT count(*) FROM items WHERE deleted_at IS NULL`
	if strings.TrimSpace(clause) != "" {
		query += " AND (" + clause + ")"
	}
	var n int
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting matching items: %w", err)
	}
	return n, nil
}

// ListMatching pages the live items satisfying a typed clause, newest saved
// first like the home grid.
func (s *Store) ListMatching(ctx context.Context, clause string, args []any, opts ListOptions) ([]model.Item, error) {
	where := []string{"deleted_at IS NULL"}
	if strings.TrimSpace(clause) != "" {
		where = append(where, "("+clause+")")
	}
	return s.listItemsWhere(ctx, where, append([]any{}, args...), opts)
}

// listItemsWhere is the one paged query the home grid, a Space's grid and a
// manual Space's members share; only the WHERE differs.
func (s *Store) listItemsWhere(ctx context.Context, where []string, args []any, opts ListOptions) ([]model.Item, error) {
	limit := clampLimit(opts.Limit)
	bound := append([]any{}, args...)
	where = append([]string{}, where...)
	if opts.After != nil {
		where = append(where, "(saved_at < ? OR (saved_at = ? AND seq < ?))")
		bound = append(bound, Stamp(opts.After.SavedAt), Stamp(opts.After.SavedAt), opts.After.Seq)
	}
	query := `SELECT ` + itemColumns + ` FROM items WHERE ` + strings.Join(where, " AND ") +
		` ORDER BY saved_at DESC, seq DESC LIMIT ?`
	bound = append(bound, limit)
	rows, err := s.db.QueryContext(ctx, query, bound...)
	if err != nil {
		return nil, fmt.Errorf("listing items: %w", err)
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

// EmbeddingRow is one live item's vector, read for a similarity scan. Model is
// carried because vectors from two embedding models are not comparable even
// when their dimensions match.
type EmbeddingRow struct {
	ItemID string
	Model  string
	Vec    []float32
}

// AllEmbeddings reads every live item's vector. Phase 10's cache replaces this
// scan without touching the rule code; at this scale a full read is simpler
// than another index.
func (s *Store) AllEmbeddings(ctx context.Context) ([]EmbeddingRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT e.item_id, e.model, e.dims, e.vec FROM item_embeddings e
		 JOIN items i ON i.id = e.item_id WHERE i.deleted_at IS NULL`)
	if err != nil {
		return nil, fmt.Errorf("reading embeddings: %w", err)
	}
	defer rows.Close()
	var out []EmbeddingRow
	for rows.Next() {
		var (
			id    string
			model string
			dims  int
			blob  []byte
		)
		if err := rows.Scan(&id, &model, &dims, &blob); err != nil {
			return nil, err
		}
		if dims <= 0 || dims*4 != len(blob) {
			continue // a malformed vector cannot be compared, and is not this loop's to repair
		}
		vec := make([]float32, dims)
		for i := range vec {
			vec[i] = math.Float32frombits(binary.LittleEndian.Uint32(blob[i*4:]))
		}
		out = append(out, EmbeddingRow{ItemID: id, Model: model, Vec: vec})
	}
	return out, rows.Err()
}

// --- helpers ----------------------------------------------------------------

func clampLimit(limit int) int {
	if limit <= 0 {
		return defaultListLimit
	}
	if limit > maxListLimit {
		return maxListLimit
	}
	return limit
}

func scanSpace(row rowScanner) (model.Space, error) {
	var (
		space   model.Space
		slug    sql.NullString
		kind    string
		created string
	)
	err := row.Scan(&space.ID, &slug, &space.Name, &kind, &space.RuleJSON, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Space{}, ErrNotFound
	}
	if err != nil {
		return model.Space{}, err
	}
	if slug.Valid {
		space.Slug = &slug.String
	}
	space.Kind = model.SpaceKind(kind)
	if space.CreatedAt, err = parseStamp(created); err != nil {
		return model.Space{}, fmt.Errorf("space %s created_at: %w", space.ID, err)
	}
	return space, nil
}
