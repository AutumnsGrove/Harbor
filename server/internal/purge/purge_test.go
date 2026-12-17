package purge

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

type fakeDeleter struct {
	keys []string
	fail bool
}

func (f *fakeDeleter) DeleteObjects(_ context.Context, keys []string) (int, error) {
	f.keys = append(f.keys, keys...)
	if f.fail {
		return 0, os.ErrPermission
	}
	return len(keys), nil
}

func TestLoopPassPurgesExpiredItems(t *testing.T) {
	dir := t.TempDir()
	library, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer library.Close()
	ctx := context.Background()
	sha := strings.Repeat("b", 64)

	url := "https://example.test/gone"
	if _, err := library.CreateItem(ctx, store.ItemInput{ID: "gone", URL: &url, Title: "Gone", Kind: model.KindArticle}); err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if _, err := library.AddMedia(ctx, model.Media{
		ItemID: "gone", Kind: model.MediaImage, SHA256: sha,
		LocalPath: "bb/" + sha, R2Key: "media/bb/" + sha,
	}); err != nil {
		t.Fatalf("AddMedia: %v", err)
	}
	// The file on disk, and a control item deleted only just now.
	mediaDir := filepath.Join(dir, "media", "bb")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	path := filepath.Join(mediaDir, sha)
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := library.SoftDeleteItem(ctx, "gone"); err != nil {
		t.Fatalf("SoftDeleteItem: %v", err)
	}
	url2 := "https://example.test/fresh"
	if _, err := library.CreateItem(ctx, store.ItemInput{ID: "fresh", URL: &url2, Title: "Fresh", Kind: model.KindArticle}); err != nil {
		t.Fatalf("CreateItem fresh: %v", err)
	}
	if err := library.SoftDeleteItem(ctx, "fresh"); err != nil {
		t.Fatalf("SoftDeleteItem fresh: %v", err)
	}
	// Backdate the one under test through a second connection.
	raw, err := sql.Open("sqlite", "file:"+library.Path()+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("opening raw db: %v", err)
	}
	defer raw.Close()
	if _, err := raw.ExecContext(ctx,
		`UPDATE items SET deleted_at = ? WHERE id = 'gone'`,
		store.Stamp(time.Now().UTC().Add(-40*24*time.Hour))); err != nil {
		t.Fatalf("backdating: %v", err)
	}

	deleter := &fakeDeleter{}
	loop := &Loop{Store: library, DataDir: dir, Objects: deleter}
	deleted, err := loop.Pass(ctx)
	if err != nil {
		t.Fatalf("Pass: %v", err)
	}
	if deleted != 1 {
		t.Errorf("deleted = %d, want 1", deleted)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("local media file still exists after purge (err %v)", err)
	}
	if len(deleter.keys) != 1 || deleter.keys[0] != "media/bb/"+sha {
		t.Errorf("r2 keys deleted = %v, want [media/bb/%s]", deleter.keys, sha)
	}
	if _, err := library.GetItem(ctx, "fresh"); err != nil {
		t.Errorf("the fresh deleted item was purged: %v", err)
	}
}

func TestCleanupRetriesAFailedWorkerDelete(t *testing.T) {
	dir := t.TempDir()
	library, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer library.Close()
	ctx := context.Background()
	sha := strings.Repeat("c", 64)

	url := "https://example.test/retry"
	if _, err := library.CreateItem(ctx, store.ItemInput{ID: "retry", URL: &url, Title: "Retry", Kind: model.KindArticle}); err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if _, err := library.AddMedia(ctx, model.Media{
		ItemID: "retry", Kind: model.MediaImage, SHA256: sha,
		LocalPath: "dd/" + sha, R2Key: "media/dd/" + sha,
	}); err != nil {
		t.Fatalf("AddMedia: %v", err)
	}
	if err := library.SoftDeleteItem(ctx, "retry"); err != nil {
		t.Fatalf("SoftDeleteItem: %v", err)
	}
	raw, err := sql.Open("sqlite", "file:"+library.Path()+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("opening raw db: %v", err)
	}
	defer raw.Close()
	if _, err := raw.ExecContext(ctx,
		`UPDATE items SET deleted_at = ? WHERE id = 'retry'`,
		store.Stamp(time.Now().UTC().Add(-40*24*time.Hour))); err != nil {
		t.Fatalf("backdating: %v", err)
	}

	deleter := &fakeDeleter{fail: true}
	loop := &Loop{Store: library, DataDir: dir, Objects: deleter}
	if _, err := loop.Pass(ctx); err == nil {
		t.Fatal("Pass swallowed a failed Worker delete")
	}
	if _, keys, _ := library.PendingCleanup(ctx); len(keys) != 1 {
		t.Fatalf("pending r2 keys after failure = %v, want the one key retained", keys)
	}
	deleter.fail = false
	if _, err := loop.Pass(ctx); err != nil {
		t.Fatalf("retry Pass: %v", err)
	}
	if local, keys, _ := library.PendingCleanup(ctx); len(local) != 0 || len(keys) != 0 {
		t.Errorf("queue after retry = %v %v, want empty", local, keys)
	}
}
