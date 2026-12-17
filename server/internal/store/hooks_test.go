package store

import (
	"context"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

type hookRecorder struct {
	upserts []string
	removed []string
}

func (h *hookRecorder) EmbeddingChanged(itemID, _ string, _ []float32) {
	h.upserts = append(h.upserts, itemID)
}
func (h *hookRecorder) EmbeddingsRemoved(ids []string) { h.removed = append(h.removed, ids...) }

func TestApplyEnrichmentNotifiesTheEmbeddingHook(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	rec := &hookRecorder{}
	s.SetEmbeddingHook(rec)

	url := "https://example.test/hook"
	if _, err := s.CreateItem(ctx, ItemInput{ID: "h1", URL: &url, Title: "Hook", Kind: model.KindArticle}); err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if _, _, err := s.ApplyEnrichment(ctx, "h1", Enrichment{
		Kind: model.KindArticle, KindSource: model.KindSourceAI, PromptVersion: "tag.v1",
		Embedding: []float32{1, 0}, EmbeddingModel: "m", EmbeddingHash: "hash",
	}); err != nil {
		t.Fatalf("ApplyEnrichment: %v", err)
	}
	if len(rec.upserts) != 1 || rec.upserts[0] != "h1" {
		t.Errorf("hook upserts = %v, want [h1] after enrichment", rec.upserts)
	}
	// Hard deletion and soft deletion both remove from the cache.
	if err := s.SoftDeleteItem(ctx, "h1"); err != nil {
		t.Fatalf("SoftDeleteItem: %v", err)
	}
	if len(rec.removed) != 1 || rec.removed[0] != "h1" {
		t.Errorf("hook removed = %v, want [h1]", rec.removed)
	}
	if err := s.RestoreItem(ctx, "h1"); err != nil {
		t.Fatalf("RestoreItem: %v", err)
	}
	if len(rec.upserts) != 2 {
		t.Errorf("hook upserts after restore = %v, want the restored vector", rec.upserts)
	}
}
