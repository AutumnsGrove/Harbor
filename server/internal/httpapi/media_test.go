package httpapi

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/media"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

func testPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func mediaHandlerWithCap(t *testing.T, capBytes int64) (http.Handler, *store.Store, *media.Store) {
	t.Helper()
	cfg := testConfig(t)
	library, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = library.Close() })
	ms, err := media.New(filepath.Join(cfg.DataDir, "media"))
	if err != nil {
		t.Fatalf("media.New: %v", err)
	}
	if capBytes > 0 {
		ms.WithMaxBytes(capBytes)
	}
	h := New(cfg, slog.New(slog.DiscardHandler), testAssets(), WithStore(library), WithMedia(ms)).Handler()
	return h, library, ms
}

func mediaHandler(t *testing.T) (http.Handler, *store.Store, *media.Store) {
	t.Helper()
	return mediaHandlerWithCap(t, 0)
}

type uploadFile struct {
	filename string
	data     []byte
}

func uploadRequest(h http.Handler, method, target string, fields map[string]string, files []uploadFile) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for key, value := range fields {
		_ = mw.WriteField(key, value)
	}
	for _, f := range files {
		part, _ := mw.CreateFormFile("image", f.filename)
		_, _ = part.Write(f.data)
	}
	_ = mw.Close()
	req := httptest.NewRequest(method, target, &buf)
	req.Host = "localhost"
	req.Header.Set(identityHeader, "autumn@grove.place")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func mediaReq(h http.Handler, method, target string, extra map[string]string) *httptest.ResponseRecorder {
	headers := map[string]string{identityHeader: "autumn@grove.place"}
	for k, v := range extra {
		headers[k] = v
	}
	return request(h, method, target, headers)
}

func TestUploadANewImageItemAndServeIt(t *testing.T) {
	h, _, ms := mediaHandler(t)
	pngBytes := testPNG(t, color.RGBA{R: 20, G: 120, B: 110, A: 255})

	rec := uploadRequest(h, http.MethodPost, "/api/items/upload", map[string]string{
		"note": "a screenshot from the phone", "readLater": "true",
	}, []uploadFile{{filename: "screenshot.png", data: pngBytes}})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/items/upload = %d (%s), want 201", rec.Code, rec.Body.String())
	}
	var saved struct {
		Item struct {
			ID          string     `json:"id"`
			Title       string     `json:"title"`
			Kind        string     `json:"kind"`
			Source      string     `json:"source"`
			State       string     `json:"state"`
			Note        string     `json:"note"`
			ReadLater   bool       `json:"readLater"`
			Cover       string     `json:"cover"`
			CoverSource string     `json:"coverSource"`
			Media       []mediaDTO `json:"media"`
		} `json:"item"`
		Merged bool `json:"merged"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("response is not JSON: %v (%s)", err, rec.Body.String())
	}
	it := saved.Item
	if it.Kind != "image" || it.Title != "screenshot" || it.Source != "app" || it.State != "ready" {
		t.Errorf("item = kind %q title %q source %q state %q", it.Kind, it.Title, it.Source, it.State)
	}
	if it.Note != "a screenshot from the phone" || !it.ReadLater || it.Cover == "" || it.CoverSource != "custom" {
		t.Errorf("note/readLater/cover = %q/%v/%q/%q", it.Note, it.ReadLater, it.Cover, it.CoverSource)
	}
	if len(it.Media) != 1 || it.Media[0].SHA256 == "" || it.Media[0].Width == nil || *it.Media[0].Width != 32 {
		t.Fatalf("media = %+v, want one 32x24 attachment", it.Media)
	}
	sha := it.Media[0].SHA256
	if _, err := os.Stat(filepath.Join(ms.Root(), sha[:2], sha)); err != nil {
		t.Errorf("original blob missing: %v", err)
	}
	if ok, _ := ms.HasThumb(sha); !ok {
		t.Error("thumbnail was not stored")
	}

	// The original serves with its type, immutable caching and Range.
	rec = mediaReq(h, http.MethodGet, "/api/media/"+sha, nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pngBytes) {
		t.Errorf("GET original = %d, %d bytes; want %d", rec.Code, rec.Body.Len(), len(pngBytes))
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("original content-type = %q, want image/png", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("cache-control = %q, want immutable", cc)
	}
	rec = mediaReq(h, http.MethodGet, "/api/media/"+sha, map[string]string{"Range": "bytes=0-3"})
	if rec.Code != http.StatusPartialContent || !bytes.Equal(rec.Body.Bytes(), pngBytes[:4]) {
		t.Errorf("Range = %d, %d bytes; want 206 and first four bytes", rec.Code, rec.Body.Len())
	}

	// The thumbnail is JPEG, and the card cover is that same thumbnail.
	rec = mediaReq(h, http.MethodGet, "/api/media/"+sha+"/thumb", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" || rec.Body.Len() == 0 {
		t.Errorf("thumb = %d %q %d bytes", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}
	thumb := rec.Body.Bytes()
	if len(thumb) < 2 || thumb[0] != 0xFF || thumb[1] != 0xD8 {
		t.Errorf("thumb does not look like a JPEG: %x", thumb[:min(4, len(thumb))])
	}
	rec = mediaReq(h, http.MethodGet, "/api/items/"+it.ID+"/cover", nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), thumb) {
		t.Errorf("GET cover = %d, want the thumbnail bytes", rec.Code)
	}

	// Bad paths are clean 404s.
	for _, p := range []string{"/api/media/not-a-sha", "/api/media/" + sha + "/else"} {
		if rec := mediaReq(h, http.MethodGet, p, nil); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", p, rec.Code)
		}
	}
}

func TestAttachImagesToAnExistingItem(t *testing.T) {
	h, _, _ := mediaHandler(t)
	saved := saveItem(t, h, map[string]any{"note": "a note that wants pictures"})
	target := "/api/items/" + saved.Item.ID + "/media"
	first := testPNG(t, color.RGBA{R: 200, G: 60, B: 90, A: 255})
	second := testPNG(t, color.RGBA{R: 30, G: 90, B: 200, A: 255})

	rec := uploadRequest(h, http.MethodPost, target, nil, []uploadFile{{filename: "one.png", data: first}})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST media = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	var detail struct {
		Item struct {
			Cover       string     `json:"cover"`
			CoverSource string     `json:"coverSource"`
			Media       []mediaDTO `json:"media"`
		} `json:"item"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Item.Media) != 1 || detail.Item.Media[0].Filename != "one.png" {
		t.Errorf("media = %+v", detail.Item.Media)
	}
	if detail.Item.Cover == "" || detail.Item.CoverSource != "custom" {
		t.Errorf("a picture-less item did not adopt the image as its cover: %q/%q", detail.Item.Cover, detail.Item.CoverSource)
	}

	// Attaching the same bytes again is the same attachment, not a duplicate.
	rec = uploadRequest(h, http.MethodPost, target, nil, []uploadFile{{filename: "again.png", data: first}})
	if rec.Code != http.StatusOK {
		t.Fatalf("second POST = %d (%s)", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if len(detail.Item.Media) != 1 {
		t.Errorf("duplicate attachment produced %d rows, want 1", len(detail.Item.Media))
	}

	// A second different image joins the gallery.
	rec = uploadRequest(h, http.MethodPost, target, nil, []uploadFile{{filename: "two.png", data: second}})
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if rec.Code != http.StatusOK || len(detail.Item.Media) != 2 {
		t.Errorf("second image = %d with %d rows, want 200 and 2", rec.Code, len(detail.Item.Media))
	}

	// Missing item, deleted item and an empty upload are refused.
	if rec := uploadRequest(h, http.MethodPost, "/api/items/missing/media", nil, []uploadFile{{filename: "x.png", data: first}}); rec.Code != http.StatusNotFound {
		t.Errorf("missing item = %d, want 404", rec.Code)
	}
	if rec := uploadRequest(h, http.MethodPost, target, nil, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("empty upload = %d, want 400", rec.Code)
	}
	if err := deleteOnlyItem(h, saved.Item.ID); err != nil {
		t.Fatal(err)
	}
	if rec := uploadRequest(h, http.MethodPost, target, nil, []uploadFile{{filename: "x.png", data: first}}); rec.Code != http.StatusConflict {
		t.Errorf("deleted item = %d, want 409", rec.Code)
	}
}

func deleteOnlyItem(h http.Handler, id string) error {
	rec := itemsRequest(h, http.MethodDelete, "/api/items/"+id, nil)
	if rec.Code != http.StatusNoContent {
		return errStatus(rec.Code)
	}
	return nil
}

type errStatus int

func (e errStatus) Error() string { return "unexpected status " + http.StatusText(int(e)) }

func TestUploadRefusesNonImagesAndOversize(t *testing.T) {
	h, library, ms := mediaHandler(t)
	rec := uploadRequest(h, http.MethodPost, "/api/items/upload", nil, []uploadFile{{filename: "notes.txt", data: []byte("not a picture")}})
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("non-image upload = %d (%s), want 415", rec.Code, rec.Body.String())
	}
	items, err := library.ListItems(t.Context(), store.ListOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Errorf("a refused upload created %d items", len(items))
	}
	files := 0
	_ = filepath.Walk(ms.Root(), func(_ string, info os.FileInfo, _ error) error {
		if info != nil && !info.IsDir() && !strings.HasPrefix(info.Name(), ".") {
			files++
		}
		return nil
	})
	if files != 0 {
		t.Errorf("a refused upload left %d files behind", files)
	}

	// The per-blob cap is enforced while streaming and maps to 413.
	smallH, smallLibrary, _ := mediaHandlerWithCap(t, 64)
	rec = uploadRequest(smallH, http.MethodPost, "/api/items/upload", nil, []uploadFile{{filename: "big.png", data: testPNG(t, color.RGBA{R: 1, G: 2, B: 3, A: 255})}})
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversize upload = %d (%s), want 413", rec.Code, rec.Body.String())
	}
	items, _ = smallLibrary.ListItems(t.Context(), store.ListOptions{Limit: 10})
	if len(items) != 0 {
		t.Errorf("an oversize upload created %d items", len(items))
	}
}

func TestUploadWithAURLMergesAndKeepsThePicture(t *testing.T) {
	h, _, _ := mediaHandler(t)
	existing := saveItem(t, h, map[string]any{"url": "https://example.com/thing", "note": "first thought"})
	rec := uploadRequest(h, http.MethodPost, "/api/items/upload", map[string]string{
		"url": "https://example.com/thing", "note": "second thought",
	}, []uploadFile{{filename: "shot.png", data: testPNG(t, color.RGBA{R: 10, G: 20, B: 30, A: 255})}})
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload with url = %d (%s), want 201", rec.Code, rec.Body.String())
	}
	var out struct {
		Item struct {
			ID    string     `json:"id"`
			Kind  string     `json:"kind"`
			Note  string     `json:"note"`
			Media []mediaDTO `json:"media"`
		} `json:"item"`
		Merged bool `json:"merged"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Merged || out.Item.ID != existing.Item.ID || out.Item.Kind != "article" || !strings.Contains(out.Item.Note, "second thought") || len(out.Item.Media) != 1 {
		t.Errorf("merged upload = merged %v id %s kind %q note %q media %d", out.Merged, out.Item.ID, out.Item.Kind, out.Item.Note, len(out.Item.Media))
	}
}

// Keep io imported for the Range/read helpers in this file's future growth.
var _ = io.EOF
