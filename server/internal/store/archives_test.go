package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

func archiveTestItem(t *testing.T, s *Store, id, url string, priority int) model.Item {
	t.Helper()
	item, err := s.CreateItem(context.Background(), ItemInput{
		ID:       id,
		URL:      &url,
		Title:    id,
		Kind:     model.KindArticle,
		Priority: priority,
	})
	if err != nil {
		t.Fatalf("CreateItem(%s): %v", id, err)
	}
	return item
}

func TestWriteItemQueuesArchiveJobsByPriority(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	archiveTestItem(t, s, "new-save", "https://example.test/new", 0)
	archiveTestItem(t, s, "imported", "https://example.test/imported", -1)
	if _, err := s.CreateItem(ctx, ItemInput{ID: "note", Note: "no url", Kind: model.KindNote}); err != nil {
		t.Fatalf("CreateItem(note): %v", err)
	}

	newJob, err := s.ArchiveJobForItem(ctx, "new-save")
	if err != nil {
		t.Fatalf("new job: %v", err)
	}
	if newJob.State != model.ArchiveQueued || newJob.Scheduled || newJob.Attempts != 0 {
		t.Errorf("new save job = %+v, want queued/priority", newJob)
	}
	importedJob, err := s.ArchiveJobForItem(ctx, "imported")
	if err != nil {
		t.Fatalf("imported job: %v", err)
	}
	if !importedJob.Scheduled {
		t.Errorf("imported job = %+v, want scheduled backfill", importedJob)
	}
	if _, err := s.ArchiveJobForItem(ctx, "note"); !errors.Is(err, ErrNotFound) {
		t.Errorf("note job err = %v, want ErrNotFound (no URL to archive)", err)
	}
}

func TestMergeRequeuesADoneArchiveAsPriority(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	url := "https://example.test/re"
	item, err := s.CreateItem(ctx, ItemInput{ID: "re", URL: &url, Title: "Re", Kind: model.KindArticle})
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if _, err := s.ApplyArchiveResult(ctx, "re", ArchiveResult{
		HTMLKey: "archives/re/html", ScreenshotKey: "archives/re/screenshot", ContentHash: "h1",
		Attempts: 0, State: model.ArchiveDone, Now: time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("ApplyArchiveResult: %v", err)
	}
	if _, merged, err := s.MergeItem(ctx, ItemInput{ID: "ignored", URL: &url, Note: "again", Kind: model.KindArticle}); err != nil || !merged {
		t.Fatalf("MergeItem = merged %v, err %v", merged, err)
	}
	job, err := s.ArchiveJobForItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("job: %v", err)
	}
	if job.State != model.ArchiveQueued || job.Attempts != 0 || job.Scheduled || job.NextAttemptAt != nil {
		t.Errorf("job after merge = %+v, want a fresh priority queued job", job)
	}
}

func TestSeedArchiveBackfillOnlyQueuesLegacyURLLiveItems(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	archiveTestItem(t, s, "legacy-a", "https://example.test/a", 0)
	archiveTestItem(t, s, "legacy-b", "https://example.test/b", 0)
	archiveTestItem(t, s, "already", "https://example.test/already", 0)
	archiveTestItem(t, s, "gone", "https://example.test/gone", 0)
	if _, err := s.CreateItem(ctx, ItemInput{ID: "note", Note: "no url", Kind: model.KindNote}); err != nil {
		t.Fatalf("note: %v", err)
	}
	if _, err := s.ApplyArchiveResult(ctx, "already", ArchiveResult{
		HTMLKey: "archives/already/html", ContentHash: "h", State: model.ArchiveDone,
	}); err != nil {
		t.Fatalf("archive already: %v", err)
	}
	if err := s.SoftDeleteItem(ctx, "gone"); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	// Pretend these items predate the archive queue: no job rows yet.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM archive_jobs`); err != nil {
		t.Fatalf("delete jobs: %v", err)
	}

	n, err := s.SeedArchiveBackfill(ctx, 10)
	if err != nil {
		t.Fatalf("SeedArchiveBackfill: %v", err)
	}
	if n != 2 {
		t.Errorf("seeded = %d, want 2 (the two legacy URL items)", n)
	}
	for _, id := range []string{"legacy-a", "legacy-b"} {
		job, err := s.ArchiveJobForItem(ctx, id)
		if err != nil {
			t.Fatalf("job %s: %v", id, err)
		}
		if !job.Scheduled || job.State != model.ArchiveQueued {
			t.Errorf("seeded job %s = %+v, want queued scheduled", id, job)
		}
	}
	for _, id := range []string{"already", "gone", "note"} {
		if _, err := s.ArchiveJobForItem(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("job %s err = %v, want none", id, err)
		}
	}
}

func TestDueArchiveJobsOrdersPriorityFirstAndWaitsOutBackoff(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	archiveTestItem(t, s, "scheduled", "https://example.test/s", -1)
	archiveTestItem(t, s, "priority", "https://example.test/p", 0)
	archiveTestItem(t, s, "later", "https://example.test/later", 0)
	if _, err := s.db.ExecContext(ctx, `UPDATE archive_jobs SET next_attempt_at = ? WHERE item_id = 'later'`,
		Stamp(now.Add(time.Hour))); err != nil {
		t.Fatalf("backdate later: %v", err)
	}

	jobs, err := s.DueArchiveJobs(ctx, now, 10)
	if err != nil {
		t.Fatalf("DueArchiveJobs: %v", err)
	}
	if len(jobs) != 2 || jobs[0].ItemID != "priority" || jobs[1].ItemID != "scheduled" {
		t.Fatalf("due jobs = %+v, want priority then scheduled, no future retry", jobs)
	}
	if jobs[0].Scheduled || !jobs[1].Scheduled {
		t.Errorf("scheduled flags = %v/%v, want false/true", jobs[0].Scheduled, jobs[1].Scheduled)
	}
	jobs, err = s.DueArchiveJobs(ctx, now.Add(2*time.Hour), 10)
	if err != nil {
		t.Fatalf("DueArchiveJobs later: %v", err)
	}
	foundLater := false
	for _, j := range jobs {
		if j.ItemID == "later" {
			foundLater = true
		}
	}
	if !foundLater {
		t.Errorf("later job not due after its next_attempt_at: %+v", jobs)
	}
}

func TestNewHtmlOrScreenshotClearsCachedPDF(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	archiveTestItem(t, s, "a1", "https://example.test/a1", 0)
	t1 := time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC)
	if _, err := s.ApplyArchiveResult(ctx, "a1", ArchiveResult{
		HTMLKey: "archives/a1/html", ScreenshotKey: "archives/a1/screenshot",
		ContentHash: "hash-1", HTMLBytes: 100, ScreenshotBytes: 50, State: model.ArchiveDone, Now: t1,
	}); err != nil {
		t.Fatalf("initial archive: %v", err)
	}
	if _, err := s.ApplyArchiveResult(ctx, "a1", ArchiveResult{
		PDFKey: "archives/a1/pdf", PDFBytes: 300, Now: t1.Add(time.Minute),
	}); err != nil {
		t.Fatalf("pdf cache: %v", err)
	}
	if _, err := s.ApplyArchiveResult(ctx, "a1", ArchiveResult{
		PDFKey: "archives/a1/pdf", PDFBytes: 300, Now: t1.Add(2 * time.Minute),
	}); err != nil {
		t.Fatalf("pdf refresh: %v", err)
	}
	// A fresh screenshot (or HTML) for a new page invalidates the old PDF.
	after, err := s.ApplyArchiveResult(ctx, "a1", ArchiveResult{
		ScreenshotKey: "archives/a1/screenshot", ScreenshotBytes: 60,
		ContentHash: "hash-2", HTMLKey: "archives/a1/html", HTMLBytes: 100,
		Now: t1.Add(3 * time.Minute),
	})
	if err != nil {
		t.Fatalf("new cycle: %v", err)
	}
	if after.PDFKey != "" || after.PDFBytes != 0 {
		t.Errorf("new cycle kept stale PDF: %+v", after)
	}
	if after.Bytes != 160 {
		t.Errorf("bytes after clearing PDF = %d, want 160", after.Bytes)
	}
}

func TestBulkPurgeQueuesArchiveKeysForR2Deletion(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	archiveTestItem(t, s, "arch-purge", "https://example.test/arch-purge", 0)
	t1 := time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC)
	if _, err := s.ApplyArchiveResult(ctx, "arch-purge", ArchiveResult{
		HTMLKey: "archives/arch-purge/html", ScreenshotKey: "archives/arch-purge/screenshot",
		PDFKey: "archives/arch-purge/pdf", ContentHash: "h1",
		HTMLBytes: 10, ScreenshotBytes: 20, PDFBytes: 30, State: model.ArchiveDone, Now: t1,
	}); err != nil {
		t.Fatalf("ApplyArchiveResult: %v", err)
	}
	if _, err := s.BulkPurge(ctx, []string{"arch-purge"}); err != nil {
		t.Fatalf("BulkPurge: %v", err)
	}
	_, keys, err := s.PendingCleanup(ctx)
	if err != nil {
		t.Fatalf("PendingCleanup: %v", err)
	}
	want := map[string]bool{
		"archives/arch-purge/html": true, "archives/arch-purge/screenshot": true, "archives/arch-purge/pdf": true,
	}
	for _, key := range keys {
		delete(want, key)
	}
	if len(want) != 0 {
		t.Errorf("archive keys not queued for R2 cleanup: %v (queued %v)", want, keys)
	}
}

func TestApplyArchiveResultQueuesCleanupWhenTheItemIsGone(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	archiveTestItem(t, s, "gone", "https://example.test/gone", 0)
	if _, err := s.BulkPurge(ctx, []string{"gone"}); err != nil {
		t.Fatalf("BulkPurge: %v", err)
	}
	_, err := s.ApplyArchiveResult(ctx, "gone", ArchiveResult{
		HTMLKey: "archives/gone/html", ScreenshotKey: "archives/gone/screenshot",
		HTMLBytes: 10, ScreenshotBytes: 20, ContentHash: "h", State: model.ArchiveDone,
		Now: time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC),
	})
	if !errors.Is(err, ErrItemGone) {
		t.Fatalf("ApplyArchiveResult err = %v, want ErrItemGone", err)
	}
	_, keys, err := s.PendingCleanup(ctx)
	if err != nil {
		t.Fatalf("PendingCleanup: %v", err)
	}
	want := map[string]bool{"archives/gone/html": true, "archives/gone/screenshot": true}
	for _, key := range keys {
		delete(want, key)
	}
	if len(want) != 0 {
		t.Errorf("gone item's artifacts were not queued atomically: %v (queued %v)", want, keys)
	}
}

func TestBulkPurgeQueuesAPDFKeyEvenAfterTheCacheWasCleared(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	archiveTestItem(t, s, "p1", "https://example.test/p1", 0)
	t1 := time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC)
	if _, err := s.ApplyArchiveResult(ctx, "p1", ArchiveResult{
		HTMLKey: "archives/p1/html", ScreenshotKey: "archives/p1/screenshot",
		ContentHash: "hash-1", HTMLBytes: 10, ScreenshotBytes: 10, State: model.ArchiveDone, Now: t1,
	}); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if _, err := s.ApplyArchiveResult(ctx, "p1", ArchiveResult{PDFKey: "archives/p1/pdf", PDFBytes: 30, Now: t1}); err != nil {
		t.Fatalf("pdf: %v", err)
	}
	// A fresh page clears pdf_key; the R2 object is still real until purge.
	kept, err := s.ApplyArchiveResult(ctx, "p1", ArchiveResult{
		HTMLKey: "archives/p1/html", ScreenshotKey: "archives/p1/screenshot",
		ContentHash: "hash-2", HTMLBytes: 10, ScreenshotBytes: 10, Now: t1.Add(time.Minute),
	})
	if err != nil || kept.PDFKey != "" {
		t.Fatalf("cleared archive = %+v, err %v", kept, err)
	}
	if _, err := s.BulkPurge(ctx, []string{"p1"}); err != nil {
		t.Fatalf("BulkPurge: %v", err)
	}
	_, keys, err := s.PendingCleanup(ctx)
	if err != nil {
		t.Fatalf("PendingCleanup: %v", err)
	}
	want := map[string]bool{"archives/p1/html": true, "archives/p1/screenshot": true, "archives/p1/pdf": true}
	for _, key := range keys {
		delete(want, key)
	}
	if len(want) != 0 {
		t.Errorf("cleared PDF key not queued for purge: %v (queued %v)", want, keys)
	}
}

func TestApplyArchiveResultKeepsUnchangedRowAndPreservesKeys(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	archiveTestItem(t, s, "a1", "https://example.test/a1", 0)
	t1 := time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	t3 := t2.Add(time.Hour)

	first, err := s.ApplyArchiveResult(ctx, "a1", ArchiveResult{
		HTMLKey: "archives/a1/html", ScreenshotKey: "archives/a1/screenshot",
		ContentHash: "hash-1", HTMLBytes: 1000, ScreenshotBytes: 234, State: model.ArchiveDone, Now: t1,
	})
	if err != nil {
		t.Fatalf("first ApplyArchiveResult: %v", err)
	}
	if first.HTMLKey != "archives/a1/html" || first.ScreenshotKey != "archives/a1/screenshot" || first.ContentHash != "hash-1" || first.Bytes != 1234 {
		t.Errorf("stored archive = %+v", first)
	}
	if !first.UpdatedAt.Equal(t1) {
		t.Errorf("UpdatedAt = %v, want %v", first.UpdatedAt, t1)
	}

	// Same content hash/keys: no row rewrite, updated_at unchanged.
	same, err := s.ApplyArchiveResult(ctx, "a1", ArchiveResult{
		HTMLKey: "archives/a1/html", ScreenshotKey: "archives/a1/screenshot",
		ContentHash: "hash-1", HTMLBytes: 1000, ScreenshotBytes: 234, State: model.ArchiveDone, Now: t2,
	})
	if err != nil {
		t.Fatalf("same ApplyArchiveResult: %v", err)
	}
	if !same.UpdatedAt.Equal(t1) {
		t.Errorf("UpdatedAt after unchanged render = %v, want unchanged %v", same.UpdatedAt, t1)
	}

	// A partial retry with no keys preserves the stored ones but still advances
	// the job state.
	job, err := s.ApplyArchiveResult(ctx, "a1", ArchiveResult{
		Attempts: 2, State: model.ArchiveQueued, LastError: "screenshot: timed out", Now: t3,
	})
	if err != nil {
		t.Fatalf("partial ApplyArchiveResult: %v", err)
	}
	if job.HTMLKey != "archives/a1/html" || job.ScreenshotKey != "archives/a1/screenshot" || job.ContentHash != "hash-1" {
		t.Errorf("partial result wiped keys: %+v", job)
	}
	aj, err := s.ArchiveJobForItem(ctx, "a1")
	if err != nil {
		t.Fatalf("job: %v", err)
	}
	if aj.State != model.ArchiveQueued || aj.Attempts != 2 || aj.LastError != "screenshot: timed out" {
		t.Errorf("job = %+v", aj)
	}

	// A changed hash and a new HTML key update the row and updated_at.
	changed, err := s.ApplyArchiveResult(ctx, "a1", ArchiveResult{
		HTMLKey: "archives/a1/html", ContentHash: "hash-2", HTMLBytes: 2000, State: model.ArchiveDone, Now: t3,
	})
	if err != nil {
		t.Fatalf("changed ApplyArchiveResult: %v", err)
	}
	if changed.ContentHash != "hash-2" || !changed.UpdatedAt.Equal(t3) || changed.ScreenshotKey != "archives/a1/screenshot" {
		t.Errorf("changed archive = %+v", changed)
	}
	if changed.Bytes != 2234 {
		t.Errorf("total bytes = %d, want 2234 (2000 html + 234 kept screenshot)", changed.Bytes)
	}

	if _, err := s.ApplyArchiveResult(ctx, "a1", ArchiveResult{
		Attempts: 3, State: model.ArchiveParked, LastError: "parked", Now: t3,
	}); err != nil {
		t.Fatalf("park ApplyArchiveResult: %v", err)
	}
	aj, _ = s.ArchiveJobForItem(ctx, "a1")
	if aj.State != model.ArchiveParked || aj.Attempts != 3 {
		t.Errorf("parked job = %+v", aj)
	}
	kept, err := s.ArchiveForItem(ctx, "a1")
	if err != nil || kept.HTMLKey != "archives/a1/html" {
		t.Errorf("parked job lost archive: %+v, err %v", kept, err)
	}
}

func TestItemsWithArchiveScreenshot(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	archiveTestItem(t, s, "with-shot", "https://example.test/a", 0)
	archiveTestItem(t, s, "html-only", "https://example.test/b", 0)
	archiveTestItem(t, s, "no-archive", "https://example.test/c", 0)

	if _, err := s.ApplyArchiveResult(ctx, "with-shot", ArchiveResult{
		HTMLKey: "archives/with-shot/html", ScreenshotKey: "archives/with-shot/screenshot",
		ContentHash: "h1", State: model.ArchiveDone,
	}); err != nil {
		t.Fatalf("ApplyArchiveResult(with-shot): %v", err)
	}
	if _, err := s.ApplyArchiveResult(ctx, "html-only", ArchiveResult{
		HTMLKey: "archives/html-only/html", ContentHash: "h2", State: model.ArchiveDone,
	}); err != nil {
		t.Fatalf("ApplyArchiveResult(html-only): %v", err)
	}

	got, err := s.ItemsWithArchiveScreenshot(ctx, []string{"with-shot", "html-only", "no-archive", "missing"})
	if err != nil {
		t.Fatalf("ItemsWithArchiveScreenshot: %v", err)
	}
	if len(got) != 1 || !got["with-shot"] {
		t.Errorf("screenshots = %v, want only with-shot", got)
	}
	empty, err := s.ItemsWithArchiveScreenshot(ctx, nil)
	if err != nil || len(empty) != 0 {
		t.Errorf("empty lookup = %v, %v; want empty map, nil", empty, err)
	}
}

func TestBulkRefreshAlsoQueuesAPriorityArchive(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	archiveTestItem(t, s, "refresh-me", "https://example.test/r", 0)
	if err := s.MarkReady(ctx, "refresh-me"); err != nil {
		t.Fatalf("MarkReady: %v", err)
	}
	job, err := s.ArchiveJobForItem(ctx, "refresh-me")
	if err != nil {
		t.Fatalf("ArchiveJobForItem: %v", err)
	}
	if _, err := s.ApplyArchiveResult(ctx, "refresh-me", ArchiveResult{
		HTMLKey: "archives/refresh-me/html", ScreenshotKey: "archives/refresh-me/screenshot",
		ContentHash: "h1", HTMLBytes: 10, ScreenshotBytes: 5, State: model.ArchiveDone,
		Generation: job.Generation, Now: time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("ApplyArchiveResult: %v", err)
	}
	if _, err := s.CreateItem(ctx, ItemInput{ID: "note", Note: "no url", Kind: model.KindNote}); err != nil {
		t.Fatalf("CreateItem(note): %v", err)
	}
	if err := s.MarkReady(ctx, "note"); err != nil {
		t.Fatalf("MarkReady(note): %v", err)
	}

	changed, err := s.BulkRefresh(ctx, []string{"refresh-me", "note"})
	if err != nil || changed != 2 {
		t.Fatalf("BulkRefresh = %d, %v; want 2", changed, err)
	}
	requeued, err := s.ArchiveJobForItem(ctx, "refresh-me")
	if err != nil {
		t.Fatalf("ArchiveJobForItem after refresh: %v", err)
	}
	if requeued.State != model.ArchiveQueued || requeued.Scheduled || requeued.Generation <= job.Generation || requeued.Attempts != 0 {
		t.Errorf("archive job after refresh = %+v (was gen %d), want fresh priority queued", requeued, job.Generation)
	}
	if _, err := s.ArchiveJobForItem(ctx, "note"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a note got an archive job after refresh: %v", err)
	}
}

func TestUnchangedReRenderKeepsCachedPDFAndUpdatedAt(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	archiveTestItem(t, s, "a1", "https://example.test/a1", 0)
	t1 := time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	t3 := t2.Add(time.Hour)
	if _, err := s.ApplyArchiveResult(ctx, "a1", ArchiveResult{
		HTMLKey: "archives/a1/html", ScreenshotKey: "archives/a1/screenshot",
		ContentHash: "hash-1", HTMLBytes: 100, ScreenshotBytes: 50, State: model.ArchiveDone, Now: t1,
	}); err != nil {
		t.Fatalf("first archive: %v", err)
	}
	withPDF, err := s.ApplyArchiveResult(ctx, "a1", ArchiveResult{
		PDFKey: "archives/a1/pdf", PDFBytes: 300, Now: t2,
	})
	if err != nil {
		t.Fatalf("cache PDF: %v", err)
	}
	if withPDF.PDFKey != "archives/a1/pdf" || !withPDF.UpdatedAt.Equal(t2) {
		t.Fatalf("after PDF = %+v", withPDF)
	}

	// The archive loop re-renders an unchanged Refresh: both keys are reported
	// with the same bytes/hash, PDFKey is empty because no PDF was requested.
	// Nothing changed, so the cached PDF and archive row (updated_at) survive.
	same, err := s.ApplyArchiveResult(ctx, "a1", ArchiveResult{
		HTMLKey: "archives/a1/html", ScreenshotKey: "archives/a1/screenshot",
		ContentHash: "hash-1", HTMLBytes: 100, ScreenshotBytes: 50, State: model.ArchiveDone, Now: t3,
	})
	if err != nil {
		t.Fatalf("unchanged re-render: %v", err)
	}
	if same.PDFKey != "archives/a1/pdf" || same.PDFBytes != 300 {
		t.Errorf("unchanged re-render cleared the PDF: pdf_key=%q pdf_bytes=%d", same.PDFKey, same.PDFBytes)
	}
	if !same.UpdatedAt.Equal(t2) {
		t.Errorf("UpdatedAt after unchanged re-render = %v, want unchanged %v", same.UpdatedAt, t2)
	}
	if same.Bytes != 450 {
		t.Errorf("bytes after unchanged re-render = %d, want 450", same.Bytes)
	}
}
