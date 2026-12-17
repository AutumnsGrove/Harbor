package main

import (
	"log/slog"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/search"
)

// A failed upsert (model or dimension change) must drop the item's stale
// vector; otherwise TopK keeps comparing it against new-model queries.
func TestSearchHookDropsAStaleVectorOnFailedUpsert(t *testing.T) {
	for _, tc := range []struct {
		name  string
		model string
		vec   []float32
	}{
		{"model change", "other-model", []float32{1, 0}},
		{"dimension change", "m", []float32{1, 0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := search.NewCache()
			if err := cache.Load([]search.Embedding{{ItemID: "a", Model: "m", Vec: []float32{1, 0}}}); err != nil {
				t.Fatalf("Load: %v", err)
			}
			hook := &searchHook{cache: cache, log: slog.New(slog.DiscardHandler)}
			hook.EmbeddingChanged("a", tc.model, tc.vec)
			if cache.Len() != 0 {
				t.Fatalf("cache Len = %d, want 0 after a mismatched upsert", cache.Len())
			}
			hits, err := cache.TopK([]float32{1, 0}, 5)
			if err != nil || len(hits) != 0 {
				t.Errorf("TopK = %v, %v, want no stale vector", hits, err)
			}
		})
	}
}
