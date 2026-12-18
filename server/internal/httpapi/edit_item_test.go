package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/cover"
	"github.com/AutumnsGrove/Harbor/server/internal/fetch"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

type editedResponse struct {
	Item struct {
		ID          string     `json:"id"`
		URL         string     `json:"url"`
		Title       string     `json:"title"`
		Cover       string     `json:"cover"`
		CoverSource string     `json:"coverSource"`
		Edited      []string   `json:"edited"`
		CreatedAt   time.Time  `json:"createdAt"`
		SavedAt     time.Time  `json:"savedAt"`
		State       string     `json:"state"`
		UpdatedAt   time.Time  `json:"updatedAt"`
		DeletedAt   *time.Time `json:"deletedAt"`
	} `json:"item"`
	Adjusted []string `json:"adjusted"`
}

func decodeEdited(t *testing.T, rec *httptest.ResponseRecorder) editedResponse {
	t.Helper()
	var out editedResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v (%s)", err, rec.Body.String())
	}
	return out
}

func TestPatchTakesDatesAndALink(t *testing.T) {
	h, _ := itemsHandler(t)
	saved := saveItem(t, h, map[string]any{"url": "https://example.com/a"})
	target := "/api/items/" + saved.Item.ID

	rec := itemsRequest(h, http.MethodPatch, target, map[string]any{
		"createdAt": "2020-01-02T03:04:05Z", "savedAt": "2021-06-07T08:09:10Z",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH dates = %d (%s)", rec.Code, rec.Body.String())
	}
	got := decodeEdited(t, rec)
	if got.Item.CreatedAt.Year() != 2020 || got.Item.SavedAt.Year() != 2021 {
		t.Errorf("dates = %v / %v", got.Item.CreatedAt, got.Item.SavedAt)
	}
	if len(got.Adjusted) != 0 {
		t.Errorf("adjusted = %v, want none", got.Adjusted)
	}
	if strings.Join(got.Item.Edited, ",") != "createdAt,savedAt" {
		t.Errorf("edited = %v", got.Item.Edited)
	}

	// An original date past the saved one moves the saved date, and says so.
	rec = itemsRequest(h, http.MethodPatch, target, map[string]any{"createdAt": "2022-01-01T00:00:00Z"})
	got = decodeEdited(t, rec)
	if len(got.Adjusted) != 1 || got.Adjusted[0] != "savedAt" {
		t.Errorf("adjusted = %v, want [savedAt]", got.Adjusted)
	}

	rec = itemsRequest(h, http.MethodPatch, target, map[string]any{"url": "https://Example.com/b?utm_source=x#frag"})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH url = %d (%s)", rec.Code, rec.Body.String())
	}
	got = decodeEdited(t, rec)
	if got.Item.URL != "https://example.com/b" || got.Item.State != "queued" {
		t.Errorf("url/state = %q / %q", got.Item.URL, got.Item.State)
	}
}

func TestPatchRefusesBadDatesAndLinks(t *testing.T) {
	h, _ := itemsHandler(t)
	a := saveItem(t, h, map[string]any{"url": "https://example.com/a"})
	saveItem(t, h, map[string]any{"url": "https://example.com/b"})
	target := "/api/items/" + a.Item.ID
	future := time.Now().UTC().Add(72 * time.Hour).Format(time.RFC3339)

	for name, tc := range map[string]struct {
		body map[string]any
		want int
	}{
		"unparseable createdAt": {map[string]any{"createdAt": "yesterday"}, http.StatusUnprocessableEntity},
		"unparseable savedAt":   {map[string]any{"savedAt": "2021-13-45"}, http.StatusUnprocessableEntity},
		"future createdAt":      {map[string]any{"createdAt": future}, http.StatusUnprocessableEntity},
		"future savedAt":        {map[string]any{"savedAt": future}, http.StatusUnprocessableEntity},
		"before 1970":           {map[string]any{"createdAt": "1850-01-01T00:00:00Z"}, http.StatusUnprocessableEntity},
		"wrong order":           {map[string]any{"createdAt": "2024-01-01T00:00:00Z", "savedAt": "2023-01-01T00:00:00Z"}, http.StatusUnprocessableEntity},
		"empty link":            {map[string]any{"url": "  "}, http.StatusUnprocessableEntity},
		"not a link":            {map[string]any{"url": "not a url"}, http.StatusUnprocessableEntity},
		"a link already saved":  {map[string]any{"url": "https://example.com/b"}, http.StatusConflict},
		"unknown cover choice":  {map[string]any{"coverSource": "custom"}, http.StatusBadRequest},
		"unknown reset":         {map[string]any{"reset": []string{"nonsense"}}, http.StatusUnprocessableEntity},
	} {
		if rec := itemsRequest(h, http.MethodPatch, target, tc.body); rec.Code != tc.want {
			t.Errorf("%s: PATCH = %d (%s), want %d", name, rec.Code, rec.Body.String(), tc.want)
		}
	}
	// Nothing above changed the item.
	got := decodeEdited(t, itemsRequest(h, http.MethodGet, target, nil))
	if len(got.Item.Edited) != 0 {
		t.Errorf("a refused edit left marks: %v", got.Item.Edited)
	}
}

func pngBody(extra int) []byte {
	return append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, extra)...)
}

func putCover(h http.Handler, id, contentType string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPut, "/api/items/"+id+"/cover", bytes.NewReader(body))
	req.Host = "localhost"
	req.Header.Set(identityHeader, "autumn@grove.place")
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func getCover(h http.Handler, id string) *httptest.ResponseRecorder {
	return request(h, http.MethodGet, "/api/items/"+id+"/cover", map[string]string{identityHeader: "autumn@grove.place"})
}

func TestUploadReplaceRemoveAndRestoreAPicture(t *testing.T) {
	pageImage := []byte("\x89PNG\r\n\x1a\npage image")
	h, library := coverHandler(t, &stubFetcher{body: pageImage, kind: "image/png"})
	seedCovered(t, library, "a", `{"image":"https://example.test/og.png"}`)

	pageVersion := decodeEdited(t, itemsRequest(h, http.MethodGet, "/api/items/a", nil)).Item.Cover
	if pageVersion == "" {
		t.Fatal("the page image should give a cover version")
	}

	// Upload: the card now serves the person's bytes under a new version.
	upload := pngBody(40)
	rec := putCover(h, "a", "image/png", upload)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT cover = %d (%s)", rec.Code, rec.Body.String())
	}
	got := decodeEdited(t, rec)
	if got.Item.CoverSource != "custom" || got.Item.Cover == "" || got.Item.Cover == pageVersion {
		t.Errorf("after upload source=%q cover=%q (page %q)", got.Item.CoverSource, got.Item.Cover, pageVersion)
	}
	if served := getCover(h, "a"); served.Code != http.StatusOK || !bytes.Equal(served.Body.Bytes(), upload) {
		t.Errorf("GET cover after upload = %d, want the uploaded bytes", served.Code)
	}

	// Replacing with another upload removes the first from the cover store.
	if rec := putCover(h, "a", "image/png", pngBody(80)); rec.Code != http.StatusOK {
		t.Fatalf("second PUT = %d", rec.Code)
	}

	// Remove: a clean 404 and no cover version, so the painted cover shows.
	rec = itemsRequest(h, http.MethodDelete, "/api/items/a/cover", nil)
	got = decodeEdited(t, rec)
	if rec.Code != http.StatusOK || got.Item.CoverSource != "none" || got.Item.Cover != "" {
		t.Errorf("DELETE cover = %d source=%q cover=%q", rec.Code, got.Item.CoverSource, got.Item.Cover)
	}
	if served := getCover(h, "a"); served.Code != http.StatusNotFound {
		t.Errorf("GET cover after remove = %d, want 404", served.Code)
	}

	// Restore the page's own.
	rec = itemsRequest(h, http.MethodPatch, "/api/items/a", map[string]any{"coverSource": "page"})
	got = decodeEdited(t, rec)
	if got.Item.Cover != pageVersion {
		t.Errorf("restored cover = %q, want the page's %q", got.Item.Cover, pageVersion)
	}
	if served := getCover(h, "a"); served.Code != http.StatusOK || !bytes.Equal(served.Body.Bytes(), pageImage) {
		t.Errorf("GET cover after restore = %d, want the page's bytes", served.Code)
	}
}

func TestACoverEditSurvivesATryAgain(t *testing.T) {
	h, library := coverHandler(t, &stubFetcher{body: coverPNG, kind: "image/png"})
	seedCovered(t, library, "a", `{"image":"https://example.test/og.png"}`)
	if rec := putCover(h, "a", "image/png", pngBody(10)); rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d", rec.Code)
	}
	before := decodeEdited(t, itemsRequest(h, http.MethodGet, "/api/items/a", nil)).Item.Cover

	if rec := itemsRequest(h, http.MethodPost, "/api/items/a/retry", nil); rec.Code != http.StatusOK && rec.Code != http.StatusNotFound {
		t.Logf("retry = %d", rec.Code)
	}
	if _, _, err := library.ApplyEnrichment(context.Background(), "a", store.Enrichment{
		Kind: "article", OGJSON: `{"image":"https://example.test/other.png"}`,
	}); err != nil {
		t.Fatal(err)
	}
	after := decodeEdited(t, itemsRequest(h, http.MethodGet, "/api/items/a", nil)).Item
	if after.Cover != before || after.CoverSource != "custom" {
		t.Errorf("cover %q source %q after enrichment, want %q custom", after.Cover, after.CoverSource, before)
	}
}

func TestPicturesRefuseWhatIsNotAPictureOrTooBig(t *testing.T) {
	h, library := coverHandler(t, &stubFetcher{err: errors.New("fetch: address is private")})
	seedCovered(t, library, "a", `{}`)

	if rec := putCover(h, "a", "image/png", []byte("<html>not an image</html>")); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("non-image upload = %d, want 415", rec.Code)
	}
	if rec := putCover(h, "a", "image/png", pngBody(int(cover.MaxBytes)+10)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversize upload = %d, want 413", rec.Code)
	}
	if rec := putCover(h, "a", "application/json", []byte(`{"url":"http://127.0.0.1/x.png"}`)); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("unreachable or private address = %d, want 422", rec.Code)
	}
	if rec := putCover(h, "a", "application/json", []byte(`{"url":""}`)); rec.Code != http.StatusBadRequest {
		t.Errorf("empty address = %d, want 400", rec.Code)
	}
	if rec := putCover(h, "missing", "image/png", pngBody(5)); rec.Code != http.StatusNotFound {
		t.Errorf("unknown item = %d, want 404", rec.Code)
	}
	got := decodeEdited(t, itemsRequest(h, http.MethodGet, "/api/items/a", nil))
	if got.Item.CoverSource != "" {
		t.Errorf("a refused picture changed the cover to %q", got.Item.CoverSource)
	}
}

func TestAPastedAddressIsFetchedThroughTheGuard(t *testing.T) {
	fetcher := &stubFetcher{body: coverPNG, kind: "image/png"}
	h, library := coverHandler(t, fetcher)
	seedCovered(t, library, "a", `{}`)

	rec := putCover(h, "a", "application/json", []byte(`{"url":"https://images.example/pic.png"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT url = %d (%s)", rec.Code, rec.Body.String())
	}
	if fetcher.asked != "https://images.example/pic.png" {
		t.Errorf("fetched %q, want the pasted address", fetcher.asked)
	}
	if served := getCover(h, "a"); served.Code != http.StatusOK || !bytes.Equal(served.Body.Bytes(), coverPNG) {
		t.Errorf("GET cover = %d", served.Code)
	}
	// An SVG is not a picture Harbor will keep.
	fetcher.kind = "image/svg+xml"
	if rec := putCover(h, "a", "application/json", []byte(`{"url":"https://images.example/x.svg"}`)); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("svg address = %d, want 415", rec.Code)
	}
}

func TestPrivateAddressesNeverReachTheNetwork(t *testing.T) {
	h, library := coverHandler(t, cover.HTTP{Client: fetch.New()})
	seedCovered(t, library, "a", `{}`)
	rec := putCover(h, "a", "application/json", []byte(`{"url":"http://127.0.0.1:1/x.png"}`))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("private address = %d, want 422", rec.Code)
	}
}

func TestRestoringThePagePictureByPatchDeletesTheUpload(t *testing.T) {
	cfg := testConfig(t)
	library, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = library.Close() })
	dir := t.TempDir()
	covers, err := cover.Open(dir, &stubFetcher{body: coverPNG, kind: "image/png"}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	h := New(cfg, slog.New(slog.DiscardHandler), testAssets(), WithStore(library), WithCovers(covers)).Handler()
	seedCovered(t, library, "a", `{}`)

	if rec := putCover(h, "a", "image/png", pngBody(20)); rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d", rec.Code)
	}
	if left, _ := os.ReadDir(dir); len(left) == 0 {
		t.Fatal("the upload should be on disk")
	}
	for _, source := range []string{"page", "none"} {
		if rec := putCover(h, "a", "image/png", pngBody(20)); rec.Code != http.StatusOK {
			t.Fatalf("PUT = %d", rec.Code)
		}
		if rec := itemsRequest(h, http.MethodPatch, "/api/items/a", map[string]any{"coverSource": source}); rec.Code != http.StatusOK {
			t.Fatalf("PATCH %s = %d", source, rec.Code)
		}
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Errorf("after PATCH %s the cover store still holds %v", source, left)
		}
	}
}
