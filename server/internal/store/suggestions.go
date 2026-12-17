// Space suggestions: AI-assisted patterns never create a Space on their own.
// A suggestion row is offered in Spaces; accepting turns it into an auto Space,
// dismissing remembers the rule fingerprint so the nightly pass does not offer
// it again.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"time"

	"github.com/google/uuid"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// SpaceSuggestion is one pending idea from the nightly pass.
type SpaceSuggestion struct {
	ID          string
	Fingerprint string
	Label       string
	RuleJSON    string
	State       string
	CreatedAt   string
}

// AddSpaceSuggestion inserts a pending suggestion; a fingerprint already seen
// (pending, accepted or dismissed) is left alone and reports false.
func (s *Store) AddSpaceSuggestion(ctx context.Context, fingerprint, label, ruleJSON string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO space_suggestions (id, fingerprint, label, rule_json, state)
		VALUES (?, ?, ?, ?, 'pending') ON CONFLICT(fingerprint) DO NOTHING`,
		uuid.NewString(), fingerprint, label, ruleJSON)
	if err != nil {
		return false, fmt.Errorf("adding a Space suggestion: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// PendingSuggestions lists the suggestions waiting for an accept or a dismiss.
func (s *Store) PendingSuggestions(ctx context.Context) ([]SpaceSuggestion, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, fingerprint, label, rule_json, state, created_at FROM space_suggestions
		 WHERE state = 'pending' ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("listing Space suggestions: %w", err)
	}
	defer rows.Close()
	var out []SpaceSuggestion
	for rows.Next() {
		var sg SpaceSuggestion
		if err := rows.Scan(&sg.ID, &sg.Fingerprint, &sg.Label, &sg.RuleJSON, &sg.State, &sg.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, sg)
	}
	return out, rows.Err()
}

// SuggestionFingerprints is every fingerprint the store has already recorded
// (pending, accepted or dismissed), so the detector can leave them out before
// applying its cap.
func (s *Store) SuggestionFingerprints(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT fingerprint FROM space_suggestions`)
	if err != nil {
		return nil, fmt.Errorf("reading Space suggestion fingerprints: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var fp string
		if err := rows.Scan(&fp); err != nil {
			return nil, err
		}
		out[fp] = true
	}
	return out, rows.Err()
}

// DismissSuggestion marks one dismissed; the fingerprint stays, so it is not
// offered again.
func (s *Store) DismissSuggestion(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE space_suggestions SET state = 'dismissed' WHERE id = ? AND state = 'pending'`, id)
	if err != nil {
		return fmt.Errorf("dismissing a Space suggestion: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AcceptSuggestion creates the auto Space the suggestion described, named by
// the user, and marks the suggestion accepted — one transaction.
func (s *Store) AcceptSuggestion(ctx context.Context, id, name string) (model.Space, error) {
	var space model.Space
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var label, ruleJSON, state string
		err := tx.QueryRowContext(ctx,
			`SELECT label, rule_json, state FROM space_suggestions WHERE id = ?`, id).Scan(&label, &ruleJSON, &state)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("reading a Space suggestion: %w", err)
		}
		if state != "pending" {
			return ErrNotFound
		}
		newID := uuid.NewString()
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO spaces (id, name, kind, rule_json) VALUES (?, ?, 'auto', ?)`,
			newID, name, ruleJSON); err != nil {
			return fmt.Errorf("creating the suggested Space: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE space_suggestions SET state = 'accepted' WHERE id = ?`, id); err != nil {
			return fmt.Errorf("accepting the Space suggestion: %w", err)
		}
		space, err = scanSpace(tx.QueryRowContext(ctx,
			`SELECT id, slug, name, kind, rule_json, created_at FROM spaces WHERE id = ?`, newID))
		return err
	})
	return space, err
}

// RecentTagCounts returns tags carried by at least min live items saved since
// the cutoff, most-used first — the nightly detector's input.
func (s *Store) RecentTagCounts(ctx context.Context, since time.Time, min int) ([]TagCount, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.id, t.name, count(i.id) FROM tags t
		JOIN item_tags it ON it.tag_id = t.id
		JOIN items i ON i.id = it.item_id AND i.deleted_at IS NULL AND i.saved_at >= ?
		GROUP BY t.id, t.name
		HAVING count(i.id) >= ?
		ORDER BY count(i.id) DESC, t.name ASC LIMIT 200`, Stamp(since), min)
	if err != nil {
		return nil, fmt.Errorf("recent tag counts: %w", err)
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

// KindCount is one kind's recent tally.
type KindCount struct {
	Kind  model.Kind
	Count int
}

// RecentKindCounts returns the kinds carried by at least min live items saved
// since the cutoff, most-used first.
func (s *Store) RecentKindCounts(ctx context.Context, since time.Time, min int) ([]KindCount, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT kind, count(*) FROM items
		WHERE deleted_at IS NULL AND saved_at >= ?
		GROUP BY kind HAVING count(*) >= ?
		ORDER BY count(*) DESC, kind ASC LIMIT 200`, Stamp(since), min)
	if err != nil {
		return nil, fmt.Errorf("recent kind counts: %w", err)
	}
	defer rows.Close()
	var out []KindCount
	for rows.Next() {
		var kc KindCount
		var kind string
		if err := rows.Scan(&kind, &kc.Count); err != nil {
			return nil, err
		}
		kc.Kind = model.Kind(kind)
		out = append(out, kc)
	}
	return out, rows.Err()
}
