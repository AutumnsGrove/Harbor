package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

func TestBulkPurgeQueuesOnlyOrphanedMedia(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	sha := strings.Repeat("a", 64)
	for _, id := range []string{"p1", "p2"} {
		url := "https://example.test/" + id
		if _, err := s.CreateItem(ctx, ItemInput{ID: id, URL: &url, Title: id, Kind: model.KindArticle}); err != nil {
			t.Fatalf("CreateItem %s: %v", id, err)
		}
		if _, err := s.AddMedia(ctx, model.Media{
			ItemID: id, Kind: model.MediaImage, SHA256: sha,
			LocalPath: "aa/" + sha, R2Key: "media/aa/" + sha, Bytes: 3,
		}); err != nil {
			t.Fatalf("AddMedia %s: %v", id, err)
		}
	}

	// The first purge leaves the shared file referenced by p2.
	first, err := s.BulkPurge(ctx, []string{"p1"})
	if err != nil {
		t.Fatalf("BulkPurge p1: %v", err)
	}
	if first.Deleted != 1 || first.Cleanup != 0 {
		t.Errorf("first purge = %+v, want 1 deleted and no cleanup queued", first)
	}

	// The second purge orphans it and queues both the file and the key.
	second, err := s.BulkPurge(ctx, []string{"p2"})
	if err != nil {
		t.Fatalf("BulkPurge p2: %v", err)
	}
	if second.Cleanup != 2 {
		t.Errorf("cleanup queued = %d, want 2", second.Cleanup)
	}
	local, keys, err := s.PendingCleanup(ctx)
	if err != nil {
		t.Fatalf("PendingCleanup: %v", err)
	}
	if len(local) != 1 || local[0] != "aa/"+sha {
		t.Errorf("local queue = %v, want [aa/%s]", local, sha)
	}
	if len(keys) != 1 || keys[0] != "media/aa/"+sha {
		t.Errorf("r2 queue = %v, want [media/aa/%s]", keys, sha)
	}
	if err := s.ClearCleanup(ctx, "r2", keys); err != nil {
		t.Fatalf("ClearCleanup: %v", err)
	}
	if local, keys, _ := s.PendingCleanup(ctx); len(local) != 1 || len(keys) != 0 {
		t.Errorf("after clearing r2: local %v keys %v", local, keys)
	}
}

// An unmirrored media row has r2_key = ” — that means "not mirrored yet", not
// a shared reference, so the local path must still be queued when the row goes.
func TestBulkPurgeQueuesUnmirroredLocalMedia(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for i, id := range []string{"u1", "u2"} {
		url := "https://example.test/" + id
		if _, err := s.CreateItem(ctx, ItemInput{ID: id, URL: &url, Title: id, Kind: model.KindArticle}); err != nil {
			t.Fatalf("CreateItem: %v", err)
		}
		sha := strings.Repeat(string(rune('a'+i)), 64)
		if _, err := s.AddMedia(ctx, model.Media{
			ItemID: id, Kind: model.MediaImage, SHA256: sha,
			LocalPath: "cc/" + sha, R2Key: "",
		}); err != nil {
			t.Fatalf("AddMedia: %v", err)
		}
	}
	if _, err := s.BulkPurge(ctx, []string{"u1"}); err != nil {
		t.Fatalf("BulkPurge: %v", err)
	}
	local, keys, err := s.PendingCleanup(ctx)
	if err != nil {
		t.Fatalf("PendingCleanup: %v", err)
	}
	if len(local) != 1 || local[0] != "cc/"+strings.Repeat("a", 64) {
		t.Errorf("local queue = %v, want the unmirrored file", local)
	}
	if len(keys) != 0 {
		t.Errorf("r2 queue = %v, want none for an unmirrored row", keys)
	}
}

func TestExpiredDeletedFindsOnlyOldSoftDeletes(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for _, id := range []string{"old", "fresh"} {
		url := "https://example.test/" + id
		if _, err := s.CreateItem(ctx, ItemInput{ID: id, URL: &url, Title: id, Kind: model.KindArticle}); err != nil {
			t.Fatalf("CreateItem: %v", err)
		}
		if err := s.SoftDeleteItem(ctx, id); err != nil {
			t.Fatalf("SoftDeleteItem: %v", err)
		}
	}
	old := Stamp(time.Now().UTC().Add(-40 * 24 * time.Hour))
	if _, err := s.db.Exec(`UPDATE items SET deleted_at = ? WHERE id = 'old'`, old); err != nil {
		t.Fatalf("backdating deleted_at: %v", err)
	}
	ids, err := s.ExpiredDeleted(ctx, time.Now().UTC().Add(-30*24*time.Hour))
	if err != nil {
		t.Fatalf("ExpiredDeleted: %v", err)
	}
	if len(ids) != 1 || ids[0] != "old" {
		t.Errorf("expired = %v, want [old]", ids)
	}
}
