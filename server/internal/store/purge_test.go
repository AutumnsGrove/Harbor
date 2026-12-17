package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

func TestBulkPurgeReportsOnlyOrphanedMedia(t *testing.T) {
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
	if first.Deleted != 1 || len(first.LocalPaths) != 0 || len(first.R2Keys) != 0 {
		t.Errorf("first purge = %+v, want 1 deleted and no orphaned media", first)
	}

	// The second purge orphans it.
	second, err := s.BulkPurge(ctx, []string{"p2"})
	if err != nil {
		t.Fatalf("BulkPurge p2: %v", err)
	}
	if len(second.LocalPaths) != 1 || second.LocalPaths[0] != "aa/"+sha {
		t.Errorf("local paths = %v, want [aa/%s]", second.LocalPaths, sha)
	}
	if len(second.R2Keys) != 1 || second.R2Keys[0] != "media/aa/"+sha {
		t.Errorf("r2 keys = %v, want [media/aa/%s]", second.R2Keys, sha)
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
