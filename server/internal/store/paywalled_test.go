package store

import (
	"context"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

func TestPaywalledIsStoredAndClearsOnURLEdit(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	url := "https://example.test/teaser"
	item, err := s.CreateItem(ctx, ItemInput{ID: "p", URL: &url, Title: "p", Kind: model.KindArticle})
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if _, _, err := s.ApplyEnrichment(ctx, item.ID, Enrichment{
		Kind: model.KindArticle, KindSource: model.KindSourceAI, Summary: "s",
		PromptVersion: "p.v1", ExtractVersion: "extract.v1", Paywalled: true,
	}); err != nil {
		t.Fatalf("ApplyEnrichment: %v", err)
	}
	got, err := s.GetItem(ctx, item.ID)
	if err != nil || !got.Paywalled {
		t.Fatalf("after enrichment paywalled = %v, err %v; want true", got.Paywalled, err)
	}

	title := "edited"
	if _, err := s.UpdateItem(ctx, item.ID, ItemPatch{Title: &title}); err != nil {
		t.Fatalf("UpdateItem(title): %v", err)
	}
	got, _ = s.GetItem(ctx, item.ID)
	if !got.Paywalled {
		t.Error("a title edit cleared paywalled")
	}

	next := "https://example.test/other"
	if _, err := s.UpdateItem(ctx, item.ID, ItemPatch{URL: &next, URLOriginal: next}); err != nil {
		t.Fatalf("UpdateItem(url): %v", err)
	}
	got, _ = s.GetItem(ctx, item.ID)
	if got.Paywalled {
		t.Error("a URL edit kept the old page's paywalled flag")
	}
}
