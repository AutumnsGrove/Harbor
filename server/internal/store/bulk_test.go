package store

import (
	"context"
	"errors"
	"fmt"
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
	// A ready row that was filed as a dead link gets the marker cleared, and
	// the bulk priority is the backlog's, not the interactive one.
	if _, err := s.db.Exec(`UPDATE items SET prompt_version = 'dead.v1', link_status = 'dead', priority = 0 WHERE id = 'bulk-r'`); err != nil {
		t.Fatalf("seeding dead marker: %v", err)
	}
	changed, err := s.BulkRefresh(ctx, []string{"bulk-r", "bulk-r"})
	if err != nil || changed != 1 {
		t.Fatalf("BulkRefresh = %d, %v, want 1", changed, err)
	}
	refreshed, err := s.GetItem(ctx, "bulk-r")
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if refreshed.Priority != -1 {
		t.Errorf("priority = %d, want -1", refreshed.Priority)
	}
	if refreshed.PromptVersion != "" || refreshed.LinkStatus != "ok" {
		t.Errorf("dead marker survived refresh: prompt_version=%q link_status=%q", refreshed.PromptVersion, refreshed.LinkStatus)
	}
	changed, err = s.BulkRefresh(ctx, []string{"bulk-r"})
	if err != nil || changed != 0 {
		t.Errorf("second BulkRefresh = %d, %v, want 0 (already queued)", changed, err)
	}
	ids := make([]string, MaxBulkRefresh+1)
	for i := range ids {
		ids[i] = fmt.Sprintf("x%d", i)
	}
	if _, err := s.BulkRefresh(ctx, ids); !errors.Is(err, ErrBatchTooLarge) {
		t.Errorf("oversized refresh = %v, want ErrBatchTooLarge", err)
	}
}

func TestBulkDeleteIgnoresDuplicateIDs(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	url := "https://example.test/dup"
	if _, err := s.CreateItem(ctx, ItemInput{ID: "dup", URL: &url, Title: "Dup"}); err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	changed, err := s.BulkDelete(ctx, []string{"dup", "dup"})
	if err != nil || changed != 1 {
		t.Fatalf("BulkDelete duplicates = %d, %v, want 1", changed, err)
	}
}
