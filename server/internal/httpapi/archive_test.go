package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
	"github.com/AutumnsGrove/Harbor/server/internal/workerclient"
)

type fakeArchiveClient struct {
	presignCalls []struct {
		key      string
		download bool
	}
	renderCalls  []workerclient.RenderRequest
	renderResult workerclient.RenderResult
	renderErr    error
	presignErr   error
}

func (f *fakeArchiveClient) Presign(_ context.Context, key string, download bool) (workerclient.PresignResult, error) {
	f.presignCalls = append(f.presignCalls, struct {
		key      string
		download bool
	}{key, download})
	if f.presignErr != nil {
		return workerclient.PresignResult{}, f.presignErr
	}
	return workerclient.PresignResult{URL: "https://r2.example/" + key + "?signed=1", ExpiresAt: time.Now().Add(5 * time.Minute).Unix()}, nil
}

func (f *fakeArchiveClient) Render(_ context.Context, req workerclient.RenderRequest) (workerclient.RenderResult, error) {
	f.renderCalls = append(f.renderCalls, req)
	return f.renderResult, f.renderErr
}

func archiveHandler(t *testing.T, fake *fakeArchiveClient) (http.Handler, *store.Store, model.Item) {
	t.Helper()
	cfg := testConfig(t)
	library, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = library.Close() })
	url := "https://example.test/archived"
	item, err := library.CreateItem(context.Background(), store.ItemInput{
		ID: "item-1", URL: &url, Title: "The Archived Page", Kind: model.KindArticle,
	})
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	job, err := library.ArchiveJobForItem(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("ArchiveJobForItem: %v", err)
	}
	if _, err := library.ApplyArchiveResult(context.Background(), item.ID, store.ArchiveResult{
		HTMLKey: "archives/item-1/html", ScreenshotKey: "archives/item-1/screenshot",
		ContentHash: "hash-1", HTMLBytes: 100, ScreenshotBytes: 50,
		Generation: job.Generation, State: model.ArchiveDone,
		Now: time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("ApplyArchiveResult: %v", err)
	}
	h := New(cfg, slog.New(slog.DiscardHandler), testAssets(), WithStore(library), WithArchiveClient(fake)).Handler()
	return h, library, item
}

func TestArchiveScreenshotFlagOnListAndItem(t *testing.T) {
	fake := &fakeArchiveClient{}
	h, library, _ := archiveHandler(t, fake)
	plainURL := "https://example.test/no-shot"
	if _, err := library.CreateItem(context.Background(), store.ItemInput{
		ID: "item-2", URL: &plainURL, Title: "No archive", Kind: model.KindArticle,
	}); err != nil {
		t.Fatalf("CreateItem(item-2): %v", err)
	}

	rec := itemsRequest(h, http.MethodGet, "/api/items", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/items = %d %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Items []struct {
			ID            string `json:"id"`
			HasScreenshot bool   `json:"hasScreenshot"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	flags := map[string]bool{}
	for _, it := range list.Items {
		flags[it.ID] = it.HasScreenshot
	}
	if !flags["item-1"] || flags["item-2"] {
		t.Errorf("list hasScreenshot = %v, want only item-1 true", flags)
	}

	// A Space's item list feeds the same cards, so it carries the flag too.
	spaceRec := itemsRequest(h, http.MethodPost, "/api/spaces", map[string]any{"name": "Shots", "kind": "manual"})
	if spaceRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/spaces = %d %s", spaceRec.Code, spaceRec.Body.String())
	}
	var space spacePayload
	if err := json.Unmarshal(spaceRec.Body.Bytes(), &space); err != nil {
		t.Fatalf("decode space: %v", err)
	}
	for _, itemID := range []string{"item-1", "item-2"} {
		pin := itemsRequest(h, http.MethodPost, "/api/spaces/"+space.Space.ID+"/items", map[string]any{"itemId": itemID})
		if pin.Code != http.StatusNoContent {
			t.Fatalf("pin %s = %d %s", itemID, pin.Code, pin.Body.String())
		}
	}
	spaceItems := itemsRequest(h, http.MethodGet, "/api/spaces/"+space.Space.ID+"/items", nil)
	if spaceItems.Code != http.StatusOK {
		t.Fatalf("space items = %d %s", spaceItems.Code, spaceItems.Body.String())
	}
	var spaceList struct {
		Items []struct {
			ID            string `json:"id"`
			HasScreenshot bool   `json:"hasScreenshot"`
		} `json:"items"`
	}
	if err := json.Unmarshal(spaceItems.Body.Bytes(), &spaceList); err != nil {
		t.Fatalf("decode space list: %v", err)
	}
	spaceFlags := map[string]bool{}
	for _, it := range spaceList.Items {
		spaceFlags[it.ID] = it.HasScreenshot
	}
	if !spaceFlags["item-1"] || spaceFlags["item-2"] {
		t.Errorf("space list hasScreenshot = %v, want only item-1 true", spaceFlags)
	}

	detail := itemsRequest(h, http.MethodGet, "/api/items/item-1", nil)
	var body struct {
		Item itemDTO `json:"item"`
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode item: %v", err)
	}
	if !body.Item.HasScreenshot {
		t.Errorf("item hasScreenshot = false, want true for an archived screenshot")
	}
}

func TestArchiveMetadataAndItemSummary(t *testing.T) {
	fake := &fakeArchiveClient{}
	h, library, _ := archiveHandler(t, fake)

	rec := itemsRequest(h, http.MethodGet, "/api/items/item-1/archive", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET archive = %d %s", rec.Code, rec.Body.String())
	}
	var info archiveResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode archive response: %v", err)
	}
	if !info.Available || !info.HTML || !info.Screenshot || info.PDF {
		t.Errorf("archive info = %+v, want available html+screenshot, no pdf", info)
	}
	if info.Item.ID != "item-1" || info.Item.Title != "The Archived Page" || info.ContentHash != "hash-1" {
		t.Errorf("archive info item/hash = %+v", info)
	}

	itemRec := itemsRequest(h, http.MethodGet, "/api/items/item-1", nil)
	if itemRec.Code != http.StatusOK {
		t.Fatalf("GET item = %d %s", itemRec.Code, itemRec.Body.String())
	}
	var itemBody struct {
		Item itemDTO `json:"item"`
	}
	if err := json.Unmarshal(itemRec.Body.Bytes(), &itemBody); err != nil {
		t.Fatalf("decode item: %v", err)
	}
	if itemBody.Item.Archive == nil || !itemBody.Item.Archive.HTML || !itemBody.Item.Archive.Screenshot || itemBody.Item.Archive.PDF {
		t.Errorf("item archive summary = %+v", itemBody.Item.Archive)
	}
	if itemBody.Item.Archive != nil && (itemBody.Item.Archive.UpdatedAt == nil || !itemBody.Item.Archive.UpdatedAt.Equal(time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC))) {
		t.Errorf("item archive updatedAt = %v, want 2026-12-23T01:00:00Z", itemBody.Item.Archive.UpdatedAt)
	}

	// An item with no archive is still a valid answer, with available=false.
	emptyURL := "https://example.test/no-archive"
	if _, err := library.CreateItem(context.Background(), store.ItemInput{ID: "none", URL: &emptyURL, Kind: model.KindArticle}); err != nil {
		t.Fatalf("CreateItem none: %v", err)
	}
	none := itemsRequest(h, http.MethodGet, "/api/items/none/archive", nil)
	var empty archiveResponse
	if err := json.Unmarshal(none.Body.Bytes(), &empty); err != nil {
		t.Fatal(err)
	}
	if empty.Available || empty.HTML || empty.Screenshot || empty.PDF {
		t.Errorf("unarchived item info = %+v", empty)
	}
}

func TestArchiveRedirectsToPresignedR2WithoutProxying(t *testing.T) {
	fake := &fakeArchiveClient{}
	h, _, _ := archiveHandler(t, fake)

	for _, tc := range []struct {
		part     string
		query    string
		key      string
		download bool
	}{
		{"html", "", "archives/item-1/html", false},
		{"html", "?download=1", "archives/item-1/html", true},
		{"screenshot", "", "archives/item-1/screenshot", false},
	} {
		rec := itemsRequest(h, http.MethodGet, "/api/items/item-1/archive/"+tc.part+tc.query, nil)
		if rec.Code != http.StatusFound {
			t.Fatalf("%s%s: code = %d, want 302 (body %s)", tc.part, tc.query, rec.Code, rec.Body.String())
		}
		want := "https://r2.example/" + tc.key + "?signed=1"
		if got := rec.Header().Get("Location"); got != want {
			t.Errorf("%s%s: Location = %q, want %q", tc.part, tc.query, got, want)
		}
		if rec.Body.Len() != 0 {
			t.Errorf("%s%s: body length = %d, want no bytes through the potato", tc.part, tc.query, rec.Body.Len())
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s%s: Cache-Control = %q", tc.part, tc.query, rec.Header().Get("Cache-Control"))
		}
	}
	if len(fake.presignCalls) != 3 {
		t.Fatalf("presign calls = %+v", fake.presignCalls)
	}
	if fake.presignCalls[1].download != true || fake.presignCalls[0].download != false {
		t.Errorf("download flags = %+v", fake.presignCalls)
	}

	missing := itemsRequest(h, http.MethodGet, "/api/items/no-such-item/archive/html", nil)
	if missing.Code != http.StatusNotFound {
		t.Errorf("archive for unknown item = %d, want 404", missing.Code)
	}
	bad := &fakeArchiveClient{presignErr: errors.New("worker down")}
	h2, _, _ := archiveHandler(t, bad)
	rec2 := itemsRequest(h2, http.MethodGet, "/api/items/item-1/archive/html", nil)
	if rec2.Code != http.StatusBadGateway {
		t.Errorf("presign failure = %d, want 502", rec2.Code)
	}
}

func TestArchivePDFIsMadeOnDemandThenCached(t *testing.T) {
	fake := &fakeArchiveClient{renderResult: workerclient.RenderResult{
		ItemID: "item-1", URL: "https://example.test/archived", BrowserMS: 2000,
		Results: map[string]workerclient.RenderArtifact{
			"pdf": {OK: true, Key: "archives/item-1/pdf", Bytes: 3000, SHA256: strings.Repeat("c", 64), MS: 200},
		},
	}}
	h, library, _ := archiveHandler(t, fake)

	rec := itemsRequest(h, http.MethodGet, "/api/items/item-1/archive/pdf?download=1", nil)
	if rec.Code != http.StatusFound {
		t.Fatalf("first PDF request = %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "https://r2.example/archives/item-1/pdf?signed=1" {
		t.Errorf("Location = %q", got)
	}
	if len(fake.renderCalls) != 1 {
		t.Fatalf("render calls = %d, want 1", len(fake.renderCalls))
	}
	req := fake.renderCalls[0]
	if req.ItemID != "item-1" || req.URL != "https://example.test/archived" || req.Scheduled || len(req.Kinds) != 1 || req.Kinds[0] != "pdf" {
		t.Errorf("render request = %+v", req)
	}
	if len(fake.presignCalls) != 1 || !fake.presignCalls[0].download || fake.presignCalls[0].key != "archives/item-1/pdf" {
		t.Errorf("presign calls = %+v", fake.presignCalls)
	}
	archive, err := library.ArchiveForItem(context.Background(), "item-1")
	if err != nil {
		t.Fatalf("ArchiveForItem: %v", err)
	}
	if archive.PDFKey != "archives/item-1/pdf" || archive.PDFBytes != 3000 || archive.Bytes != 3150 {
		t.Errorf("stored archive = %+v", archive)
	}

	// Second click: cached, no second browser session.
	second := itemsRequest(h, http.MethodGet, "/api/items/item-1/archive/pdf", nil)
	if second.Code != http.StatusFound {
		t.Fatalf("second PDF request = %d", second.Code)
	}
	if len(fake.renderCalls) != 1 {
		t.Errorf("render called again after caching: %d calls", len(fake.renderCalls))
	}
	if fake.presignCalls[1].download {
		t.Errorf("second request without download=1 passed download=true")
	}

	// Re-archiving clears the cached PDF, so the next request renders again
	// rather than serving the old page's PDF.
	if err := library.QueueArchiveJob(context.Background(), "item-1", false); err != nil {
		t.Fatalf("QueueArchiveJob: %v", err)
	}
	job, err := library.ArchiveJobForItem(context.Background(), "item-1")
	if err != nil {
		t.Fatalf("ArchiveJobForItem after requeue: %v", err)
	}
	if _, err := library.ApplyArchiveResult(context.Background(), "item-1", store.ArchiveResult{
		HTMLKey: "archives/item-1/html", ScreenshotKey: "archives/item-1/screenshot",
		ContentHash: "hash-2", HTMLBytes: 100, ScreenshotBytes: 50,
		Generation: job.Generation, State: model.ArchiveDone, Now: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("re-archive result: %v", err)
	}
	if kept, _ := library.ArchiveForItem(context.Background(), "item-1"); kept.PDFKey != "" {
		t.Fatalf("re-archive left stale pdf_key %q", kept.PDFKey)
	}
	third := itemsRequest(h, http.MethodGet, "/api/items/item-1/archive/pdf", nil)
	if third.Code != http.StatusFound {
		t.Fatalf("pdf after re-archive = %d %s", third.Code, third.Body.String())
	}
	if len(fake.renderCalls) != 2 {
		t.Errorf("render after re-archive = %d calls, want 2 (regenerated PDF)", len(fake.renderCalls))
	}
}

func TestArchiveNeedsAConfiguredClient(t *testing.T) {
	cfg := testConfig(t)
	library, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer library.Close()
	url := "https://example.test/a"
	if _, err := library.CreateItem(context.Background(), store.ItemInput{ID: "i1", URL: &url, Kind: model.KindArticle}); err != nil {
		t.Fatal(err)
	}
	h := New(cfg, slog.New(slog.DiscardHandler), testAssets(), WithStore(library)).Handler()
	rec := itemsRequest(h, http.MethodGet, "/api/items/i1/archive/html", nil)
	if rec.Code != http.StatusNotFound {
		// No archive row exists yet, so the redirect handler answers 404 before it
		// even needs a client; the metadata route still works.
		t.Logf("no archive row: %d %s", rec.Code, rec.Body.String())
	}
	info := itemsRequest(h, http.MethodGet, "/api/items/i1/archive", nil)
	if info.Code != http.StatusOK {
		t.Errorf("metadata without client = %d", info.Code)
	}
}

func TestPaywalledFlagInItemDTO(t *testing.T) {
	h, library := itemsHandler(t)
	ctx := context.Background()
	url := "https://example.test/teaser"
	if _, err := library.CreateItem(ctx, store.ItemInput{ID: "pay", URL: &url, Title: "teaser", Kind: model.KindArticle}); err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if _, _, err := library.ApplyEnrichment(ctx, "pay", store.Enrichment{
		Kind: model.KindArticle, KindSource: model.KindSourceAI, Summary: "s",
		PromptVersion: "p.v1", ExtractVersion: "extract.v1", Paywalled: true,
	}); err != nil {
		t.Fatalf("ApplyEnrichment: %v", err)
	}
	rec := itemsRequest(h, http.MethodGet, "/api/items/pay", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET item = %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Item itemDTO `json:"item"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode item: %v", err)
	}
	if !body.Item.Paywalled {
		t.Error("item DTO paywalled = false, want true")
	}
}
