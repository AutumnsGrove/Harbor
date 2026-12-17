// Highlights: the imported ones, and the read the item page needs.
//
// Phase 8 owns anchored reader highlights. An imported highlight has no text to
// anchor against — the page has not been extracted yet, and the export does not
// say which paragraph it came from — so its anchor_json says only that it is
// imported and in what order. That is enough to render it beside the item and
// enough to re-import the file without duplicating or reordering anything.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/anchor"
	"github.com/AutumnsGrove/Harbor/server/internal/extract"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/google/uuid"
)

// ErrEmptyHighlightQuote is what CreateHighlight refuses: there is nothing to
// anchor to, and a highlight with no words is not a highlight.
var ErrEmptyHighlightQuote = errors.New("store: a highlight needs a quote")

// ErrUnknownHighlightColor is returned for a colour outside the four the
// palette has (amber, magenta, teal, blue).
var ErrUnknownHighlightColor = errors.New("store: not a highlight colour")

// importedAnchorSource is the anchor_json marker that separates the file's
// highlights from the owner's: a re-import may replace the former and never the
// latter.
const importedAnchorSource = "imported"

// importedAnchorJSON is what an imported highlight's anchor_json looks like.
// It is a fixed shape so that the store, not the caller, owns the format.
func importedAnchorJSON(index int) string {
	return fmt.Sprintf(`{"source":%q,"index":%d}`, importedAnchorSource, index)
}

// ReplaceImportedHighlights makes the item's imported highlights exactly quotes,
// in that order. Reader highlights are untouched (design.md §5: highlights are
// the part the owner cannot recreate, and that cuts both ways).
//
// It is idempotent in the strict sense: when the item already carries exactly
// these quotes, nothing is written and the rows keep their ids and timestamps,
// so importing the same file twice leaves the library identical.
func (s *Store) ReplaceImportedHighlights(ctx context.Context, itemID string, quotes []string) error {
	want := make([]string, 0, len(quotes))
	for _, quote := range quotes {
		if quote = strings.TrimSpace(quote); quote != "" {
			want = append(want, quote)
		}
	}

	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := getItemTx(ctx, tx, itemID); err != nil {
			return err
		}
		have, err := importedQuotesTx(ctx, tx, itemID)
		if err != nil {
			return err
		}
		if equalQuotes(have, want) {
			return nil
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM highlights WHERE item_id = ? AND json_extract(anchor_json, '$.source') = ?`,
			itemID, importedAnchorSource); err != nil {
			return fmt.Errorf("clearing imported highlights for %s: %w", itemID, err)
		}

		// The cell's order is the order they were highlighted in, and the
		// created_at stamps are what a read sorts on, so they carry the index.
		base := time.Now().UTC()
		for i, quote := range want {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO highlights (id, item_id, quote, note, color, anchor_json, detached, created_at)
				 VALUES (?, ?, ?, '', ?, ?, 0, ?)`,
				uuid.NewString(), itemID, quote, string(model.ColorAmber), importedAnchorJSON(i),
				Stamp(base.Add(time.Duration(i)*time.Microsecond))); err != nil {
				return fmt.Errorf("inserting imported highlight %d for %s: %w", i, itemID, err)
			}
		}
		return nil
	})
}

// HighlightsForItem is the item page's read, in the order they were made.
func (s *Store) HighlightsForItem(ctx context.Context, itemID string) ([]model.Highlight, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+highlightColumns+`
		FROM highlights WHERE item_id = ?
		ORDER BY created_at, COALESCE(json_extract(anchor_json, '$.index'), 0), id`, itemID)
	if err != nil {
		return nil, fmt.Errorf("highlights for %s: %w", itemID, err)
	}
	defer rows.Close()

	var out []model.Highlight
	for rows.Next() {
		highlight, err := scanHighlight(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, highlight)
	}
	return out, rows.Err()
}

// importedQuotesTx reads the imports' quotes in order; equalQuotes compares them
// to what a re-import would write.
func importedQuotesTx(ctx context.Context, tx *sql.Tx, itemID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT quote FROM highlights
		WHERE item_id = ? AND json_extract(anchor_json, '$.source') = ?
		ORDER BY created_at, COALESCE(json_extract(anchor_json, '$.index'), 0), id`,
		itemID, importedAnchorSource)
	if err != nil {
		return nil, fmt.Errorf("reading imported highlights for %s: %w", itemID, err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var quote string
		if err := rows.Scan(&quote); err != nil {
			return nil, err
		}
		out = append(out, quote)
	}
	return out, rows.Err()
}

func equalQuotes(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// HighlightInput is what the reader sends when the owner highlights a
// selection: the quote, the context either side, which occurrence it was, and
// the colour. Note and Lang are optional; an empty colour is amber.
type HighlightInput struct {
	Quote   string
	Prefix  string
	Suffix  string
	Ordinal int
	Color   model.HighlightColor
	Note    string
	Lang    string
}

// HighlightPatch is what the annotation editor sends. A nil field is left as
// it is; Note pointing at "" clears the annotation.
type HighlightPatch struct {
	Note  *string
	Color *model.HighlightColor
}

// CreateHighlight anchors one selection against the item's current reader text
// and stores it.
//
// A quote that is in the text is stored with its rewritten anchor: the
// normalised quote, the real context and ordinal of the occurrence it matched,
// and the current version hash. A quote that is not — the extraction changed
// between the reader rendering and the save — is still stored, marked detached,
// because losing the owner's selection is worse than a detached highlight
// (plans/08 test 6).
func (s *Store) CreateHighlight(ctx context.Context, itemID string, in HighlightInput) (model.Highlight, error) {
	if anchor.Normalise(in.Quote) == "" {
		return model.Highlight{}, ErrEmptyHighlightQuote
	}
	if in.Color == "" {
		in.Color = model.ColorAmber
	}
	if !in.Color.Valid() {
		return model.Highlight{}, ErrUnknownHighlightColor
	}

	var out model.Highlight
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		item, err := getItemTx(ctx, tx, itemID)
		if err != nil {
			return err
		}
		if item.DeletedAt != nil {
			// A soft-deleted item is out of the library; the item page cannot be
			// showing it for highlighting.
			return ErrNotFound
		}

		reader := extract.RenderReader(item.ContentMD)
		built, err := anchor.Build(reader.Text, in.Quote, in.Prefix, in.Suffix, in.Ordinal, in.Lang)
		if err != nil {
			return fmt.Errorf("anchoring the highlight: %w", err)
		}
		res := anchor.Resolve(reader.Text, built)
		stored := built
		if res.Matched {
			stored = res.Anchor
		}
		raw, err := json.Marshal(stored)
		if err != nil {
			return fmt.Errorf("encoding the highlight anchor: %w", err)
		}

		created := model.Highlight{
			ID:         uuid.NewString(),
			ItemID:     itemID,
			Quote:      stored.Quote,
			Note:       strings.TrimSpace(in.Note),
			Color:      in.Color,
			AnchorJSON: string(raw),
			Detached:   !res.Matched,
			CreatedAt:  time.Now().UTC(),
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO highlights (id, item_id, quote, note, color, anchor_json, detached, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			created.ID, created.ItemID, created.Quote, created.Note, string(created.Color),
			created.AnchorJSON, boolInt(created.Detached), Stamp(created.CreatedAt)); err != nil {
			return fmt.Errorf("inserting a highlight for %s: %w", itemID, err)
		}
		out = created
		return nil
	})
	if err != nil {
		return model.Highlight{}, err
	}
	return out, nil
}

// Highlight reads one highlight.
func (s *Store) Highlight(ctx context.Context, id string) (model.Highlight, error) {
	return scanHighlight(s.db.QueryRowContext(ctx, `SELECT `+highlightColumns+` FROM highlights WHERE id = ?`, id))
}

// UpdateHighlight changes the annotation and/or the colour. Everything else
// about a highlight is its anchor and is never edited.
func (s *Store) UpdateHighlight(ctx context.Context, id string, patch HighlightPatch) (model.Highlight, error) {
	if patch.Color != nil && !patch.Color.Valid() {
		return model.Highlight{}, ErrUnknownHighlightColor
	}
	var out model.Highlight
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		current, err := scanHighlight(tx.QueryRowContext(ctx, `SELECT `+highlightColumns+` FROM highlights WHERE id = ?`, id))
		if err != nil {
			return err
		}
		if patch.Note != nil {
			current.Note = strings.TrimSpace(*patch.Note)
		}
		if patch.Color != nil {
			current.Color = *patch.Color
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE highlights SET note = ?, color = ? WHERE id = ?`,
			current.Note, string(current.Color), id); err != nil {
			return fmt.Errorf("updating highlight %s: %w", id, err)
		}
		out = current
		return nil
	})
	if err != nil {
		return model.Highlight{}, err
	}
	return out, nil
}

// DeleteHighlight removes one highlight. ErrNotFound when there is none: a
// highlight the owner already deleted is not a success to report twice.
func (s *Store) DeleteHighlight(ctx context.Context, id string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := scanHighlight(tx.QueryRowContext(ctx, `SELECT `+highlightColumns+` FROM highlights WHERE id = ?`, id)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM highlights WHERE id = ?`, id); err != nil {
			return fmt.Errorf("deleting highlight %s: %w", id, err)
		}
		return nil
	})
}

// ReanchorHighlights re-places an item's reader highlights against the item's
// current reader text, once per extraction change (plans/08 "Risks").
//
// Every reader highlight whose stored text_hash differs from the current text's
// is resolved again: a match has its anchor rewritten and detached cleared; a
// miss keeps its anchor (its original context and quote) with the new version
// stamped on it and detached set, so it is not retried until the text changes
// again — there is no automatic retry, only the next extraction. Imported
// highlights have no reader anchor and are left alone.
//
// The counts are what was processed in one pass: reanchored + detached is the
// number of highlights whose stored version was out of date.
func (s *Store) ReanchorHighlights(ctx context.Context, itemID string) (reanchored, detached int, err error) {
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		item, err := getItemTx(ctx, tx, itemID)
		if err != nil {
			return err
		}
		reader := extract.RenderReader(item.ContentMD)

		rows, err := tx.QueryContext(ctx, `
			SELECT id, item_id, quote, note, color, anchor_json, detached, created_at
			FROM highlights WHERE item_id = ?
			ORDER BY created_at, COALESCE(json_extract(anchor_json, '$.index'), 0), id`, itemID)
		if err != nil {
			return fmt.Errorf("reading highlights for %s: %w", itemID, err)
		}
		var all []model.Highlight
		for rows.Next() {
			h, err := scanHighlight(rows)
			if err != nil {
				rows.Close()
				return err
			}
			all = append(all, h)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		for _, h := range all {
			if isImportedAnchor(h.AnchorJSON) {
				continue
			}
			a, err := anchor.Parse([]byte(h.AnchorJSON))
			if err != nil {
				// A malformed reader anchor is detached, not a failed extraction.
				if _, err := tx.ExecContext(ctx,
					`UPDATE highlights SET detached = 1 WHERE id = ?`, h.ID); err != nil {
					return fmt.Errorf("detaching highlight %s: %w", h.ID, err)
				}
				detached++
				continue
			}
			if a.TextHash == reader.Hash {
				continue // this extraction has already been placed against
			}
			res := anchor.Resolve(reader.Text, a)
			stored := a
			isDetached := true
			if res.Matched {
				stored = res.Anchor
				isDetached = false
				reanchored++
			} else {
				// Keep the original context; only the version moves forward.
				stored.TextHash = reader.Hash
				detached++
			}
			raw, err := json.Marshal(stored)
			if err != nil {
				return fmt.Errorf("encoding the anchor for highlight %s: %w", h.ID, err)
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE highlights SET anchor_json = ?, detached = ? WHERE id = ?`,
				string(raw), boolInt(isDetached), h.ID); err != nil {
				return fmt.Errorf("re-anchoring highlight %s: %w", h.ID, err)
			}
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return reanchored, detached, nil
}

// HighlightView is a highlight with its place in the item's current reader
// text, which is what the reader paints and the item page lists.
type HighlightView struct {
	Highlight model.Highlight
	// Imported marks the importer's highlights: they have a quote and nothing
	// to anchor against until the item has a reader to place them in.
	Imported bool
	// Matched is true when the highlight sits in the current text; Start and
	// End are then rune offsets into extract.RenderReader(md).Text.
	Matched bool
	Start   int
	End     int
	// Reason explains, in one line, why a reader highlight is detached.
	Reason string
}

// ResolveHighlights places each highlight against the item's current text. It
// writes nothing: the stored anchor is rewritten only when the extraction
// changes (ReanchorHighlights), while reading stays a read.
func ResolveHighlights(text string, highlights []model.Highlight) []HighlightView {
	out := make([]HighlightView, 0, len(highlights))
	for _, h := range highlights {
		view := HighlightView{Highlight: h}
		if isImportedAnchor(h.AnchorJSON) {
			view.Imported = true
			out = append(out, view)
			continue
		}
		a, err := anchor.Parse([]byte(h.AnchorJSON))
		if err != nil {
			view.Reason = "the highlight's anchor cannot be read"
			out = append(out, view)
			continue
		}
		res := anchor.Resolve(text, a)
		if res.Matched {
			view.Matched = true
			view.Start, view.End = res.Start, res.End
		} else {
			view.Reason = res.Reason
		}
		out = append(out, view)
	}
	return out
}

// IsImportedHighlight reports whether a highlight is one the importer stored.
func IsImportedHighlight(h model.Highlight) bool { return isImportedAnchor(h.AnchorJSON) }

// isImportedAnchor reads the importer's marker from anchor_json. Imported
// highlights share the column with reader anchors and say so with a "source"
// field of their own.
func isImportedAnchor(anchorJSON string) bool {
	var marker struct {
		Source string `json:"source"`
	}
	return json.Unmarshal([]byte(anchorJSON), &marker) == nil && marker.Source == importedAnchorSource
}

const highlightColumns = `id, item_id, quote, note, color, anchor_json, detached, created_at`

func scanHighlight(row rowScanner) (model.Highlight, error) {
	var (
		highlight model.Highlight
		color     string
		detached  int
		created   string
	)
	if err := row.Scan(&highlight.ID, &highlight.ItemID, &highlight.Quote, &highlight.Note,
		&color, &highlight.AnchorJSON, &detached, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.Highlight{}, ErrNotFound
		}
		return model.Highlight{}, fmt.Errorf("reading a highlight: %w", err)
	}
	highlight.Color = model.HighlightColor(color)
	highlight.Detached = detached != 0
	ts, err := parseStamp(created)
	if err != nil {
		return model.Highlight{}, fmt.Errorf("highlight %s created_at: %w", highlight.ID, err)
	}
	highlight.CreatedAt = ts
	return highlight, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
