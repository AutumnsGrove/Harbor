package store

import (
	"context"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// plans/15-something-to-look-at.md tests first 3–4: the backfill's selection is
// exactly the imageless rows that will draw a feel, the first answer sticks,
// and the dry-run estimate has a measured mean to use.

func TestItemsNeedingFeelAreOnlyTheImagelessOnes(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	ready := func(in ItemInput) model.Item {
		item := mustCreate(t, s, in)
		if _, _, err := s.ApplyEnrichment(ctx, item.ID, Enrichment{
			Kind: model.KindArticle, KindSource: model.KindSourceAI, Summary: "read",
			OGJSON:        in.OGJSON,
			PromptVersion: "tag.v1", ExtractVersion: "extract.v1",
		}); err != nil {
			t.Fatalf("ApplyEnrichment(%s): %v", in.ID, err)
		}
		return item
	}

	// The one eligible shape: an imagined-page article with no picture.
	eligible := ready(ItemInput{ID: "plain", URL: ptr("https://example.test/plain"), Title: "A plain article"})
	// Already answered: skipped.
	answered := ready(ItemInput{ID: "answered", URL: ptr("https://example.test/answered"), Title: "Answered"})
	if _, err := s.SetCoverFeel(ctx, answered.ID, model.FeelTide); err != nil {
		t.Fatal(err)
	}
	// Covered by og:image and by og:cover: skipped.
	ready(ItemInput{ID: "og-image", URL: ptr("https://example.test/img"), Title: "Has image", OGJSON: `{"image":"https://cdn.example/a.jpg"}`})
	ready(ItemInput{ID: "og-cover", URL: ptr("https://example.test/cover"), Title: "Has cover", OGJSON: `{"cover":"https://cdn.example/c.jpg"}`})
	// Text cards and photos: skipped by kind.
	for _, id := range []string{"note", "tweet", "photo"} {
		mustCreate(t, s, ItemInput{ID: id, Note: "typed"})
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE items SET kind = 'tweet', state = 'ready' WHERE id = 'tweet'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE items SET kind = 'image', state = 'ready' WHERE id = 'photo'`); err != nil {
		t.Fatal(err)
	}
	// An uploaded media row gives a row its own picture: skipped.
	withMedia := ready(ItemInput{ID: "media", URL: ptr("https://example.test/media"), Title: "Has media"})
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO media (id, item_id, kind, filename, content_type, sha256, local_path) VALUES ('m1', ?, 'image', 'a.jpg', 'image/jpeg', 'sha', 'm1')`,
		withMedia.ID); err != nil {
		t.Fatalf("insert media: %v", err)
	}
	// Queued (not ready) and soft-deleted rows are not selected.
	mustCreate(t, s, ItemInput{ID: "queued", URL: ptr("https://example.test/queued"), Title: "Still queued"})
	deleted := ready(ItemInput{ID: "deleted", URL: ptr("https://example.test/deleted"), Title: "Deleted"})
	if err := s.SoftDeleteItem(ctx, deleted.ID); err != nil {
		t.Fatal(err)
	}

	count, err := s.CountNeedingFeel(ctx)
	if err != nil {
		t.Fatalf("CountNeedingFeel: %v", err)
	}
	if count != 1 {
		t.Errorf("CountNeedingFeel = %d, want 1", count)
	}
	items, err := s.ItemsNeedingFeel(ctx, 0)
	if err != nil {
		t.Fatalf("ItemsNeedingFeel: %v", err)
	}
	if len(items) != 1 || items[0].ID != eligible.ID {
		t.Fatalf("ItemsNeedingFeel = %v, want only the plain article", ids(items))
	}
	if items[0].CoverFeel != "" {
		t.Errorf("eligible item already has feel %q", items[0].CoverFeel)
	}
	// --limit caps the selection.
	if items, err := s.ItemsNeedingFeel(ctx, 1); err != nil || len(items) != 1 {
		t.Errorf("ItemsNeedingFeel(limit 1) = %d items, %v", len(items), err)
	}
}

func TestSetCoverFeelFirstAnswerSticks(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	item := mustCreate(t, s, ItemInput{ID: "a", URL: ptr("https://example.test/a"), Title: "A"})
	written, err := s.SetCoverFeel(ctx, "a", model.FeelTide)
	if err != nil || !written {
		t.Fatalf("first SetCoverFeel = %v, %v; want true", written, err)
	}
	written, err = s.SetCoverFeel(ctx, "a", model.FeelClay)
	if err != nil {
		t.Fatalf("second SetCoverFeel: %v", err)
	}
	if written {
		t.Error("second SetCoverFeel reported writing over the first answer")
	}
	got, _ := s.GetItem(ctx, item.ID)
	if got.CoverFeel != model.FeelTide {
		t.Errorf("cover_feel = %q, want the first answer tide", got.CoverFeel)
	}
	if _, err := s.SetCoverFeel(ctx, "a", model.Feel("purple")); err == nil {
		t.Error("SetCoverFeel accepted an invented feel")
	}
	if written, err := s.SetCoverFeel(ctx, "missing", model.FeelMoss); err != nil || written {
		t.Errorf("SetCoverFeel on missing = %v, %v; want false, nil", written, err)
	}
}

func TestUsageMeanCostAndApplyEnrichmentFeelRules(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	for _, cost := range []float64{0.01, 0.03} {
		if err := s.RecordUsage(ctx, Usage{At: at, Surface: "feel", RequestedModel: "m", CostUSD: cost}); err != nil {
			t.Fatal(err)
		}
	}
	mean, calls, err := s.UsageMeanCost(ctx, "feel")
	if err != nil || calls != 2 || mean < 0.0199 || mean > 0.0201 {
		t.Errorf("UsageMeanCost(feel) = %.5f over %d calls, %v; want 0.02 over 2", mean, calls, err)
	}
	if mean, calls, err := s.UsageMeanCost(ctx, "nothing"); err != nil || calls != 0 || mean != 0 {
		t.Errorf("UsageMeanCost(empty) = %.5f over %d, %v", mean, calls, err)
	}

	// ApplyEnrichment writes a feel when the row has none, never over one.
	mustCreate(t, s, ItemInput{ID: "a", URL: ptr("https://example.test/a"), Title: "A"})
	apply := func(feel model.Feel) model.Item {
		t.Helper()
		item, _, err := s.ApplyEnrichment(ctx, "a", Enrichment{
			Kind: model.KindArticle, KindSource: model.KindSourceAI, Summary: "read",
			PromptVersion: "tag.v1", ExtractVersion: "extract.v1", CoverFeel: feel,
		})
		if err != nil {
			t.Fatalf("ApplyEnrichment(%q): %v", feel, err)
		}
		return item
	}
	if got := apply(model.FeelLamp); got.CoverFeel != model.FeelLamp {
		t.Errorf("cover_feel after first answer = %q, want lamp", got.CoverFeel)
	}
	if got := apply(model.FeelStorm); got.CoverFeel != model.FeelLamp {
		t.Errorf("cover_feel after second answer = %q, want the first answer kept", got.CoverFeel)
	}
	// A person's pick is never overwritten either.
	clay := model.FeelClay
	if _, err := s.UpdateItem(ctx, "a", ItemPatch{CoverFeel: &clay}); err != nil {
		t.Fatal(err)
	}
	if got := apply(model.FeelStorm); got.CoverFeel != model.FeelClay {
		t.Errorf("cover_feel after a hand pick = %q, want clay preserved", got.CoverFeel)
	}
	// Clearing the pick lets the next answer land again.
	empty := model.Feel("")
	if _, err := s.UpdateItem(ctx, "a", ItemPatch{CoverFeel: &empty}); err != nil {
		t.Fatal(err)
	}
	if got := apply(model.FeelMoss); got.CoverFeel != model.FeelMoss {
		t.Errorf("cover_feel after clearing + new answer = %q, want moss", got.CoverFeel)
	}
}
