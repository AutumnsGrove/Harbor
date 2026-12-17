package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/anchor"
	"github.com/AutumnsGrove/Harbor/server/internal/extract"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/google/uuid"
)

const highlightMD = `# The Harbor at Dusk

At dawn the keeper walks the pier and sees that the lamp is lit. He writes it down in the log.

By noon the gulls sit on the railings and the lamp is lit. Nobody notices in the daylight.

At night the boats come home past the breakwater and the lamp is lit. Every window glows.
`

func highlightedItem(t *testing.T, s *Store, markdown string) model.Item {
	t.Helper()
	url := "https://example.test/harbor/" + t.Name()
	item, err := s.CreateItem(context.Background(), ItemInput{
		ID:        uuid.NewString(),
		URL:       &url,
		Title:     "The Harbor at Dusk",
		ContentMD: markdown,
	})
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	return item
}

// selectionOf builds the client's side of a selection: the quote and up to
// forty characters either side of its ordinal-th occurrence in the text.
func selectionOf(t *testing.T, text, quote string, ordinal int) HighlightInput {
	t.Helper()
	norm := []rune(anchor.Normalise(text))
	q := []rune(anchor.Normalise(quote))
	found := -1
	count := 0
	for i := 0; i+len(q) <= len(norm); i++ {
		if string(norm[i:i+len(q)]) == string(q) {
			if count == ordinal {
				found = i
				break
			}
			count++
			i += len(q) - 1
		}
	}
	if found < 0 {
		t.Fatalf("text has no occurrence %d of %q", ordinal, quote)
	}
	prefix := norm[:found]
	if len(prefix) > anchor.Context {
		prefix = prefix[len(prefix)-anchor.Context:]
	}
	end := found + len(q)
	suffix := norm[end:]
	if len(suffix) > anchor.Context {
		suffix = suffix[:anchor.Context]
	}
	return HighlightInput{
		Quote:   quote,
		Prefix:  string(prefix),
		Suffix:  string(suffix),
		Ordinal: ordinal,
	}
}

func TestCreateHighlight(t *testing.T) {
	ctx := context.Background()

	t.Run("anchors the selection to the reader text and stores it placed", func(t *testing.T) {
		s := openTestStore(t)
		item := highlightedItem(t, s, highlightMD)
		in := selectionOf(t, readerText(highlightMD), "the gulls sit on the railings", 0)
		in.Color = model.ColorTeal
		in.Note = "  a nice line  "
		in.Lang = "en"

		h, err := s.CreateHighlight(ctx, item.ID, in)
		if err != nil {
			t.Fatalf("CreateHighlight: %v", err)
		}
		if h.Detached {
			t.Fatal("a quote in the text was stored detached")
		}
		if h.Quote != "the gulls sit on the railings" {
			t.Errorf("quote = %q", h.Quote)
		}
		if h.Note != "a nice line" {
			t.Errorf("note = %q, want trimmed", h.Note)
		}
		if h.Color != model.ColorTeal {
			t.Errorf("color = %q, want teal", h.Color)
		}

		a, err := anchor.Parse([]byte(h.AnchorJSON))
		if err != nil {
			t.Fatalf("stored anchor is not an anchor: %v", err)
		}
		if a.TextHash != anchor.TextHash(readerText(highlightMD)) {
			t.Errorf("anchor version = %q, want the current reader text's hash", a.TextHash)
		}
		if a.Lang != "en" {
			t.Errorf("lang = %q, want en", a.Lang)
		}

		// The stored anchor resolves against the item's text with no rewriting..
		res := anchor.Resolve(readerText(highlightMD), a)
		if !res.Matched || res.Changed {
			t.Fatalf("stored anchor matched=%v changed=%v reason=%q", res.Matched, res.Changed, res.Reason)
		}

		got, err := s.Highlight(ctx, h.ID)
		if err != nil {
			t.Fatalf("Highlight: %v", err)
		}
		if got != h {
			t.Fatalf("read back %+v, want %+v", got, h)
		}
	})

	t.Run("an empty colour defaults to amber", func(t *testing.T) {
		s := openTestStore(t)
		item := highlightedItem(t, s, highlightMD)
		h, err := s.CreateHighlight(ctx, item.ID, selectionOf(t, readerText(highlightMD), "Every window glows.", 0))
		if err != nil {
			t.Fatal(err)
		}
		if h.Color != model.ColorAmber {
			t.Fatalf("color = %q, want amber", h.Color)
		}
	})

	t.Run("a quote that is not in the text is stored detached, not refused", func(t *testing.T) {
		// plans/08 test 6: the extraction changed between render and save;
		// losing the owner's selection is worse than a detached highlight.
		s := openTestStore(t)
		item := highlightedItem(t, s, highlightMD)
		h, err := s.CreateHighlight(ctx, item.ID, HighlightInput{
			Quote:  "a sentence the page never had",
			Prefix: "before ", Suffix: " after", Ordinal: 0, Color: model.ColorMagenta,
		})
		if err != nil {
			t.Fatalf("CreateHighlight: %v", err)
		}
		if !h.Detached {
			t.Fatal("a quote that is not in the text was stored attached")
		}
		if h.Quote != "a sentence the page never had" || h.Color != model.ColorMagenta {
			t.Errorf("stored %+v", h)
		}
		a, err := anchor.Parse([]byte(h.AnchorJSON))
		if err != nil {
			t.Fatal(err)
		}
		if a.Prefix != "before " || a.Suffix != " after" {
			t.Errorf("the anchor lost the client's context: %+v", a)
		}
		if a.TextHash != anchor.TextHash(readerText(highlightMD)) {
			t.Errorf("the anchor should be pinned to the text it was saved against")
		}
	})

	t.Run("a repeated quote is stored at the ordinal the client picked", func(t *testing.T) {
		s := openTestStore(t)
		item := highlightedItem(t, s, highlightMD)
		h, err := s.CreateHighlight(ctx, item.ID, selectionOf(t, readerText(highlightMD), "the lamp is lit.", 2))
		if err != nil {
			t.Fatal(err)
		}
		if h.Detached {
			t.Fatal("stored detached")
		}
		a, err := anchor.Parse([]byte(h.AnchorJSON))
		if err != nil {
			t.Fatal(err)
		}
		if a.Ordinal != 2 {
			t.Fatalf("stored ordinal = %d, want 2", a.Ordinal)
		}
		views := ResolveHighlights(readerText(highlightMD), []model.Highlight{h})
		if !views[0].Matched {
			t.Fatalf("did not resolve: %+v", views[0])
		}
		got := string([]rune(readerText(highlightMD))[views[0].Start:views[0].End])
		if got != "the lamp is lit." {
			t.Fatalf("span holds %q", got)
		}
	})

	t.Run("refuses an empty quote and an unknown colour", func(t *testing.T) {
		s := openTestStore(t)
		item := highlightedItem(t, s, highlightMD)
		if _, err := s.CreateHighlight(ctx, item.ID, HighlightInput{Quote: "  \u200b "}); !errors.Is(err, ErrEmptyHighlightQuote) {
			t.Fatalf("empty quote error = %v, want ErrEmptyHighlightQuote", err)
		}
		if _, err := s.CreateHighlight(ctx, item.ID, HighlightInput{Quote: "the lamp is lit.", Color: "puce"}); !errors.Is(err, ErrUnknownHighlightColor) {
			t.Fatalf("bad colour error = %v, want ErrUnknownHighlightColor", err)
		}
	})

	t.Run("an unknown or soft-deleted item is ErrNotFound", func(t *testing.T) {
		s := openTestStore(t)
		if _, err := s.CreateHighlight(ctx, "no-such-item", HighlightInput{Quote: "the lamp is lit."}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing item error = %v, want ErrNotFound", err)
		}
		item := highlightedItem(t, s, highlightMD)
		if err := s.SoftDeleteItem(ctx, item.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateHighlight(ctx, item.ID, HighlightInput{Quote: "the lamp is lit."}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("deleted item error = %v, want ErrNotFound", err)
		}
	})
}

func TestUpdateHighlight(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	item := highlightedItem(t, s, highlightMD)
	h, err := s.CreateHighlight(ctx, item.ID, selectionOf(t, readerText(highlightMD), "the lamp is lit.", 0))
	if err != nil {
		t.Fatal(err)
	}

	note := "remember this one"
	updated, err := s.UpdateHighlight(ctx, h.ID, HighlightPatch{Note: &note})
	if err != nil {
		t.Fatalf("UpdateHighlight note: %v", err)
	}
	if updated.Note != note || updated.Color != h.Color {
		t.Fatalf("updated = %+v, want note changed and colour kept", updated)
	}

	color := model.ColorBlue
	updated, err = s.UpdateHighlight(ctx, h.ID, HighlightPatch{Color: &color})
	if err != nil {
		t.Fatalf("UpdateHighlight colour: %v", err)
	}
	if updated.Color != model.ColorBlue || updated.Note != note {
		t.Fatalf("updated = %+v, want colour blue and note kept", updated)
	}

	// The colour change persists.
	got, err := s.Highlight(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Color != model.ColorBlue || got.Note != note {
		t.Fatalf("persisted %+v", got)
	}
	if got.AnchorJSON != h.AnchorJSON {
		t.Fatal("editing the annotation must not touch the anchor")
	}

	// An empty note clears the annotation.
	empty := ""
	cleared, err := s.UpdateHighlight(ctx, h.ID, HighlightPatch{Note: &empty})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Note != "" {
		t.Fatalf("note = %q, want cleared", cleared.Note)
	}

	if _, err := s.UpdateHighlight(ctx, h.ID, HighlightPatch{Color: ptrColor("chartreuse")}); !errors.Is(err, ErrUnknownHighlightColor) {
		t.Fatalf("bad colour error = %v, want ErrUnknownHighlightColor", err)
	}
	if _, err := s.UpdateHighlight(ctx, "no-such-highlight", HighlightPatch{Note: &note}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing highlight error = %v, want ErrNotFound", err)
	}
}

func TestDeleteHighlight(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	item := highlightedItem(t, s, highlightMD)
	kept, err := s.CreateHighlight(ctx, item.ID, selectionOf(t, readerText(highlightMD), "Every window glows.", 0))
	if err != nil {
		t.Fatal(err)
	}
	doomed, err := s.CreateHighlight(ctx, item.ID, selectionOf(t, readerText(highlightMD), "the lamp is lit.", 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteHighlight(ctx, doomed.ID); err != nil {
		t.Fatalf("DeleteHighlight: %v", err)
	}
	if _, err := s.Highlight(ctx, doomed.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted highlight read back: %v", err)
	}
	if err := s.DeleteHighlight(ctx, doomed.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting twice = %v, want ErrNotFound", err)
	}
	list, err := s.HighlightsForItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != kept.ID {
		t.Fatalf("highlights left = %+v, want only %s", list, kept.ID)
	}
}

func TestHighlightsSurviveItemEdit(t *testing.T) {
	// plans/08 test 5: editing title/note does not re-extract, so the highlight
	// stays exactly as it was.
	ctx := context.Background()
	s := openTestStore(t)
	item := highlightedItem(t, s, highlightMD)
	h, err := s.CreateHighlight(ctx, item.ID, selectionOf(t, readerText(highlightMD), "the lamp is lit.", 0))
	if err != nil {
		t.Fatal(err)
	}

	title := "A Better Title"
	note := "my note"
	if _, err := s.UpdateItem(ctx, item.ID, ItemPatch{Title: &title, Note: &note}); err != nil {
		t.Fatalf("UpdateItem: %v", err)
	}

	got, err := s.Highlight(ctx, h.ID)
	if err != nil {
		t.Fatalf("Highlight after edit: %v", err)
	}
	if got != h {
		t.Fatalf("highlight changed by an item edit: %+v, want %+v", got, h)
	}
}

func TestDeletingAnItemCascadesHighlights(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	item := highlightedItem(t, s, highlightMD)
	h, err := s.CreateHighlight(ctx, item.ID, selectionOf(t, readerText(highlightMD), "Every window glows.", 0))
	if err != nil {
		t.Fatal(err)
	}

	// A soft delete keeps the row, and the highlight, for the 30-day restore.
	if err := s.SoftDeleteItem(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Highlight(ctx, h.ID); err != nil {
		t.Fatalf("soft delete removed the highlight: %v", err)
	}
	if err := s.RestoreItem(ctx, item.ID); err != nil {
		t.Fatal(err)
	}

	// The hard delete is the cascade.
	if err := s.PurgeItem(ctx, item.ID); err != nil {
		t.Fatalf("PurgeItem: %v", err)
	}
	if _, err := s.Highlight(ctx, h.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("purged item's highlight is still there: %v", err)
	}
}

func TestReanchorOnExtractionChange(t *testing.T) {
	ctx := context.Background()

	t.Run("an unchanged extraction processes nothing", func(t *testing.T) {
		s := openTestStore(t)
		item := highlightedItem(t, s, highlightMD)
		if _, err := s.CreateHighlight(ctx, item.ID, HighlightInput{Quote: "a quote that never was"}); err != nil {
			t.Fatal(err)
		}
		// Re-extracting the same text is a no-op, detached highlight included.
		if counts := setContent(t, s, item.ID, highlightMD); counts.Reanchored != 0 || counts.Detached != 0 {
			t.Fatalf("counts = %+v, want 0 and 0 when the text is unchanged", counts)
		}
	})

	t.Run("a paragraph inserted above keeps the highlight on its sentence", func(t *testing.T) {
		s := openTestStore(t)
		item := highlightedItem(t, s, highlightMD)
		h, err := s.CreateHighlight(ctx, item.ID, selectionOf(t, readerText(highlightMD), "the gulls sit on the railings", 0))
		if err != nil {
			t.Fatal(err)
		}

		edited := "A fresh opening paragraph that was not there before.\n\n" + highlightMD
		if counts := setContent(t, s, item.ID, edited); counts.Reanchored != 1 || counts.Detached != 0 {
			t.Fatalf("counts = %+v, want 1 reanchored and 0 detached", counts)
		}
		got, err := s.Highlight(ctx, h.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Detached {
			t.Fatal("stored detached after an insert above")
		}
		a, err := anchor.Parse([]byte(got.AnchorJSON))
		if err != nil {
			t.Fatal(err)
		}
		if a.TextHash != anchor.TextHash(readerText(edited)) {
			t.Fatalf("anchor version = %q, want the new text's hash", a.TextHash)
		}
		view := ResolveHighlights(readerText(edited), []model.Highlight{got})[0]
		if !view.Matched {
			t.Fatalf("does not place after re-anchor: %+v", view)
		}
		if gotSpan := string([]rune(readerText(edited))[view.Start:view.End]); gotSpan != "the gulls sit on the railings" {
			t.Fatalf("span holds %q", gotSpan)
		}

		// A second pass on the same text has nothing left to do.
		if counts := setContent(t, s, item.ID, edited); counts.Reanchored != 0 || counts.Detached != 0 {
			t.Fatalf("second pass counts = %+v, want 0 and 0", counts)
		}
	})

	t.Run("a changed sentence is marked detached and keeps its anchor", func(t *testing.T) {
		s := openTestStore(t)
		item := highlightedItem(t, s, highlightMD)
		h, err := s.CreateHighlight(ctx, item.ID, selectionOf(t, readerText(highlightMD), "the gulls sit on the railings", 0))
		if err != nil {
			t.Fatal(err)
		}
		before, err := anchor.Parse([]byte(h.AnchorJSON))
		if err != nil {
			t.Fatal(err)
		}

		edited := strings.Replace(highlightMD, "By noon the gulls sit on the railings and the lamp is lit.",
			"By noon the crows gather on the roof and the lamp is lit.", 1)
		if counts := setContent(t, s, item.ID, edited); counts.Reanchored != 0 || counts.Detached != 1 {
			t.Fatalf("counts = %+v, want 0 reanchored and 1 detached", counts)
		}
		got, err := s.Highlight(ctx, h.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !got.Detached {
			t.Fatal("a highlight for a sentence that is gone is not detached")
		}
		after, err := anchor.Parse([]byte(got.AnchorJSON))
		if err != nil {
			t.Fatal(err)
		}
		if after.Quote != before.Quote || after.Prefix != before.Prefix || after.Suffix != before.Suffix || after.Ordinal != before.Ordinal {
			t.Fatalf("a detached highlight lost its original anchor: %+v, want %+v context", after, before)
		}
		if after.TextHash != anchor.TextHash(readerText(edited)) {
			t.Fatal("the detached anchor's version was not moved to the new extraction")
		}

		// Not retried until the text changes again.
		if counts := setContent(t, s, item.ID, edited); counts.Reanchored != 0 || counts.Detached != 0 {
			t.Fatalf("a detached highlight was retried on the same text: counts = %+v", counts)
		}

		// The sentence coming back is an extraction change: it places again and
		// the detached flag clears.
		if counts := setContent(t, s, item.ID, highlightMD); counts.Reanchored != 1 || counts.Detached != 0 {
			t.Fatalf("restored text: counts = %+v, want 1 reanchored and 0 detached", counts)
		}
		got, err = s.Highlight(ctx, h.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Detached {
			t.Fatal("a highlight that placed again stayed detached")
		}
		if view := ResolveHighlights(readerText(highlightMD), []model.Highlight{got})[0]; !view.Matched {
			t.Fatalf("does not place after the text came back: %+v", view)
		}
	})

	t.Run("imported highlights are left alone", func(t *testing.T) {
		s := openTestStore(t)
		item := highlightedItem(t, s, highlightMD)
		if err := s.ReplaceImportedHighlights(ctx, item.ID, []string{"an imported quote"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateHighlight(ctx, item.ID, selectionOf(t, readerText(highlightMD), "the lamp is lit.", 0)); err != nil {
			t.Fatal(err)
		}
		imported, err := s.HighlightsForItem(ctx, item.ID)
		if err != nil {
			t.Fatal(err)
		}

		edited := "Lead paragraph.\n\n" + highlightMD
		if counts := setContent(t, s, item.ID, edited); counts.Reanchored != 1 || counts.Detached != 0 {
			t.Fatalf("counts = %+v, want 1 reanchored and 0 detached (the reader highlight only)", counts)
		}

		after, err := s.HighlightsForItem(ctx, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range after {
			if IsImportedHighlight(h) && (h.Detached || h.AnchorJSON != importedAnchorJSONOf(t, imported)) {
				t.Fatalf("re-anchoring touched an imported highlight: %+v", h)
			}
		}
	})
}

func TestResolveHighlights(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	item := highlightedItem(t, s, highlightMD)
	placed, err := s.CreateHighlight(ctx, item.ID, selectionOf(t, readerText(highlightMD), "the lamp is lit.", 1))
	if err != nil {
		t.Fatal(err)
	}
	detached, err := s.CreateHighlight(ctx, item.ID, HighlightInput{Quote: "never was in the text"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceImportedHighlights(ctx, item.ID, []string{"an imported quote"}); err != nil {
		t.Fatal(err)
	}
	all, err := s.HighlightsForItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}

	views := ResolveHighlights(readerText(highlightMD), all)
	if len(views) != 3 {
		t.Fatalf("views = %d, want 3", len(views))
	}
	byID := map[string]HighlightView{}
	for _, v := range views {
		byID[v.Highlight.ID] = v
	}

	got := byID[placed.ID]
	if !got.Matched || got.Start >= got.End || got.Reason != "" {
		t.Fatalf("placed view = %+v", got)
	}
	text := []rune(readerText(highlightMD))
	if string(text[got.Start:got.End]) != "the lamp is lit." {
		t.Fatalf("placed span holds %q", string(text[got.Start:got.End]))
	}
	// Ordinal 1 is the second occurrence: its start must be past the first.
	first := strings.Index(readerText(highlightMD), "the lamp is lit.")
	if got.Start <= len([]rune(readerText(highlightMD)[:first])) {
		t.Fatalf("resolved to the first occurrence at %d (first is at rune %d)", got.Start, len([]rune(readerText(highlightMD)[:first])))
	}

	miss := byID[detached.ID]
	if miss.Matched || miss.Reason == "" {
		t.Fatalf("detached view = %+v, want a reason and no span", miss)
	}

	for _, v := range views {
		if IsImportedHighlight(v.Highlight) {
			if !v.Imported || v.Matched || v.Start != 0 || v.End != 0 {
				t.Fatalf("imported view = %+v", v)
			}
		}
	}
}

// readerText is the item's content_md as the reader flattens it: the text
// highlights anchor in.
func readerText(markdown string) string {
	return extract.RenderReader(markdown).Text
}

// setContent pretends an extraction wrote new Markdown for the item, the way
// the enrichment job writes one, and returns what that pass did to the item's
// highlights (which ApplyEnrichment re-anchors in the same transaction).
func setContent(t *testing.T, s *Store, itemID, markdown string) ReanchorCounts {
	t.Helper()
	item, err := s.GetItem(context.Background(), itemID)
	if err != nil {
		t.Fatal(err)
	}
	_, counts, err := s.ApplyEnrichment(context.Background(), itemID, Enrichment{
		Summary: item.Summary, Title: item.Title, Kind: item.Kind, KindSource: item.KindSource,
		PromptVersion: item.PromptVersion, ExtractVersion: item.ExtractVersion,
		ContentText: item.ContentText, ContentMD: markdown,
		DetailsJSON: item.DetailsJSON, OGJSON: item.OGJSON,
	})
	if err != nil {
		t.Fatalf("ApplyEnrichment: %v", err)
	}
	return counts
}

// pi-review #143: one corrupt anchor_json row must not take the item's other
// highlights with it — not from the list, and not from the re-anchor pass.
func TestMalformedAnchorDoesNotBreakTheItem(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	item := highlightedItem(t, s, highlightMD)
	good, err := s.CreateHighlight(ctx, item.ID, selectionOf(t, readerText(highlightMD), "the gulls sit on the railings", 0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO highlights (id, item_id, quote, note, color, anchor_json, detached, created_at)
		 VALUES ('malformed', ?, 'x', '', 'amber', '{not json', 0, ?)`,
		item.ID, Stamp(time.Now().UTC())); err != nil {
		t.Fatalf("inserting a malformed highlight: %v", err)
	}

	list, err := s.HighlightsForItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("one malformed row failed the whole list: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("list has %d highlights, want 2", len(list))
	}
	for _, v := range ResolveHighlights(readerText(highlightMD), list) {
		if v.Highlight.ID == "malformed" && (v.Matched || v.Reason == "") {
			t.Fatalf("malformed highlight resolved as %+v, want detached with a reason", v)
		}
	}

	// A new extraction re-anchors the valid highlight and detaches the bad one;
	// the bad row does not stop the pass.
	edited := "A fresh opening paragraph that was not there before.\n\n" + highlightMD
	counts := setContent(t, s, item.ID, edited)
	if counts.Reanchored != 1 || counts.Detached != 1 {
		t.Fatalf("counts = %+v, want 1 reanchored and 1 detached", counts)
	}
	reanchored, err := s.Highlight(ctx, good.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reanchored.Detached {
		t.Fatal("the valid highlight was not re-anchored")
	}
	bad, err := s.Highlight(ctx, "malformed")
	if err != nil {
		t.Fatal(err)
	}
	if !bad.Detached {
		t.Fatal("the malformed highlight was not marked detached")
	}
}

// pi-review #143: the re-anchor pass runs inside ApplyEnrichment's transaction,
// so a failure leaves the item to be enriched again rather than marked ready
// against text its highlights were never placed in.
func TestApplyEnrichmentRollsBackWhenReanchorFails(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	item := highlightedItem(t, s, highlightMD)
	if _, err := s.CreateHighlight(ctx, item.ID, selectionOf(t, readerText(highlightMD), "the gulls sit on the railings", 0)); err != nil {
		t.Fatal(err)
	}
	before, err := s.HighlightsForItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Make any attempt to rewrite a highlight fail inside SQLite.
	if _, err := s.db.ExecContext(ctx,
		`CREATE TRIGGER refuse_highlight_update BEFORE UPDATE ON highlights
		 BEGIN SELECT RAISE(ABORT, 'refusing'); END`); err != nil {
		t.Fatalf("creating the trigger: %v", err)
	}

	edited := "A fresh opening paragraph that was not there before.\n\n" + highlightMD
	_, _, err = s.ApplyEnrichment(ctx, item.ID, Enrichment{
		Kind:           item.Kind,
		KindSource:     item.KindSource,
		Title:          item.Title,
		Summary:        item.Summary,
		ContentText:    item.ContentText,
		ContentMD:      edited,
		PromptVersion:  item.PromptVersion,
		ExtractVersion: item.ExtractVersion,
	})
	if err == nil {
		t.Fatal("ApplyEnrichment succeeded even though the re-anchor pass failed")
	}

	// The whole pass rolled back: the item still has its old text and state,
	// and the highlight's stored anchor and flag are untouched.
	after, err := s.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.ContentMD != item.ContentMD {
		t.Fatalf("the new text was committed without its re-anchor pass")
	}
	if after.State != item.State {
		t.Fatalf("state = %q, want it left as %q for a retry", after.State, item.State)
	}
	highlights, err := s.HighlightsForItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(highlights) != len(before) || highlights[0].AnchorJSON != before[0].AnchorJSON || highlights[0].Detached {
		t.Fatalf("highlights changed by a rolled-back pass: %+v", highlights)
	}

	// With the failure gone, the retry succeeds and re-anchors.
	if _, err := s.db.ExecContext(ctx, `DROP TRIGGER refuse_highlight_update`); err != nil {
		t.Fatal(err)
	}
	if counts := setContent(t, s, item.ID, edited); counts.Reanchored != 1 || counts.Detached != 0 {
		t.Fatalf("retry counts = %+v, want 1 reanchored and 0 detached", counts)
	}
}

// importedAnchorJSONOf returns the anchor of the item's first imported highlight.
func importedAnchorJSONOf(t *testing.T, highlights []model.Highlight) string {
	t.Helper()
	for _, h := range highlights {
		if IsImportedHighlight(h) {
			return h.AnchorJSON
		}
	}
	t.Fatal("no imported highlight in fixture")
	return ""
}

func ptrColor(c model.HighlightColor) *model.HighlightColor { return &c }

// importedAnchorSource is used by the package's own JSON; a quick sanity check
// that the marker the store writes is the one the code reads.
func TestImportedAnchorMarker(t *testing.T) {
	var marker map[string]any
	if err := json.Unmarshal([]byte(importedAnchorJSON(3)), &marker); err != nil {
		t.Fatal(err)
	}
	if marker["source"] != importedAnchorSource || marker["index"] != float64(3) {
		t.Fatalf("imported anchor = %v", marker)
	}
	if !isImportedAnchor(importedAnchorJSON(0)) {
		t.Fatal("an imported anchor is not recognised")
	}
	if isImportedAnchor(`{"quote":"x","ordinal":0,"text_hash":"h"}`) {
		t.Fatal("a reader anchor is read as imported")
	}
}
