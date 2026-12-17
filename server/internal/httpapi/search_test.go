package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/search"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

type fixedEmbedder struct{ vec []float32 }

func (f fixedEmbedder) Embed(context.Context, string) ([]float32, error) { return f.vec, nil }

func searchHandlerFor(t *testing.T, queryVec []float32) (http.Handler, *store.Store) {
	t.Helper()
	cfg := testConfig(t)
	library, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = library.Close() })
	hook := &testHook{cache: search.NewCache(), log: slog.New(slog.DiscardHandler)}
	library.SetEmbeddingHook(hook)

	ctx := context.Background()
	for _, in := range []store.ItemInput{
		{ID: "arch", URL: strptr("https://example.test/arch"), Title: "Software architecture", ContentText: "essays about architecture", Kind: model.KindArticle, Source: model.SourceImport, Tags: []string{"rust"}},
		{ID: "recipe", URL: strptr("https://example.test/recipe"), Title: "Cinnamon buns", ContentText: "flour and butter", Kind: model.KindRecipe, Source: model.SourceApp, Tags: []string{"food"}},
		{ID: "deep", URL: strptr("https://example.test/deep"), Title: "Neural nets", ContentText: "gradient descent", Kind: model.KindArticle, Source: model.SourceApp, Tags: []string{"ai"}},
	} {
		if _, err := library.CreateItem(ctx, in); err != nil {
			t.Fatalf("CreateItem %s: %v", in.ID, err)
		}
	}
	// SaveEmbedding fires the hook, so the cache follows the store.
	mustEmbed := func(id string, vec []float32) {
		t.Helper()
		if err := library.SaveEmbedding(ctx, id, "m", vec, "hash-"+id); err != nil {
			t.Fatalf("SaveEmbedding %s: %v", id, err)
		}
	}
	mustEmbed("arch", []float32{0.7, 0, 0.714})
	mustEmbed("deep", []float32{0.98, 0.05, 0})
	mustEmbed("recipe", []float32{0, 1, 0})

	h := New(cfg, slog.New(slog.DiscardHandler), testAssets(), WithStore(library), WithSearch(hook.cache, fixedEmbedder{vec: queryVec})).Handler()
	return h, library
}

// testHook is main's searchHook in miniature.
type testHook struct {
	cache *search.Cache
	log   *slog.Logger
}

func (h *testHook) EmbeddingChanged(itemID, modelName string, vec []float32) {
	if err := h.cache.Upsert(itemID, modelName, vec); err != nil {
		h.log.Warn("upsert", "error", err)
	}
}
func (h *testHook) EmbeddingsRemoved(ids []string) {
	for _, id := range ids {
		h.cache.Delete(id)
	}
}

func strptr(s string) *string { return &s }

type searchPayload struct {
	Items []struct {
		ID      string `json:"id"`
		Snippet string `json:"snippet"`
	} `json:"items"`
	Next     *string `json:"next"`
	HasMore  bool    `json:"hasMore"`
	Degraded bool    `json:"degraded"`
}

func decodeSearch(t *testing.T, body []byte) searchPayload {
	t.Helper()
	var p searchPayload
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatalf("search response: %v (%s)", err, body)
	}
	return p
}

func TestSearchFusesKeywordAndVector(t *testing.T) {
	h, _ := searchHandlerFor(t, []float32{1, 0, 0})

	// Keyword hit works and carries a snippet.
	rec := itemsRequest(h, http.MethodGet, "/api/search?q=archi", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("search = %d (%s)", rec.Code, rec.Body.String())
	}
	p := decodeSearch(t, rec.Body.Bytes())
	if len(p.Items) == 0 || p.Items[0].ID != "arch" || p.Items[0].Snippet == "" {
		t.Errorf("keyword hits = %+v, want arch first with a snippet", p.Items)
	}

	// A concept query whose words are nowhere in the item still finds it by
	// vector, and the query embedding ranks deep first.
	rec = itemsRequest(h, http.MethodGet, "/api/search?q=something%20conceptual", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("semantic search = %d (%s)", rec.Code, rec.Body.String())
	}
	p = decodeSearch(t, rec.Body.Bytes())
	if len(p.Items) == 0 || p.Items[0].ID != "deep" {
		t.Errorf("semantic hits = %+v, want deep first", p.Items)
	}
	if p.Degraded {
		t.Error("degraded is true with a working cache and embedder")
	}

	// Filters apply to the vector list too: deep is the top vector hit but is
	// not a recipe, so kind=recipe must not return it.
	rec = itemsRequest(h, http.MethodGet, "/api/search?q=something%20conceptual&kinds=recipe", nil)
	p = decodeSearch(t, rec.Body.Bytes())
	for _, it := range p.Items {
		if it.ID == "deep" {
			t.Errorf("kind filter leaked a semantic hit: %+v", p.Items)
		}
	}

	// Tag filter uses the canonical tag on keyword search.
	rec = itemsRequest(h, http.MethodGet, "/api/search?q=software&tags=rust", nil)
	p = decodeSearch(t, rec.Body.Bytes())
	if len(p.Items) != 1 || p.Items[0].ID != "arch" {
		t.Errorf("tag filter hits = %+v, want arch", p.Items)
	}
}

func TestSearchPaginationDegradedAndErrors(t *testing.T) {
	h, _ := searchHandlerFor(t, []float32{1, 0, 0})

	rec := itemsRequest(h, http.MethodGet, "/api/search?q=something%20conceptual&limit=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("search = %d (%s)", rec.Code, rec.Body.String())
	}
	p := decodeSearch(t, rec.Body.Bytes())
	if len(p.Items) != 1 || !p.HasMore || p.Next == nil {
		t.Fatalf("first page = %+v, want one item with hasMore and a cursor", p)
	}
	rec = itemsRequest(h, http.MethodGet, "/api/search?q=something%20conceptual&limit=1&cursor="+*p.Next, nil)
	p2 := decodeSearch(t, rec.Body.Bytes())
	if len(p2.Items) != 1 || p2.Items[0].ID == p.Items[0].ID {
		t.Errorf("second page = %+v, want a different item", p2.Items)
	}
	if rec := itemsRequest(h, http.MethodGet, "/api/search?q=x", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("short query = %d, want 400", rec.Code)
	}
	if rec := itemsRequest(h, http.MethodGet, "/api/search?q=arch&kinds=nonsense", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("bad kind = %d, want 400", rec.Code)
	}
	if rec := itemsRequest(h, http.MethodGet, "/api/search?q=arch&cursor=not-a-cursor", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("bad cursor = %d, want 400", rec.Code)
	}

	// Degraded: a handler with no cache or embedder still answers from FTS.
	cfg := testConfig(t)
	library, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = library.Close() })
	url := "https://example.test/deg"
	if _, err := library.CreateItem(context.Background(), store.ItemInput{ID: "deg", URL: &url, Title: "Degraded architecture", Kind: model.KindArticle}); err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	plain := New(cfg, slog.New(slog.DiscardHandler), testAssets(), WithStore(library)).Handler()
	rec = itemsRequest(plain, http.MethodGet, "/api/search?q=archi", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("degraded search = %d (%s)", rec.Code, rec.Body.String())
	}
	p = decodeSearch(t, rec.Body.Bytes())
	if len(p.Items) != 1 || !p.Degraded {
		t.Errorf("degraded response = %+v, want the keyword hit and degraded=true", p)
	}
}

func TestRelatedItemsExcludeSelfAndRespectThreshold(t *testing.T) {
	h, _ := searchHandlerFor(t, []float32{1, 0, 0})

	rec := itemsRequest(h, http.MethodGet, "/api/items/deep/related", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("related = %d (%s)", rec.Code, rec.Body.String())
	}
	var rel struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rel); err != nil {
		t.Fatalf("related body: %v", err)
	}
	if len(rel.Items) != 1 || rel.Items[0].ID != "arch" {
		t.Errorf("related(deep) = %+v, want only arch (cosine ~0.69); recipe is 0.1 and deep is excluded", rel.Items)
	}
	rec = itemsRequest(h, http.MethodGet, "/api/items/recipe/related", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &rel)
	rec = itemsRequest(h, http.MethodGet, "/api/items/recipe/related", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &rel); err != nil || len(rel.Items) != 0 {
		t.Errorf("related(recipe) = %+v (%v), want none above 0.6", rel.Items, err)
	}
}

// Paging over the fused ranking must be stable: the old offset-growing
// candidate window let a late item enter both lists on page 2, jump the fused
// order and repeat page 1's result. The fixed window keeps one ranked pool.
func TestSearchPaginationIsStable(t *testing.T) {
	cfg := testConfig(t)
	library, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = library.Close() })
	cache := search.NewCache()
	hook := &testHook{cache: cache, log: slog.New(slog.DiscardHandler)}
	library.SetEmbeddingHook(hook)
	ctx := context.Background()

	// 21 keyword-only matches (FTS ranks 1..21), 21 vector-only items (vec
	// ranks 1..21), and one item ranked 22 in both — it is outside a 21-item
	// window and inside a 22-item one, which is exactly the old boundary.
	for i := 1; i <= 21; i++ {
		id := fmt.Sprintf("f%02d", i)
		url := "https://example.test/" + id
		if _, err := library.CreateItem(ctx, store.ItemInput{ID: id, URL: &url, Title: "alpha " + id, Kind: model.KindArticle}); err != nil {
			t.Fatalf("CreateItem %s: %v", id, err)
		}
	}
	for i := 1; i <= 21; i++ {
		id := fmt.Sprintf("v%02d", i)
		url := "https://example.test/" + id
		if _, err := library.CreateItem(ctx, store.ItemInput{ID: id, URL: &url, Title: "beta " + id, Kind: model.KindArticle}); err != nil {
			t.Fatalf("CreateItem %s: %v", id, err)
		}
		if err := library.SaveEmbedding(ctx, id, "m", []float32{1, 0.001 * float32(i), 0}, "h-"+id); err != nil {
			t.Fatalf("SaveEmbedding %s: %v", id, err)
		}
	}
	url := "https://example.test/x22"
	if _, err := library.CreateItem(ctx, store.ItemInput{ID: "x22", URL: &url, Title: "alpha x22", Kind: model.KindArticle}); err != nil {
		t.Fatalf("CreateItem x22: %v", err)
	}
	if err := library.SaveEmbedding(ctx, "x22", "m", []float32{1, 0.5, 0}, "h-x22"); err != nil {
		t.Fatalf("SaveEmbedding x22: %v", err)
	}
	h := New(cfg, slog.New(slog.DiscardHandler), testAssets(), WithStore(library), WithSearch(cache, fixedEmbedder{vec: []float32{1, 0, 0}})).Handler()

	seen := map[string]bool{}
	cursor := ""
	for pages := 0; pages < 50; pages++ {
		url := "/api/search?q=alpha&limit=1"
		if cursor != "" {
			url += "&cursor=" + cursor
		}
		rec := itemsRequest(h, http.MethodGet, url, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("search page = %d (%s)", rec.Code, rec.Body.String())
		}
		p := decodeSearch(t, rec.Body.Bytes())
		for _, item := range p.Items {
			if seen[item.ID] {
				t.Fatalf("item %s repeated across pages", item.ID)
			}
			seen[item.ID] = true
		}
		if !p.HasMore || p.Next == nil {
			break
		}
		cursor = *p.Next
	}
	if len(seen) != 43 {
		t.Errorf("pages covered %d items, want 43", len(seen))
	}
}
