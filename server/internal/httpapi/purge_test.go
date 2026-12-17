package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

type recordDeleter struct{ keys []string }

func (r *recordDeleter) DeleteObjects(_ context.Context, keys []string) (int, error) {
	r.keys = append(r.keys, keys...)
	return len(keys), nil
}

func TestBulkPurgeCleansFilesAndWorkerObjects(t *testing.T) {
	cfg := testConfig(t)
	library, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = library.Close() })
	deleter := &recordDeleter{}
	h := New(cfg, slog.New(slog.DiscardHandler), testAssets(), WithStore(library), WithObjects(deleter)).Handler()

	ctx := context.Background()
	sha := strings.Repeat("c", 64)
	url := "https://example.test/doomed"
	if _, err := library.CreateItem(ctx, store.ItemInput{ID: "doomed", URL: &url, Title: "Doomed", Kind: model.KindArticle}); err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if _, err := library.AddMedia(ctx, model.Media{
		ItemID: "doomed", Kind: model.MediaImage, SHA256: sha,
		LocalPath: "cc/" + sha, R2Key: "media/cc/" + sha,
	}); err != nil {
		t.Fatalf("AddMedia: %v", err)
	}
	mediaDir := filepath.Join(cfg.DataDir, "media", "cc")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	local := filepath.Join(mediaDir, sha)
	if err := os.WriteFile(local, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := library.SoftDeleteItem(ctx, "doomed"); err != nil {
		t.Fatalf("SoftDeleteItem: %v", err)
	}

	rec := itemsRequest(h, http.MethodPost, "/api/bulk", map[string]any{"action": "purge", "ids": []string{"doomed"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("purge = %d (%s)", rec.Code, rec.Body.String())
	}
	var res bulkResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res.Changed != 1 {
		t.Errorf("purge changed = %d, want 1", res.Changed)
	}
	if _, err := os.Stat(local); !os.IsNotExist(err) {
		t.Errorf("local media file survived the purge (err %v)", err)
	}
	if len(deleter.keys) != 1 || deleter.keys[0] != "media/cc/"+sha {
		t.Errorf("worker deleted keys = %v", deleter.keys)
	}
	if _, err := library.GetItem(ctx, "doomed"); err == nil {
		t.Error("row survived the purge")
	}
}
