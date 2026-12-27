package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/search"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

// fakeEmbeddingSource scripts the boot cache load for the cases a real store
// cannot produce on demand: a write racing the read between the load and the
// count, and a read that fails.
type fakeEmbeddingSource struct {
	reads  [][]store.EmbeddingRow
	counts []int
	call   int
}

func (f *fakeEmbeddingSource) AllEmbeddings(context.Context) ([]store.EmbeddingRow, error) {
	if f.call >= len(f.reads) {
		return f.reads[len(f.reads)-1], nil
	}
	rows := f.reads[f.call]
	f.call++
	return rows, nil
}

func (f *fakeEmbeddingSource) CountEmbeddings(context.Context) (int, error) {
	if len(f.counts) == 0 {
		return 0, nil
	}
	return f.counts[len(f.counts)-1], nil
}

var _ embeddingSource = (*fakeEmbeddingSource)(nil)
var _ embeddingSource = (*store.Store)(nil)

func logLineCount(logged, needle string) int {
	n := 0
	for _, line := range strings.Split(logged, "\n") {
		if strings.Contains(line, needle) {
			n++
		}
	}
	return n
}

// A vector the cache cannot normalise makes the loaded count smaller than the
// live item_embeddings count. Boot rebuilds once, says so in one line, and
// still serves the vectors that did load rather than dropping to keyword-only.
func TestLoadSearchCacheRebuildsOnceAndKeepsTheGoodVectors(t *testing.T) {
	library, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = library.Close() })
	ctx := context.Background()
	for _, id := range []string{"good", "zero"} {
		if _, err := library.CreateItem(ctx, store.ItemInput{ID: id, Note: "x"}); err != nil {
			t.Fatalf("CreateItem(%s): %v", id, err)
		}
	}
	if err := library.SaveEmbedding(ctx, "good", "m", []float32{1, 0}, "h1"); err != nil {
		t.Fatalf("SaveEmbedding(good): %v", err)
	}
	if err := library.SaveEmbedding(ctx, "zero", "m", []float32{0, 0}, "h2"); err != nil {
		t.Fatalf("SaveEmbedding(zero): %v", err)
	}

	cache := search.NewCache()
	var logged bytes.Buffer
	loadSearchCache(ctx, library, cache, slog.New(slog.NewJSONHandler(&logged, nil)))

	if cache.Len() != 1 {
		t.Fatalf("cache Len = %d, want the one usable vector", cache.Len())
	}
	hits, err := cache.TopK([]float32{1, 0}, 5)
	if err != nil || len(hits) != 1 || hits[0].ItemID != "good" {
		t.Fatalf("TopK = %v, %v, want the usable vector", hits, err)
	}
	if n := logLineCount(logged.String(), "count mismatch; rebuilt once"); n != 1 {
		t.Errorf("logged %d mismatch lines, want 1:\n%s", n, logged.String())
	}
	if !strings.Contains(logged.String(), `"before":1`) || !strings.Contains(logged.String(), `"after":1`) ||
		!strings.Contains(logged.String(), `"table":2`) {
		t.Errorf("mismatch line does not carry before/after/table: %s", logged.String())
	}
}

// CountEmbeddings counts the rows AllEmbeddings reads: live items only, so a
// soft-deleted item's retained vector is not a permanent mismatch.
func TestCountEmbeddingsIgnoresSoftDeletedItems(t *testing.T) {
	library, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = library.Close() })
	ctx := context.Background()
	for _, id := range []string{"live", "gone"} {
		if _, err := library.CreateItem(ctx, store.ItemInput{ID: id, Note: "x"}); err != nil {
			t.Fatalf("CreateItem(%s): %v", id, err)
		}
		if err := library.SaveEmbedding(ctx, id, "m", []float32{1, 0}, "h-"+id); err != nil {
			t.Fatalf("SaveEmbedding(%s): %v", id, err)
		}
	}
	if err := library.SoftDeleteItem(ctx, "gone"); err != nil {
		t.Fatalf("SoftDeleteItem: %v", err)
	}
	if n, err := library.CountEmbeddings(ctx); err != nil || n != 1 {
		t.Errorf("CountEmbeddings = %d, %v, want 1", n, err)
	}
}

// A write that lands between the boot load and the count makes the first read
// short; the one rebuild picks it up and the log line shows it was fixed.
func TestLoadSearchCacheRebuildsAfterARacingWrite(t *testing.T) {
	source := &fakeEmbeddingSource{
		reads: [][]store.EmbeddingRow{
			{{ItemID: "a", Model: "m", Vec: []float32{1, 0}}},
			{{ItemID: "a", Model: "m", Vec: []float32{1, 0}}, {ItemID: "b", Model: "m", Vec: []float32{0, 1}}},
		},
		counts: []int{2},
	}
	cache := search.NewCache()
	var logged bytes.Buffer
	loadSearchCache(context.Background(), source, cache, slog.New(slog.NewJSONHandler(&logged, nil)))

	if source.call != 2 {
		t.Errorf("AllEmbeddings called %d times, want 2 (load + one rebuild)", source.call)
	}
	if cache.Len() != 2 {
		t.Errorf("cache Len = %d, want both vectors after the rebuild", cache.Len())
	}
	if n := logLineCount(logged.String(), "count mismatch; rebuilt once"); n != 1 {
		t.Errorf("logged %d mismatch lines, want 1:\n%s", n, logged.String())
	}
	if !strings.Contains(logged.String(), `"before":1`) || !strings.Contains(logged.String(), `"after":2`) {
		t.Errorf("mismatch line should show before=1 and after=2: %s", logged.String())
	}
}

type failingEmbeddingSource struct{ err error }

func (f failingEmbeddingSource) AllEmbeddings(context.Context) ([]store.EmbeddingRow, error) {
	return nil, f.err
}

func (f failingEmbeddingSource) CountEmbeddings(context.Context) (int, error) { return 0, nil }

// A library that cannot be read leaves search keyword-only, not broken.
func TestLoadSearchCacheFailureLeavesAnEmptyCache(t *testing.T) {
	cache := search.NewCache()
	var logged bytes.Buffer
	loadSearchCache(context.Background(), failingEmbeddingSource{err: errors.New("disk gone")},
		cache, slog.New(slog.NewJSONHandler(&logged, nil)))
	if cache.Len() != 0 {
		t.Errorf("cache Len = %d, want 0 on a failed read", cache.Len())
	}
	if n := logLineCount(logged.String(), "search will be keyword-only"); n != 1 {
		t.Errorf("logged %d failure lines, want 1:\n%s", n, logged.String())
	}
}
