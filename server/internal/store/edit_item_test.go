package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// plans/16-edit-an-item.md tests first: the clocks, and the sticky-edit rule.

func ago(d time.Duration) time.Time { return time.Now().UTC().Add(-d).Truncate(time.Second) }

func TestEditingDatesMovesTheGridAndLeavesTheOtherClockAlone(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	old := mustCreate(t, s, ItemInput{ID: "old", URL: ptr("https://example.test/old"), Title: "Old", CreatedAt: ago(48 * time.Hour), SavedAt: ago(47 * time.Hour)})
	mustCreate(t, s, ItemInput{ID: "mid", URL: ptr("https://example.test/mid"), Title: "Mid", CreatedAt: ago(10 * time.Hour), SavedAt: ago(10 * time.Hour)})

	// Moving saved_at up moves the item to the top of the grid.
	newer := ago(time.Hour)
	got, err := s.UpdateItem(ctx, old.ID, ItemPatch{SavedAt: &newer})
	if err != nil {
		t.Fatalf("UpdateItem: %v", err)
	}
	if !got.SavedAt.Equal(newer) {
		t.Errorf("saved_at = %v, want %v", got.SavedAt, newer)
	}
	if !got.CreatedAt.Equal(old.CreatedAt) {
		t.Errorf("created_at moved to %v; editing saved_at must leave it", got.CreatedAt)
	}
	if !got.UpdatedAt.After(old.UpdatedAt) {
		t.Errorf("updated_at did not move on an edit")
	}
	list, _ := s.ListItems(ctx, ListOptions{Limit: 10})
	if len(list) != 2 || list[0].ID != "old" {
		t.Fatalf("grid order = %v, want the re-dated item first", ids(list))
	}

	// Editing created_at leaves saved_at alone while it stays in order.
	created := ago(100 * time.Hour)
	got, err = s.UpdateItem(ctx, old.ID, ItemPatch{CreatedAt: &created})
	if err != nil {
		t.Fatal(err)
	}
	if !got.CreatedAt.Equal(created) || !got.SavedAt.Equal(newer) {
		t.Errorf("clocks = %v / %v, want %v / %v", got.CreatedAt, got.SavedAt, created, newer)
	}
}

func TestEditingDatesKeepsCreatedBeforeSaved(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	item := mustCreate(t, s, ItemInput{ID: "a", URL: ptr("https://example.test/a"), Title: "A", CreatedAt: ago(10 * time.Hour), SavedAt: ago(9 * time.Hour)})

	// An original date past the saved date drags the saved date with it.
	later := ago(2 * time.Hour)
	got, err := s.UpdateItem(ctx, item.ID, ItemPatch{CreatedAt: &later})
	if err != nil {
		t.Fatal(err)
	}
	if !got.SavedAt.Equal(later) || !got.CreatedAt.Equal(later) {
		t.Errorf("clocks = %v / %v, want both %v", got.CreatedAt, got.SavedAt, later)
	}

	// A saved date before the original drags the original back.
	earlier := ago(20 * time.Hour)
	got, err = s.UpdateItem(ctx, item.ID, ItemPatch{SavedAt: &earlier})
	if err != nil {
		t.Fatal(err)
	}
	if !got.CreatedAt.Equal(earlier) {
		t.Errorf("created_at = %v, want %v", got.CreatedAt, earlier)
	}

	// Both at once, in the wrong order, is a mistake worth saying so about.
	a, b := ago(time.Hour), ago(5*time.Hour)
	if _, err := s.UpdateItem(ctx, item.ID, ItemPatch{CreatedAt: &a, SavedAt: &b}); !errors.Is(err, ErrInvalidEdit) {
		t.Errorf("created after saved: err = %v, want ErrInvalidEdit", err)
	}
}

func TestEditingDatesRefusesTheFutureAndNonsense(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	item := mustCreate(t, s, ItemInput{ID: "a", URL: ptr("https://example.test/a"), Title: "A"})
	future := time.Now().UTC().Add(48 * time.Hour)
	ancient := time.Date(1850, 1, 1, 0, 0, 0, 0, time.UTC)
	var zero time.Time
	for name, patch := range map[string]ItemPatch{
		"future created": {CreatedAt: &future},
		"future saved":   {SavedAt: &future},
		"before 1970":    {CreatedAt: &ancient},
		"zero":           {SavedAt: &zero},
	} {
		if _, err := s.UpdateItem(ctx, item.ID, patch); !errors.Is(err, ErrInvalidEdit) {
			t.Errorf("%s: err = %v, want ErrInvalidEdit", name, err)
		}
	}
	got, _ := s.GetItem(ctx, item.ID)
	if !got.CreatedAt.Equal(item.CreatedAt) || !got.SavedAt.Equal(item.SavedAt) {
		t.Errorf("a refused edit changed a date")
	}
}

func TestChangingTheLinkRequeuesAndRefusesADuplicate(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	a := mustCreate(t, s, ItemInput{ID: "a", URL: ptr("https://example.test/a"), Title: "A"})
	mustCreate(t, s, ItemInput{ID: "b", URL: ptr("https://example.test/b"), Title: "B"})
	if _, _, err := s.ApplyEnrichment(ctx, a.ID, Enrichment{Kind: model.KindArticle, Summary: "s"}); err != nil {
		t.Fatal(err)
	}

	got, err := s.UpdateItem(ctx, a.ID, ItemPatch{URL: ptr("https://example.test/a2"), URLOriginal: "https://example.test/a2?utm=1"})
	if err != nil {
		t.Fatalf("UpdateItem: %v", err)
	}
	if got.URL == nil || *got.URL != "https://example.test/a2" || got.URLOriginal != "https://example.test/a2?utm=1" {
		t.Errorf("url = %v / %q", got.URL, got.URLOriginal)
	}
	if got.State != model.StateQueued {
		t.Errorf("state = %q, want queued so the new page is read", got.State)
	}
	if got.Title != "https://example.test/a2" {
		t.Errorf("title = %q, want the placeholder so the new page can name itself", got.Title)
	}
	got, _, err = s.ApplyEnrichment(ctx, a.ID, Enrichment{Title: "Page A2", Kind: model.KindArticle})
	if err != nil || got.Title != "Page A2" {
		t.Errorf("after a read title = %q, %v; want Page A2", got.Title, err)
	}
	if _, err := s.UpdateItem(ctx, a.ID, ItemPatch{Title: ptr("Mine")}); err != nil {
		t.Fatal(err)
	}
	if got, err = s.UpdateItem(ctx, a.ID, ItemPatch{URL: ptr("https://example.test/a3")}); err != nil || got.Title != "Mine" {
		t.Errorf("a hand-written title must survive a link change: %q, %v", got.Title, err)
	}
	if _, err := s.UpdateItem(ctx, a.ID, ItemPatch{URL: ptr("https://example.test/b")}); !errors.Is(err, ErrDuplicateURL) {
		t.Errorf("duplicate link: err = %v, want ErrDuplicateURL", err)
	}
	if _, err := s.UpdateItem(ctx, a.ID, ItemPatch{URL: ptr("  ")}); !errors.Is(err, ErrInvalidEdit) {
		t.Errorf("empty link: err = %v, want ErrInvalidEdit", err)
	}
}

// The rule has one table: for each field a person can edit, every machine
// writer leaves the edit alone, and the order of edit and enrichment does not
// change the final edited fields.
func TestHandEditsSurviveEveryMachineWriter(t *testing.T) {
	ctx := context.Background()
	handDate := ago(500 * time.Hour)

	type edit struct {
		field string
		patch ItemPatch
		check func(t *testing.T, got model.Item)
	}
	edits := []edit{
		{FieldTitle, ItemPatch{Title: ptr("My own title")}, func(t *testing.T, g model.Item) {
			if g.Title != "My own title" {
				t.Errorf("title = %q", g.Title)
			}
		}},
		{FieldSummary, ItemPatch{Summary: ptr("My own summary")}, func(t *testing.T, g model.Item) {
			if g.Summary != "My own summary" {
				t.Errorf("summary = %q", g.Summary)
			}
		}},
		{FieldKind, ItemPatch{Kind: kindPtr(model.KindRecipe)}, func(t *testing.T, g model.Item) {
			if g.Kind != model.KindRecipe {
				t.Errorf("kind = %q", g.Kind)
			}
		}},
		{FieldSavedAt, ItemPatch{SavedAt: &handDate}, func(t *testing.T, g model.Item) {
			if !g.SavedAt.Equal(handDate) {
				t.Errorf("saved_at = %v, want the hand date", g.SavedAt)
			}
		}},
		{FieldCreatedAt, ItemPatch{CreatedAt: &handDate}, func(t *testing.T, g model.Item) {
			if !g.CreatedAt.Equal(handDate) {
				t.Errorf("created_at = %v, want the hand date", g.CreatedAt)
			}
		}},
		{FieldCover, ItemPatch{CoverSource: ptr(CoverNone)}, func(t *testing.T, g model.Item) {
			if g.CoverSource != CoverNone {
				t.Errorf("cover_source = %q", g.CoverSource)
			}
		}},
	}

	enrich := func(t *testing.T, s *Store, id string) {
		t.Helper()
		if _, _, err := s.ApplyEnrichment(ctx, id, Enrichment{
			Title: "Model title", Summary: "Model summary", Kind: model.KindArticle, KindSource: model.KindSourceAI,
			OGJSON: `{"image":"https://cdn.example/new.jpg"}`,
		}); err != nil {
			t.Fatalf("ApplyEnrichment: %v", err)
		}
	}
	resave := func(t *testing.T, s *Store) {
		t.Helper()
		if _, merged, err := s.MergeItem(ctx, ItemInput{
			ID: "again", URL: ptr("https://example.test/x"), Title: "Re-saved title", Summary: "Re-saved summary",
			SavedAt: time.Now().UTC(),
		}); err != nil || !merged {
			t.Fatalf("MergeItem merged=%v err=%v", merged, err)
		}
	}

	for _, e := range edits {
		for _, order := range []string{"edit-first", "enrich-first"} {
			t.Run(e.field+"/"+order, func(t *testing.T) {
				s := openTestStore(t)
				// The title must be a placeholder for enrichment to want it.
				item := mustCreate(t, s, ItemInput{ID: "x", URL: ptr("https://example.test/x"), Title: "https://example.test/x", CreatedAt: ago(1000 * time.Hour), SavedAt: ago(900 * time.Hour)})
				if order == "enrich-first" {
					enrich(t, s, item.ID)
					if _, err := s.UpdateItem(ctx, item.ID, e.patch); err != nil {
						t.Fatal(err)
					}
				} else {
					if _, err := s.UpdateItem(ctx, item.ID, e.patch); err != nil {
						t.Fatal(err)
					}
					enrich(t, s, item.ID)
				}
				resave(t, s)
				enrich(t, s, item.ID)

				got, _ := s.GetItem(ctx, item.ID)
				e.check(t, got)
				if !Allows("", e.field, ByEnrichment) || Allows(got.EditedFields, e.field, ByEnrichment) {
					t.Errorf("edited_fields = %q: %s should be protected", got.EditedFields, e.field)
				}
			})
		}
	}

	t.Run("reset lets the next pass write again", func(t *testing.T) {
		s := openTestStore(t)
		item := mustCreate(t, s, ItemInput{ID: "x", URL: ptr("https://example.test/x"), Title: "x"})
		if _, err := s.UpdateItem(ctx, item.ID, ItemPatch{Summary: ptr("mine")}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpdateItem(ctx, item.ID, ItemPatch{Reset: []string{FieldSummary}}); err != nil {
			t.Fatal(err)
		}
		enrich(t, s, item.ID)
		got, _ := s.GetItem(ctx, item.ID)
		if got.Summary != "Model summary" {
			t.Errorf("summary = %q, want the model's after a reset", got.Summary)
		}
		if _, err := s.UpdateItem(ctx, item.ID, ItemPatch{Reset: []string{"nonsense"}}); !errors.Is(err, ErrInvalidEdit) {
			t.Errorf("reset of an unknown field: err = %v", err)
		}
	})
}

func kindPtr(k model.Kind) *model.Kind { return &k }

func TestUnedittedItemsStillTakeTheModelAndTheResave(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	item := mustCreate(t, s, ItemInput{ID: "x", URL: ptr("https://example.test/x"), Title: "https://example.test/x", SavedAt: ago(5 * time.Hour), CreatedAt: ago(5 * time.Hour)})
	if _, _, err := s.ApplyEnrichment(ctx, item.ID, Enrichment{Title: "Model title", Summary: "Model summary", Kind: model.KindArticle}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	got, _, err := s.MergeItem(ctx, ItemInput{ID: "y", URL: ptr("https://example.test/x"), SavedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Model title" || got.Summary != "Model summary" {
		t.Errorf("title/summary = %q / %q", got.Title, got.Summary)
	}
	if !got.SavedAt.After(item.SavedAt) {
		t.Errorf("re-save did not bump saved_at")
	}
}

func TestPatchEmpty(t *testing.T) {
	if !(ItemPatch{}).Empty() {
		t.Error("zero patch should be empty")
	}
	if (ItemPatch{Reset: []string{FieldTitle}}).Empty() {
		t.Error("a reset is a change")
	}
}

func TestCoverKeyInUse(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	a := mustCreate(t, s, ItemInput{ID: "a", Note: "a"})
	b := mustCreate(t, s, ItemInput{ID: "b", Note: "b"})
	custom := CoverCustom
	for _, it := range []model.Item{a, b} {
		if _, err := s.UpdateItem(ctx, it.ID, ItemPatch{CoverSource: &custom, CoverKey: "upload:abc"}); err != nil {
			t.Fatal(err)
		}
	}
	if used, _ := s.CoverKeyInUse(ctx, "upload:abc", a.ID); !used {
		t.Error("b still wears it")
	}
	none := CoverNone
	if _, err := s.UpdateItem(ctx, b.ID, ItemPatch{CoverSource: &none}); err != nil {
		t.Fatal(err)
	}
	if used, _ := s.CoverKeyInUse(ctx, "upload:abc", a.ID); used {
		t.Error("nobody else wears it now")
	}
	if _, err := s.UpdateItem(ctx, a.ID, ItemPatch{CoverSource: &custom}); !errors.Is(err, ErrInvalidEdit) {
		t.Errorf("custom without an image: err = %v", err)
	}
}
