// Space groups: the user-named headings on the Spaces list and the desktop
// drawer (phase 14, plans/14-quiet-chrome.md). Order is Position; deleting a
// group moves its Spaces to the first remaining group and never deletes a Space.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// DefaultSpaceGroupID is the group migration 0005 creates for every existing
// Space. The name is the owner's to change.
const DefaultSpaceGroupID = "spaces"

// spaceGroupNameMax caps a group name at 60 characters, the plan's limit.
const spaceGroupNameMax = 60

// ErrSpaceGroupNotFound is returned when a group id names no row.
var ErrSpaceGroupNotFound = errors.New("store: no such Space group")

// cleanSpaceGroupName trims, collapses whitespace and caps a group name.
func cleanSpaceGroupName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return "", errors.New("store: a Space group needs a name")
	}
	if runes := []rune(name); len(runes) > spaceGroupNameMax {
		name = string(runes[:spaceGroupNameMax])
	}
	return name, nil
}

// ListSpaceGroups returns every group ordered by position, then creation.
func (s *Store) ListSpaceGroups(ctx context.Context) ([]model.SpaceGroup, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, position, created_at FROM space_groups ORDER BY position, created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("listing Space groups: %w", err)
	}
	defer rows.Close()
	var out []model.SpaceGroup
	for rows.Next() {
		group, err := scanSpaceGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, group)
	}
	return out, rows.Err()
}

// GetSpaceGroup reads one group.
func (s *Store) GetSpaceGroup(ctx context.Context, id string) (model.SpaceGroup, error) {
	return scanSpaceGroup(s.db.QueryRowContext(ctx,
		`SELECT id, name, position, created_at FROM space_groups WHERE id = ?`, id))
}

// CreateSpaceGroup inserts a group at the end of the list.
func (s *Store) CreateSpaceGroup(ctx context.Context, name string) (model.SpaceGroup, error) {
	cleaned, err := cleanSpaceGroupName(name)
	if err != nil {
		return model.SpaceGroup{}, err
	}
	id := uuid.NewString()
	var out model.SpaceGroup
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		var next int
		if err := tx.QueryRowContext(ctx,
			`SELECT COALESCE(MAX(position) + 1, 0) FROM space_groups`).Scan(&next); err != nil {
			return fmt.Errorf("counting Space groups: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO space_groups (id, name, position) VALUES (?, ?, ?)`, id, cleaned, next); err != nil {
			return fmt.Errorf("creating Space group %q: %w", cleaned, err)
		}
		result, err := scanSpaceGroup(tx.QueryRowContext(ctx,
			`SELECT id, name, position, created_at FROM space_groups WHERE id = ?`, id))
		if err != nil {
			return err
		}
		out = result
		return nil
	})
	return out, err
}

// SpaceGroupPatch is an edit. A nil field is left alone; Position moves the
// group to that index and renumbers the list densely.
type SpaceGroupPatch struct {
	Name     *string
	Position *int
}

// UpdateSpaceGroup applies a patch in one transaction.
func (s *Store) UpdateSpaceGroup(ctx context.Context, id string, p SpaceGroupPatch) (model.SpaceGroup, error) {
	var out model.SpaceGroup
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := scanSpaceGroup(tx.QueryRowContext(ctx,
			`SELECT id, name, position, created_at FROM space_groups WHERE id = ?`, id)); err != nil {
			return err
		}
		if p.Name != nil {
			cleaned, err := cleanSpaceGroupName(*p.Name)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE space_groups SET name = ? WHERE id = ?`, cleaned, id); err != nil {
				return fmt.Errorf("renaming Space group %s: %w", id, err)
			}
		}
		if p.Position != nil {
			if err := moveSpaceGroupTx(ctx, tx, id, *p.Position); err != nil {
				return err
			}
		}
		result, err := scanSpaceGroup(tx.QueryRowContext(ctx,
			`SELECT id, name, position, created_at FROM space_groups WHERE id = ?`, id))
		if err != nil {
			return err
		}
		out = result
		return nil
	})
	return out, err
}

// moveSpaceGroupTx moves one group to index want and renumbers every group
// densely 0..n-1, so reordering is a swap that can never leave duplicates.
func moveSpaceGroupTx(ctx context.Context, tx *sql.Tx, id string, want int) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM space_groups ORDER BY position, created_at, id`)
	if err != nil {
		return fmt.Errorf("ordering Space groups: %w", err)
	}
	var ids []string
	for rows.Next() {
		var gid string
		if err := rows.Scan(&gid); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, gid)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	from := -1
	for i, gid := range ids {
		if gid == id {
			from = i
			break
		}
	}
	if from < 0 {
		return ErrSpaceGroupNotFound
	}
	if want < 0 {
		want = 0
	}
	if want > len(ids)-1 {
		want = len(ids) - 1
	}
	if want != from {
		moved := ids[from]
		ids = append(ids[:from], ids[from+1:]...)
		ids = append(ids[:want], append([]string{moved}, ids[want:]...)...)
	}
	for i, gid := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE space_groups SET position = ? WHERE id = ?`, i, gid); err != nil {
			return fmt.Errorf("reordering Space groups: %w", err)
		}
	}
	return nil
}

// DeleteSpaceGroup removes a group and moves its Spaces to the first remaining
// group in position order, or ungroups them when it was the only group. No
// Space is deleted: the two writes share one transaction.
func (s *Store) DeleteSpaceGroup(ctx context.Context, id string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := scanSpaceGroup(tx.QueryRowContext(ctx,
			`SELECT id, name, position, created_at FROM space_groups WHERE id = ?`, id)); err != nil {
			return err
		}
		var dest sql.NullString
		err := tx.QueryRowContext(ctx,
			`SELECT id FROM space_groups WHERE id <> ? ORDER BY position, created_at, id LIMIT 1`, id).Scan(&dest)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("finding a Space group to move into: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE spaces SET group_id = ? WHERE group_id = ?`, dest, id); err != nil {
			return fmt.Errorf("moving Spaces out of group %s: %w", id, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM space_groups WHERE id = ?`, id); err != nil {
			return fmt.Errorf("deleting Space group %s: %w", id, err)
		}
		return nil
	})
}

func scanSpaceGroup(row rowScanner) (model.SpaceGroup, error) {
	var (
		group   model.SpaceGroup
		created string
	)
	err := row.Scan(&group.ID, &group.Name, &group.Position, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return model.SpaceGroup{}, ErrSpaceGroupNotFound
	}
	if err != nil {
		return model.SpaceGroup{}, err
	}
	if group.CreatedAt, err = parseStamp(created); err != nil {
		return model.SpaceGroup{}, fmt.Errorf("Space group %s created_at: %w", group.ID, err)
	}
	return group, nil
}
