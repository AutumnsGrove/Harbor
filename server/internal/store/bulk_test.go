package store

import (
	"context"
	"errors"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

func TestBulkTagIsAllOrNothing(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	url := "https://example.test/bulk-a"
	if _, err := s.CreateItem(ctx, ItemInput{ID: "bulk-a", URL: &url, Title: "A"}); err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if _, err := s.BulkTag(ctx, []string{"bulk-a", "missing"}, []string{"bulk-tag"}, model.TagSourceManual); !errors.Is(err, ErrNotFound) {
		t.Fatalf("BulkTag with a missing id = %v, want ErrNotFound", err)
	}
	tags, err := s.TagsForItem(ctx, "bulk-a")
	if err != nil {
		t.Fatalf("TagsForItem: %v", err)
	}
	if len(tags) != 0 {
		t.Errorf("tags after a failed batch = %v, want none", tags)
	}
}

func TestBulkRefreshCapsAndDedupes(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	url := "https://example.test/bulk-r"
	if _, err := s.CreateItem(ctx, ItemInput{ID: "bulk-r", URL: &url, Title: "R"}); err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if err := s.MarkReady(ctx, "bulk-r"); err != nil {
		t.Fatalf("MarkReady: %v", err)
	}
	changed, err := s.BulkRefresh(ctx, []string{"bulk-r"})
	if err != nil || changed != 1 {
		t.Fatalf("BulkRefresh = %d, %v, want 1", changed, err)
	}
	changed, err = s.BulkRefresh(ctx, []string{"bulk-r"})
	if err != nil || changed != 0 {
		t.Errorf("second BulkRefresh = %d, %v, want 0 (already queued)", changed, err)
	}
	ids := make([]string, MaxBulkRefresh+1)
	for i := range ids {
		ids[i] = "x"
	}
	if _, err := s.BulkRefresh(ctx, ids); !errors.Is(err, ErrBatchTooLarge) {
		t.Errorf("oversized refresh = %v, want ErrBatchTooLarge", err)
	}
}
