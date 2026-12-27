package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

func readyLinkItem(t *testing.T, s *Store, id, url string, savedAt time.Time, text string) model.Item {
	t.Helper()
	item, err := s.CreateItem(context.Background(), ItemInput{
		ID: id, URL: &url, Title: id, Kind: model.KindArticle, SavedAt: savedAt,
	})
	if err != nil {
		t.Fatalf("CreateItem(%s): %v", id, err)
	}
	if _, _, err := s.ApplyEnrichment(context.Background(), id, Enrichment{
		Kind: model.KindArticle, KindSource: model.KindSourceAI, Summary: "s",
		ContentText: text, PromptVersion: "test.v1", ExtractVersion: "extract.v1",
	}); err != nil {
		t.Fatalf("ApplyEnrichment(%s): %v", id, err)
	}
	item, err = s.GetItem(context.Background(), id)
	if err != nil {
		t.Fatalf("GetItem(%s): %v", id, err)
	}
	return item
}

func TestDueLinkChecksRespectsAgeRecheckAndOrder(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	old := now.Add(-31 * 24 * time.Hour)
	young := now.Add(-29 * 24 * time.Hour)

	readyLinkItem(t, s, "never", "https://example.test/never", old, "a")
	readyLinkItem(t, s, "checked-old", "https://example.test/old", old, "b")
	if err := s.ApplyLinkCheck(ctx, "checked-old", model.LinkOK, "", now.Add(-10*24*time.Hour)); err != nil {
		t.Fatalf("ApplyLinkCheck(checked-old): %v", err)
	}
	readyLinkItem(t, s, "checked-recent", "https://example.test/recent", old, "c")
	if err := s.ApplyLinkCheck(ctx, "checked-recent", model.LinkOK, "", now.Add(-6*24*time.Hour)); err != nil {
		t.Fatalf("ApplyLinkCheck(checked-recent): %v", err)
	}
	readyLinkItem(t, s, "young", "https://example.test/young", young, "d")
	readyLinkItem(t, s, "checked-today", "https://example.test/today", old, "e")
	if err := s.ApplyLinkCheck(ctx, "checked-today", model.LinkOK, "", now.Add(-time.Hour)); err != nil {
		t.Fatalf("ApplyLinkCheck(checked-today): %v", err)
	}
	// A queued (not ready) old row is not checked.
	if _, err := s.CreateItem(ctx, ItemInput{ID: "queued", URL: ptr("https://example.test/q"), Title: "q", Kind: model.KindArticle, SavedAt: old}); err != nil {
		t.Fatalf("CreateItem(queued): %v", err)
	}

	due, err := s.DueLinkChecks(ctx, now.Add(-30*24*time.Hour), now.Add(-7*24*time.Hour), 50)
	if err != nil {
		t.Fatalf("DueLinkChecks: %v", err)
	}
	if len(due) != 2 || due[0].ID != "never" || due[1].ID != "checked-old" {
		t.Fatalf("due = %v, want [never, checked-old]", idsOf(due))
	}
	limited, err := s.DueLinkChecks(ctx, now.Add(-30*24*time.Hour), now.Add(-7*24*time.Hour), 1)
	if err != nil {
		t.Fatalf("DueLinkChecks(limit 1): %v", err)
	}
	if len(limited) != 1 || limited[0].ID != "never" {
		t.Errorf("limited due = %v, want [never]", idsOf(limited))
	}
}

func idsOf(items []model.Item) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item.ID
	}
	return out
}

func TestApplyLinkCheckWritesVerdictAndCheckTimeOnly(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	saved := now.Add(-40 * 24 * time.Hour)
	item := readyLinkItem(t, s, "item-1", "https://example.test/a", saved, "text")
	job, err := s.ArchiveJobForItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("ArchiveJobForItem: %v", err)
	}
	if _, err := s.ApplyArchiveResult(ctx, item.ID, ArchiveResult{
		HTMLKey: "archives/item-1/html", ScreenshotKey: "archives/item-1/screenshot",
		ContentHash: "h1", State: model.ArchiveDone, Generation: job.Generation, Now: saved,
	}); err != nil {
		t.Fatalf("ApplyArchiveResult: %v", err)
	}
	before, _ := s.GetItem(ctx, item.ID)

	checkedAt := now.Add(-3 * time.Hour)
	if err := s.ApplyLinkCheck(ctx, item.ID, model.LinkDead, "hash-observed", checkedAt); err != nil {
		t.Fatalf("ApplyLinkCheck: %v", err)
	}
	after, _ := s.GetItem(ctx, item.ID)
	if after.LinkStatus != model.LinkDead {
		t.Errorf("link_status = %q, want dead", after.LinkStatus)
	}
	if after.LastCheckedAt == nil || !after.LastCheckedAt.Equal(checkedAt) {
		t.Errorf("last_checked_at = %v, want %v", after.LastCheckedAt, checkedAt)
	}
	if after.LastTextHash != "hash-observed" {
		t.Errorf("last_text_hash = %q, want hash-observed", after.LastTextHash)
	}
	// An empty observed hash (404/error) leaves the baseline alone.
	if err := s.ApplyLinkCheck(ctx, item.ID, model.LinkError, "", now); err != nil {
		t.Fatalf("ApplyLinkCheck(no hash): %v", err)
	}
	after, _ = s.GetItem(ctx, item.ID)
	if after.LastTextHash != "hash-observed" {
		t.Errorf("last_text_hash after error = %q, want hash-observed preserved", after.LastTextHash)
	}
	if err := s.ApplyLinkCheck(ctx, item.ID, model.LinkDead, "hash-observed", checkedAt); err != nil {
		t.Fatalf("ApplyLinkCheck(restore): %v", err)
	}
	if !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("updated_at moved from %v to %v; a check is not an edit", before.UpdatedAt, after.UpdatedAt)
	}
	archive, err := s.ArchiveForItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("ArchiveForItem: %v", err)
	}
	if archive.HTMLKey != "archives/item-1/html" || archive.ScreenshotKey != "archives/item-1/screenshot" {
		t.Errorf("archive changed after a dead verdict: %+v", archive)
	}

	if err := s.ApplyLinkCheck(ctx, item.ID, "nonsense", "", now); err == nil {
		t.Error("ApplyLinkCheck accepted a status outside ok|dead|error")
	}
	if err := s.ApplyLinkCheck(ctx, "missing", model.LinkOK, "", now); !errors.Is(err, ErrNotFound) {
		t.Errorf("ApplyLinkCheck(missing) = %v, want ErrNotFound", err)
	}
}

func TestCountLinkChecksBetween(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	dayStart := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	dayEnd := dayStart.AddDate(0, 0, 1)
	old := now.Add(-40 * 24 * time.Hour)
	for _, id := range []string{"yesterday", "today-a", "today-b"} {
		readyLinkItem(t, s, id, "https://example.test/"+id, old, "x")
	}
	_ = s.ApplyLinkCheck(ctx, "yesterday", model.LinkOK, "", dayStart.Add(-time.Minute))
	_ = s.ApplyLinkCheck(ctx, "today-a", model.LinkOK, "", dayStart)
	_ = s.ApplyLinkCheck(ctx, "today-b", model.LinkOK, "", dayEnd.Add(-time.Second))
	n, err := s.CountLinkChecksBetween(ctx, dayStart, dayEnd)
	if err != nil {
		t.Fatalf("CountLinkChecksBetween: %v", err)
	}
	if n != 2 {
		t.Errorf("count = %d, want 2", n)
	}
}

func TestTaskRunStatePersistsSuccessAndError(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if _, err := s.TaskRun(ctx, "link_check"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("TaskRun before any run = %v, want ErrNotFound", err)
	}
	t1 := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
	if err := s.RecordTaskRun(ctx, "link_check", t1, nil); err != nil {
		t.Fatalf("RecordTaskRun(success): %v", err)
	}
	run, err := s.TaskRun(ctx, "link_check")
	if err != nil {
		t.Fatalf("TaskRun: %v", err)
	}
	if run.LastRunAt == nil || !run.LastRunAt.Equal(t1) || run.LastOKAt == nil || !run.LastOKAt.Equal(t1) || run.LastError != "" {
		t.Errorf("run after success = %+v", run)
	}
	t2 := t1.Add(24 * time.Hour)
	if err := s.RecordTaskRun(ctx, "link_check", t2, errors.New("database is busy")); err != nil {
		t.Fatalf("RecordTaskRun(error): %v", err)
	}
	run, _ = s.TaskRun(ctx, "link_check")
	if run.LastRunAt == nil || !run.LastRunAt.Equal(t2) || run.LastOKAt == nil || !run.LastOKAt.Equal(t1) {
		t.Errorf("run after error = %+v, want last_run %v and last_ok kept at %v", run, t2, t1)
	}
	if run.LastError != "database is busy" {
		t.Errorf("last_error = %q", run.LastError)
	}
	t3 := t2.Add(24 * time.Hour)
	if err := s.RecordTaskRun(ctx, "link_check", t3, nil); err != nil {
		t.Fatalf("RecordTaskRun(second success): %v", err)
	}
	run, _ = s.TaskRun(ctx, "link_check")
	if run.LastOKAt == nil || !run.LastOKAt.Equal(t3) || run.LastError != "" {
		t.Errorf("run after recovery = %+v, want last_ok %v and empty error", run, t3)
	}
}
