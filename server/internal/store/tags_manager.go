// The tag manager's write half (phase 9, J5): rename, merge and delete, each
// transactional and each refreshing items.tags_text and the FTS row for every
// affected item. Normalise -> resolve alias -> reuse canonical -> insert stays
// in tags.go; these methods only move the canonical rows.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// ErrTagExists refuses a rename onto a name another tag (or alias) already
// holds: that is a merge, and doing it by accident is how two tags quietly
// become one.
var ErrTagExists = errors.New("store: a tag with that name already exists")

// ErrTagSelfMerge refuses merging a tag into itself: a client mistake, not an
// internal failure.
var ErrTagSelfMerge = errors.New("store: cannot merge a tag into itself")

// TagCount is one row of the tag manager: the canonical name and how many live
// items carry it.
type TagCount struct {
	ID    int64
	Name  string
	Count int
}

// TagCounts lists every tag, most-used first, ties by name.
func (s *Store) TagCounts(ctx context.Context) ([]TagCount, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.id, t.name, count(i.id) FROM tags t
		LEFT JOIN item_tags it ON it.tag_id = t.id
		LEFT JOIN items i ON i.id = it.item_id AND i.deleted_at IS NULL
		GROUP BY t.id, t.name
		ORDER BY count(i.id) DESC, t.name ASC`)
	if err != nil {
		return nil, fmt.Errorf("tag counts: %w", err)
	}
	defer rows.Close()
	var out []TagCount
	for rows.Next() {
		var tc TagCount
		if err := rows.Scan(&tc.ID, &tc.Name, &tc.Count); err != nil {
			return nil, err
		}
		out = append(out, tc)
	}
	return out, rows.Err()
}

// itemsWithTagTx reads the items carrying a tag, before any change, so the
// caller can retract the old FTS rows with their old values.
func itemsWithTagTx(ctx context.Context, tx *sql.Tx, tagID int64) ([]model.Item, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT `+itemColumns+` FROM items WHERE id IN (SELECT item_id FROM item_tags WHERE tag_id = ?)`, tagID)
	if err != nil {
		return nil, fmt.Errorf("items with tag %d: %w", tagID, err)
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

// refreshItemsAfterTagChange rewrites tags_text and the FTS row for every item
// whose tag links moved. Soft-deleted items are not in the index, so they only
// get the tags_text refresh.
func refreshItemsAfterTagChange(ctx context.Context, tx *sql.Tx, items []model.Item) error {
	for _, before := range items {
		if before.DeletedAt == nil {
			if err := ftsDelete(ctx, tx, before); err != nil {
				return err
			}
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
	}
	return nil
}

// tagNameTx reads a tag's name, or ErrNotFound.
func tagNameTx(ctx context.Context, tx *sql.Tx, id int64) (string, error) {
	var name string
	err := tx.QueryRowContext(ctx, `SELECT name FROM tags WHERE id = ?`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("reading tag %d: %w", id, err)
	}
	return name, nil
}

// RenameTag changes a canonical tag's spelling. It refuses a name another tag
// or alias already holds (use MergeTag), and refreshes tags_text and FTS for
// every item that carries it.
func (s *Store) RenameTag(ctx context.Context, id int64, newName string) (model.Tag, error) {
	name := NormaliseTag(newName)
	if name == "" {
		return model.Tag{}, errors.New("store: a tag needs a name")
	}
	var out model.Tag
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		current, err := tagNameTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if current == name {
			out = model.Tag{ID: id, Name: current}
			return nil
		}
		var other int64
		err = tx.QueryRowContext(ctx, `SELECT id FROM tags WHERE name = ?`, name).Scan(&other)
		if err == nil && other != id {
			return ErrTagExists
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("checking tag name %q: %w", name, err)
		}
		var aliasTarget int64
		err = tx.QueryRowContext(ctx, `SELECT tag_id FROM tag_aliases WHERE alias = ?`, name).Scan(&aliasTarget)
		if err == nil && aliasTarget != id {
			return ErrTagExists
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("checking tag alias %q: %w", name, err)
		}

		items, err := itemsWithTagTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tags SET name = ? WHERE id = ?`, name, id); err != nil {
			if isUniqueViolation(err) {
				return ErrTagExists
			}
			return fmt.Errorf("renaming tag %d to %q: %w", id, name, err)
		}
		if err := refreshItemsAfterTagChange(ctx, tx, items); err != nil {
			return err
		}
		out = model.Tag{ID: id, Name: name}
		return nil
	})
	return out, err
}

// MergeTag moves every item from one tag to another in one transaction, leaves
// the old spelling as an alias, and refreshes tags_text and FTS for the items
// that moved. Merging is idempotent: a retry whose source is already gone while
// the target still exists is a successful no-op, because the retry's work was
// already done by the first call.
func (s *Store) MergeTag(ctx context.Context, fromID, intoID int64) error {
	if fromID == intoID {
		return ErrTagSelfMerge
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		fromName, err := tagNameTx(ctx, tx, fromID)
		if errors.Is(err, ErrNotFound) {
			// The source is gone. If the target exists, this is a retry of a
			// merge that already landed (or a stale id): nothing left to move.
			if _, targetErr := tagNameTx(ctx, tx, intoID); targetErr != nil {
				return targetErr
			}
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tagNameTx(ctx, tx, intoID); err != nil {
			return err
		}
		items, err := itemsWithTagTx(ctx, tx, fromID)
		if err != nil {
			return err
		}

		// A manual link must stay manual when it lands on a tag the item already
		// has, and an AI link must not overwrite a manual one.
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO item_tags (item_id, tag_id, source)
			SELECT item_id, ?, source FROM item_tags WHERE tag_id = ?
			ON CONFLICT(item_id, tag_id) DO UPDATE SET source =
				CASE WHEN item_tags.source = 'manual' OR excluded.source = 'manual'
				     THEN 'manual' ELSE item_tags.source END`, intoID, fromID); err != nil {
			return fmt.Errorf("moving item links from tag %d to %d: %w", fromID, intoID, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM item_tags WHERE tag_id = ?`, fromID); err != nil {
			return fmt.Errorf("clearing links of tag %d: %w", fromID, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tag_aliases SET tag_id = ? WHERE tag_id = ?`, intoID, fromID); err != nil {
			return fmt.Errorf("repointing aliases of tag %d: %w", fromID, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO tag_aliases (alias, tag_id) VALUES (?, ?)
			 ON CONFLICT(alias) DO UPDATE SET tag_id = excluded.tag_id`, fromName, intoID); err != nil {
			return fmt.Errorf("leaving alias %q for tag %d: %w", fromName, intoID, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tags WHERE id = ?`, fromID); err != nil {
			return fmt.Errorf("deleting merged tag %d: %w", fromID, err)
		}
		return refreshItemsAfterTagChange(ctx, tx, items)
	})
}

// DeleteTag removes a tag and its links and aliases; the items stay. The
// items' tags_text and FTS rows are refreshed in the same transaction.
func (s *Store) DeleteTag(ctx context.Context, id int64) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tagNameTx(ctx, tx, id); err != nil {
			return err
		}
		items, err := itemsWithTagTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tags WHERE id = ?`, id); err != nil {
			return fmt.Errorf("deleting tag %d: %w", id, err)
		}
		return refreshItemsAfterTagChange(ctx, tx, items)
	})
}

// TagCount is how many live items carry one tag.
func (s *Store) TagCount(ctx context.Context, tagID int64) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `
		SELECT count(*) FROM item_tags it
		JOIN items i ON i.id = it.item_id AND i.deleted_at IS NULL
		WHERE it.tag_id = ?`, tagID).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting tag %d: %w", tagID, err)
	}
	return n, nil
}

// NormaliseTagName is exported for the HTTP handler's own validation message;
// the value is the same canonical spelling the write path uses.
func NormaliseTagName(raw string) string { return NormaliseTag(strings.TrimSpace(raw)) }
