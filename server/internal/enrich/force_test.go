package enrich

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

func storedEnriched(t *testing.T, s *store.Store, id string) {
	t.Helper()
	url := "https://kitchen.example/" + id
	createItem(t, s, store.ItemInput{ID: id, URL: &url, Title: id})
	if _, _, err := s.ApplyEnrichment(context.Background(), id, store.Enrichment{
		Kind: model.KindArticle, KindSource: model.KindSourceAI, Summary: "old summary",
		ContentText: "Whisk stored starter, egg and milk.",
		ContentMD:   "Whisk *stored* starter, egg and milk.",
		OGJSON:      `{"title":"Stored Pancakes","siteName":"Kitchen","description":"Stored excerpt","image":"https://kitchen.example/cover.png"}`,
	}); err != nil {
		t.Fatalf("ApplyEnrichment: %v", err)
	}
}

func TestSummarizeReusesStoredTextWithoutFetching(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	storedEnriched(t, s, "a")
	if _, _, err := s.ForceItem(ctx, "a", model.QueueModeSummarize); err != nil {
		t.Fatalf("ForceItem: %v", err)
	}
	item, _ := s.GetItem(ctx, "a")

	f, d, w, em := happyFakes()
	f.err = errors.New("the page must not be fetched when stored text exists")
	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if f.calls != 0 {
		t.Errorf("fetch calls = %d, want 0 when stored text is available", f.calls)
	}
	if d.calls != 1 || !strings.Contains(d.last.Text, "Whisk stored starter") {
		t.Errorf("decide calls = %d, text = %q; want the stored text", d.calls, d.last.Text)
	}
	if w.calls != 1 {
		t.Errorf("write calls = %d, want 1", w.calls)
	}
	got, _ := s.GetItem(ctx, "a")
	if got.Summary != "Thin, tangy pancakes made from starter discard." {
		t.Errorf("summary = %q, want the rewritten one", got.Summary)
	}
	if got.QueueMode != "" {
		t.Errorf("queue_mode = %q after the pass", got.QueueMode)
	}
	if !strings.Contains(got.OGJSON, "https://kitchen.example/cover.png") {
		t.Errorf("og_json = %s, want the stored cover kept", got.OGJSON)
	}
}

func TestSummarizeFetchesWhenStoredTextIsMissing(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	url := "https://kitchen.example/empty"
	createItem(t, s, store.ItemInput{ID: "empty", URL: &url, Title: "empty"})
	if _, err := s.RecordEnrichmentFailure(ctx, "empty", "the page answered 503", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ForceItem(ctx, "empty", model.QueueModeSummarize); err != nil {
		t.Fatal(err)
	}
	item, _ := s.GetItem(ctx, "empty")
	f, d, w, em := happyFakes()
	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if f.calls != 1 {
		t.Errorf("fetch calls = %d, want 1 when there is no stored text", f.calls)
	}
	got, _ := s.GetItem(ctx, "empty")
	if got.State != model.StateReady || got.Summary == "" {
		t.Errorf("state/summary = %q/%q, want ready with a summary", got.State, got.Summary)
	}
}

func TestFetchModeAlwaysFetchesEvenWithStoredText(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	storedEnriched(t, s, "b")
	if _, _, err := s.ForceItem(ctx, "b", model.QueueModeFetch); err != nil {
		t.Fatal(err)
	}
	item, _ := s.GetItem(ctx, "b")
	f, d, w, em := happyFakes()
	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if f.calls != 1 {
		t.Errorf("fetch calls = %d, want 1 for Fetch again", f.calls)
	}
}

func TestRereadKeepsAnImportedCoverWhenThePageHasNone(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	url := "https://kitchen.example/imported"
	item := createItem(t, s, store.ItemInput{
		ID: "imported", URL: &url, Title: "imported",
		OGJSON: `{"cover":"https://thrawn.example/imported.png"}`,
	})
	f, d, w, em := happyFakes()
	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	got, _ := s.GetItem(ctx, "imported")
	if !strings.Contains(got.OGJSON, "https://thrawn.example/imported.png") {
		t.Errorf("og_json = %s, want the imported cover kept after the re-read", got.OGJSON)
	}
}

func TestImageItemMarkerSurvivesTheTextPipeline(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{
		ID: "pic", Title: "shot", Kind: model.KindImage, KindSource: model.KindSourceManual,
		State: model.StateQueued, PromptVersion: model.ImageVersion,
	})
	f, d, w, em := happyFakes()
	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if f.calls != 0 || d.calls != 0 || w.calls != 0 || em.calls != 0 {
		t.Errorf("model calls = fetch %d decide %d write %d embed %d, want 0 for a local image", f.calls, d.calls, w.calls, em.calls)
	}
	got, _ := s.GetItem(ctx, "pic")
	if got.State != model.StateReady || got.Kind != model.KindImage || got.PromptVersion != model.ImageVersion || got.Summary != "" {
		t.Errorf("image after pass = state %q kind %q prompt %q summary %q", got.State, got.Kind, got.PromptVersion, got.Summary)
	}
	if got.QueueMode != "" {
		t.Errorf("image queue_mode left %q", got.QueueMode)
	}
}
