package archive

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
	"github.com/AutumnsGrove/Harbor/server/internal/workerclient"
)

type fakeRenderer struct {
	calls   []workerclient.RenderRequest
	respond func(req workerclient.RenderRequest, n int) (workerclient.RenderResult, error)
}

func (f *fakeRenderer) Render(_ context.Context, req workerclient.RenderRequest) (workerclient.RenderResult, error) {
	f.calls = append(f.calls, req)
	return f.respond(req, len(f.calls))
}

func openArchiveStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func addItem(t *testing.T, s *store.Store, id, url string, priority int) {
	t.Helper()
	if _, err := s.CreateItem(context.Background(), store.ItemInput{
		ID: id, URL: &url, Title: id, Kind: model.KindArticle, Priority: priority,
	}); err != nil {
		t.Fatalf("CreateItem(%s): %v", id, err)
	}
}

func completeResult(req workerclient.RenderRequest) workerclient.RenderResult {
	return workerclient.RenderResult{
		ItemID:      req.ItemID,
		URL:         req.URL,
		ContentHash: "hash-" + req.ItemID,
		BrowserMS:   4000,
		Results: map[string]workerclient.RenderArtifact{
			"html":       {OK: true, Key: "archives/" + req.ItemID + "/html", Bytes: 1000, SHA256: strings.Repeat("a", 64), MS: 50},
			"screenshot": {OK: true, Key: "archives/" + req.ItemID + "/screenshot", Bytes: 500, SHA256: strings.Repeat("b", 64), MS: 50},
		},
	}
}

func newTestLoop(s *store.Store, r Renderer, now *time.Time) *Loop {
	return &Loop{
		Store:    s,
		Renderer: r,
		Log:      slog.New(slog.DiscardHandler),
		Now:      func() time.Time { return *now },
	}
}

func TestPassRendersANewSaveAndStoresTheArchive(t *testing.T) {
	s := openArchiveStore(t)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	addItem(t, s, "item-1", "https://example.test/a", 0)
	fake := &fakeRenderer{respond: func(req workerclient.RenderRequest, _ int) (workerclient.RenderResult, error) {
		return completeResult(req), nil
	}}
	loop := newTestLoop(s, fake, &now)

	processed, err := loop.Pass(context.Background())
	if err != nil {
		t.Fatalf("Pass: %v", err)
	}
	if processed != 1 {
		t.Errorf("processed = %d, want 1", processed)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(fake.calls))
	}
	call := fake.calls[0]
	if call.ItemID != "item-1" || call.URL != "https://example.test/a" || call.Scheduled {
		t.Errorf("render request = %+v", call)
	}
	if len(call.Kinds) != 2 || call.Kinds[0] != "html" || call.Kinds[1] != "screenshot" {
		t.Errorf("kinds = %v, want html + screenshot", call.Kinds)
	}

	archive, err := s.ArchiveForItem(context.Background(), "item-1")
	if err != nil {
		t.Fatalf("ArchiveForItem: %v", err)
	}
	if archive.HTMLKey != "archives/item-1/html" || archive.ScreenshotKey != "archives/item-1/screenshot" ||
		archive.ContentHash != "hash-item-1" || archive.Bytes != 1500 {
		t.Errorf("stored archive = %+v", archive)
	}
	job, err := s.ArchiveJobForItem(context.Background(), "item-1")
	if err != nil {
		t.Fatalf("ArchiveJobForItem: %v", err)
	}
	if job.State != model.ArchiveDone || job.Attempts != 0 {
		t.Errorf("job = %+v, want done", job)
	}
}

func TestPartialRenderRetriesThenParksAndKeepsWhatLanded(t *testing.T) {
	s := openArchiveStore(t)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	addItem(t, s, "item-1", "https://example.test/a", 0)
	fake := &fakeRenderer{respond: func(req workerclient.RenderRequest, _ int) (workerclient.RenderResult, error) {
		return workerclient.RenderResult{
			ItemID: req.ItemID, URL: req.URL, ContentHash: "hash-1", BrowserMS: 3000,
			Results: map[string]workerclient.RenderArtifact{
				"html":       {OK: true, Key: "archives/item-1/html", Bytes: 1000, SHA256: strings.Repeat("a", 64), MS: 40},
				"screenshot": {OK: false, Error: "screenshot timed out", MS: 5000},
			},
		}, nil
	}}
	loop := newTestLoop(s, fake, &now)
	ctx := context.Background()

	if n, err := loop.Pass(ctx); err != nil || n != 1 {
		t.Fatalf("first pass = %d, %v; want 1", n, err)
	}
	archive, err := s.ArchiveForItem(ctx, "item-1")
	if err != nil || archive.HTMLKey != "archives/item-1/html" || archive.ScreenshotKey != "" {
		t.Errorf("partial archive = %+v, err %v", archive, err)
	}
	job, _ := s.ArchiveJobForItem(ctx, "item-1")
	if job.State != model.ArchiveQueued || job.Attempts != 1 || !strings.Contains(job.LastError, "screenshot timed out") {
		t.Errorf("job after partial = %+v", job)
	}
	if job.NextAttemptAt == nil || !job.NextAttemptAt.Equal(now.Add(15*time.Minute)) {
		t.Errorf("next attempt = %v, want +15m", job.NextAttemptAt)
	}

	// Not due yet.
	if n, err := loop.Pass(ctx); err != nil || n != 0 {
		t.Fatalf("pass before retry = %d, %v; want 0", n, err)
	}
	if len(fake.calls) != 1 {
		t.Errorf("called before retry delay: %d calls", len(fake.calls))
	}

	now = now.Add(16 * time.Minute)
	if n, err := loop.Pass(ctx); err != nil || n != 1 {
		t.Fatalf("second pass = %d, %v; want 1", n, err)
	}
	job, _ = s.ArchiveJobForItem(ctx, "item-1")
	if job.Attempts != 2 || job.State != model.ArchiveQueued {
		t.Errorf("job after second = %+v", job)
	}
	now = now.Add(46 * time.Minute)
	if n, err := loop.Pass(ctx); err != nil || n != 1 {
		t.Fatalf("third pass = %d, %v; want 1", n, err)
	}
	job, _ = s.ArchiveJobForItem(ctx, "item-1")
	if job.State != model.ArchiveParked || job.Attempts != 3 || job.NextAttemptAt != nil {
		t.Errorf("job after third = %+v, want parked", job)
	}
	kept, err := s.ArchiveForItem(ctx, "item-1")
	if err != nil || kept.HTMLKey != "archives/item-1/html" {
		t.Errorf("parked retry lost the HTML that landed: %+v, err %v", kept, err)
	}
	if n, err := loop.Pass(ctx); err != nil || n != 0 {
		t.Errorf("parked job ran again: %d, %v", n, err)
	}
}

func TestRendererErrorCountsAnAttemptAndParks(t *testing.T) {
	s := openArchiveStore(t)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	addItem(t, s, "item-1", "https://example.test/a", 0)
	fake := &fakeRenderer{respond: func(workerclient.RenderRequest, int) (workerclient.RenderResult, error) {
		return workerclient.RenderResult{}, errors.New("browser launch failed")
	}}
	loop := newTestLoop(s, fake, &now)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, err := loop.Pass(ctx); err != nil {
			t.Fatalf("pass %d: %v", i, err)
		}
		now = now.Add(2 * time.Hour)
	}
	job, _ := s.ArchiveJobForItem(ctx, "item-1")
	if job.State != model.ArchiveParked || job.Attempts != 3 || !strings.Contains(job.LastError, "browser launch failed") {
		t.Errorf("job = %+v, want parked with the error", job)
	}
	if _, err := s.ArchiveForItem(ctx, "item-1"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("failed archive created a row: err %v", err)
	}
}

func TestScheduledWorkStopsAtTheBudgetLineAndNeverBlocksAPrioritySave(t *testing.T) {
	s := openArchiveStore(t)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	addItem(t, s, "back-fill", "https://example.test/old", -1)
	addItem(t, s, "back-fill-2", "https://example.test/old2", -1)
	blocked := true
	fake := &fakeRenderer{respond: func(req workerclient.RenderRequest, _ int) (workerclient.RenderResult, error) {
		if req.Scheduled && blocked {
			return workerclient.RenderResult{}, &workerclient.Error{Status: 429, Message: "daily scheduled browser budget spent", RetryAfter: time.Hour}
		}
		return completeResult(req), nil
	}}
	loop := newTestLoop(s, fake, &now)
	ctx := context.Background()

	if n, err := loop.Pass(ctx); err != nil || n != 1 {
		t.Fatalf("scheduled pass = %d, %v; want 1", n, err)
	}
	if len(fake.calls) != 1 || !fake.calls[0].Scheduled || fake.calls[0].ItemID != "back-fill" {
		t.Fatalf("calls = %+v, want one scheduled backfill", fake.calls)
	}
	job, _ := s.ArchiveJobForItem(ctx, "back-fill")
	if job.State != model.ArchiveQueued || job.Attempts != 0 || job.NextAttemptAt == nil || !job.NextAttemptAt.Equal(now.Add(time.Hour)) {
		t.Errorf("429 scheduled job = %+v, want queued at +1h without burning an attempt", job)
	}
	if !strings.Contains(job.LastError, "browser budget") {
		t.Errorf("last error = %q", job.LastError)
	}

	// A new save created while scheduled work is blocked still renders.
	addItem(t, s, "new-save", "https://example.test/new", 0)
	if n, err := loop.Pass(ctx); err != nil || n != 1 {
		t.Fatalf("priority pass = %d, %v; want 1", n, err)
	}
	if len(fake.calls) != 2 || fake.calls[1].Scheduled || fake.calls[1].ItemID != "new-save" {
		t.Fatalf("priority call = %+v", fake.calls)
	}
	if job, _ := s.ArchiveJobForItem(ctx, "new-save"); job.State != model.ArchiveDone {
		t.Errorf("new-save job = %+v, want done", job)
	}

	// Both the local block and the retry time have passed: scheduled resumes.
	blocked = false
	now = now.Add(2 * time.Hour)
	if n, err := loop.Pass(ctx); err != nil || n != 1 {
		t.Fatalf("resumed scheduled pass = %d, %v; want 1", n, err)
	}
	if len(fake.calls) != 3 || !fake.calls[2].Scheduled {
		t.Fatalf("calls after resume = %+v", fake.calls)
	}
}

func TestPriorityHardLimitWaitsWithoutBurningAnAttempt(t *testing.T) {
	s := openArchiveStore(t)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	addItem(t, s, "item-1", "https://example.test/a", 0)
	blocked := true
	fake := &fakeRenderer{respond: func(req workerclient.RenderRequest, _ int) (workerclient.RenderResult, error) {
		if blocked {
			return workerclient.RenderResult{}, &workerclient.Error{Status: 429, Message: "browser time limit exceeded for today", RetryAfter: 2 * time.Hour}
		}
		return completeResult(req), nil
	}}
	loop := newTestLoop(s, fake, &now)
	ctx := context.Background()

	if n, err := loop.Pass(ctx); err != nil || n != 1 {
		t.Fatalf("blocked pass = %d, %v; want 1", n, err)
	}
	job, _ := s.ArchiveJobForItem(ctx, "item-1")
	if job.State != model.ArchiveQueued || job.Attempts != 0 || job.NextAttemptAt == nil || !job.NextAttemptAt.Equal(now.Add(2*time.Hour)) {
		t.Errorf("job after hard-limit 429 = %+v", job)
	}
	if !strings.Contains(job.LastError, "browser time limit") {
		t.Errorf("last error = %q", job.LastError)
	}
	if n, err := loop.Pass(ctx); err != nil || n != 0 {
		t.Fatalf("waiting pass = %d, %v; want 0", n, err)
	}
	blocked = false
	now = now.Add(3 * time.Hour)
	if n, err := loop.Pass(ctx); err != nil || n != 1 {
		t.Fatalf("recovered pass = %d, %v; want 1", n, err)
	}
	job, _ = s.ArchiveJobForItem(ctx, "item-1")
	if job.State != model.ArchiveDone || job.Attempts != 0 {
		t.Errorf("job after recovery = %+v, want done", job)
	}
}

func TestRequeuedArchiveDoesNotCompleteFromTheOldRow(t *testing.T) {
	s := openArchiveStore(t)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	addItem(t, s, "item-1", "https://example.test/a", 0)
	failNew := false
	fake := &fakeRenderer{respond: func(req workerclient.RenderRequest, _ int) (workerclient.RenderResult, error) {
		if !failNew {
			return completeResult(req), nil
		}
		return workerclient.RenderResult{
			ItemID: req.ItemID, URL: req.URL, BrowserMS: 1000,
			Results: map[string]workerclient.RenderArtifact{
				"html":       {OK: false, Error: "html failed", MS: 10},
				"screenshot": {OK: false, Error: "shot failed", MS: 10},
			},
		}, nil
	}}
	loop := newTestLoop(s, fake, &now)
	ctx := context.Background()
	if _, err := loop.Pass(ctx); err != nil {
		t.Fatalf("first save pass: %v", err)
	}
	if job, _ := s.ArchiveJobForItem(ctx, "item-1"); job.State != model.ArchiveDone {
		t.Fatalf("initial job = %+v, want done", job)
	}

	// Re-save/URL edit requeues the job and resets this cycle's flags.
	newURL := "https://example.test/b"
	if _, err := s.UpdateItem(ctx, "item-1", store.ItemPatch{URL: &newURL, URLOriginal: newURL}); err != nil {
		t.Fatalf("UpdateItem: %v", err)
	}
	job, _ := s.ArchiveJobForItem(ctx, "item-1")
	if job.State != model.ArchiveQueued || job.HTMLRendered || job.ScreenshotRendered {
		t.Fatalf("requeued job = %+v, want fresh cycle", job)
	}

	failNew = true
	if _, err := loop.Pass(ctx); err != nil {
		t.Fatalf("failed new render pass: %v", err)
	}
	job, _ = s.ArchiveJobForItem(ctx, "item-1")
	if job.State == model.ArchiveDone || job.Attempts != 1 {
		t.Errorf("job after failed re-render = %+v, want queued with 1 attempt, not done from old keys", job)
	}
}

func TestPurgeWhileRenderInFlightQueuesItsArtifacts(t *testing.T) {
	s := openArchiveStore(t)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	addItem(t, s, "item-1", "https://example.test/a", 0)
	ctx := context.Background()
	fake := &fakeRenderer{respond: func(req workerclient.RenderRequest, _ int) (workerclient.RenderResult, error) {
		// The item is hard-deleted while /render is in flight.
		if _, err := s.BulkPurge(ctx, []string{"item-1"}); err != nil {
			t.Errorf("BulkPurge inside render: %v", err)
		}
		return completeResult(req), nil
	}}
	loop := newTestLoop(s, fake, &now)
	processed, err := loop.Pass(ctx)
	if err != nil {
		t.Fatalf("Pass with purge in flight: %v", err)
	}
	if processed != 1 {
		t.Errorf("processed = %d, want 1", processed)
	}
	if _, err := s.ArchiveJobForItem(ctx, "item-1"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("job still exists after purge: err %v", err)
	}
	_, keys, err := s.PendingCleanup(ctx)
	if err != nil {
		t.Fatalf("PendingCleanup: %v", err)
	}
	want := map[string]bool{"archives/item-1/html": true, "archives/item-1/screenshot": true}
	for _, key := range keys {
		delete(want, key)
	}
	if len(want) != 0 {
		t.Errorf("in-flight artifacts not queued for cleanup: %v (queued %v)", want, keys)
	}
}

func TestRequeueDuringRenderIgnoresTheStaleResult(t *testing.T) {
	s := openArchiveStore(t)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	addItem(t, s, "item-1", "https://example.test/a", 0)
	ctx := context.Background()
	call := 0
	fake := &fakeRenderer{respond: func(req workerclient.RenderRequest, _ int) (workerclient.RenderResult, error) {
		call++
		if call == 1 {
			// The user edits the URL while /render for the old URL is in flight.
			newURL := "https://example.test/b"
			if _, err := s.UpdateItem(ctx, "item-1", store.ItemPatch{URL: &newURL, URLOriginal: newURL}); err != nil {
				t.Errorf("UpdateItem inside render: %v", err)
			}
		}
		return completeResult(req), nil
	}}
	loop := newTestLoop(s, fake, &now)
	if _, err := loop.Pass(ctx); err != nil {
		t.Fatalf("first pass: %v", err)
	}
	job, err := s.ArchiveJobForItem(ctx, "item-1")
	if err != nil {
		t.Fatalf("job: %v", err)
	}
	if job.State != model.ArchiveQueued || job.Generation != 1 || job.URL != "https://example.test/b" {
		t.Errorf("job after stale result = %+v, want the fresh queued generation", job)
	}
	if _, err := s.ArchiveForItem(ctx, "item-1"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("stale render wrote an archive row: %v", err)
	}
	// The next pass renders the new URL and only that result completes the job.
	if _, err := loop.Pass(ctx); err != nil {
		t.Fatalf("second pass: %v", err)
	}
	job, _ = s.ArchiveJobForItem(ctx, "item-1")
	if job.State != model.ArchiveDone {
		t.Errorf("job after fresh render = %+v, want done", job)
	}
	if len(fake.calls) != 2 || fake.calls[1].URL != "https://example.test/b" {
		t.Errorf("calls = %+v, want the new URL on the second render", fake.calls)
	}
}

func TestAlternatingPartialRetriesCompleteFromTheMergedArchive(t *testing.T) {
	s := openArchiveStore(t)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	addItem(t, s, "item-1", "https://example.test/a", 0)
	attempt := 0
	fake := &fakeRenderer{respond: func(req workerclient.RenderRequest, _ int) (workerclient.RenderResult, error) {
		attempt++
		res := workerclient.RenderResult{ItemID: req.ItemID, URL: req.URL, ContentHash: "hash-1", BrowserMS: 1000, Results: map[string]workerclient.RenderArtifact{}}
		if attempt == 1 {
			res.Results["html"] = workerclient.RenderArtifact{OK: true, Key: "archives/item-1/html", Bytes: 1000, MS: 10}
			res.Results["screenshot"] = workerclient.RenderArtifact{OK: false, Error: "screenshot failed", MS: 10}
		} else {
			res.Results["html"] = workerclient.RenderArtifact{OK: false, Error: "html failed", MS: 10}
			res.Results["screenshot"] = workerclient.RenderArtifact{OK: true, Key: "archives/item-1/screenshot", Bytes: 500, MS: 10}
		}
		return res, nil
	}}
	loop := newTestLoop(s, fake, &now)
	ctx := context.Background()
	if _, err := loop.Pass(ctx); err != nil {
		t.Fatalf("pass 1: %v", err)
	}
	now = now.Add(16 * time.Minute)
	if _, err := loop.Pass(ctx); err != nil {
		t.Fatalf("pass 2: %v", err)
	}
	job, _ := s.ArchiveJobForItem(ctx, "item-1")
	if job.State != model.ArchiveDone {
		t.Errorf("job = %+v, want done once both keys are present", job)
	}
	archive, err := s.ArchiveForItem(ctx, "item-1")
	if err != nil {
		t.Fatalf("ArchiveForItem: %v", err)
	}
	if archive.HTMLKey != "archives/item-1/html" || archive.ScreenshotKey != "archives/item-1/screenshot" || archive.Bytes != 1500 {
		t.Errorf("merged archive = %+v, want both keys and 1500 bytes", archive)
	}
}

func TestLocalScheduledBudgetStopsBackfillAt450s(t *testing.T) {
	s := openArchiveStore(t)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	addItem(t, s, "old-1", "https://example.test/1", -1)
	addItem(t, s, "old-2", "https://example.test/2", -1)
	addItem(t, s, "old-3", "https://example.test/3", -1)
	fake := &fakeRenderer{respond: func(req workerclient.RenderRequest, _ int) (workerclient.RenderResult, error) {
		res := completeResult(req)
		res.BrowserMS = 300_000
		return res, nil
	}}
	loop := newTestLoop(s, fake, &now)
	ctx := context.Background()
	if _, err := loop.Pass(ctx); err != nil {
		t.Fatalf("pass 1: %v", err)
	}
	if _, err := loop.Pass(ctx); err != nil {
		t.Fatalf("pass 2: %v", err)
	}
	if len(fake.calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(fake.calls))
	}
	// 600 s of scheduled browser time is over the 450 s line: the third waits.
	if n, err := loop.Pass(ctx); err != nil || n != 0 {
		t.Fatalf("pass 3 = %d, %v; want 0 once the budget is spent", n, err)
	}
	if len(fake.calls) != 2 {
		t.Errorf("called after local budget spent: %d calls", len(fake.calls))
	}
	// A priority save still goes through.
	addItem(t, s, "fresh", "https://example.test/fresh", 0)
	if n, err := loop.Pass(ctx); err != nil || n != 1 {
		t.Fatalf("priority pass = %d, %v; want 1", n, err)
	}
	if fake.calls[len(fake.calls)-1].ItemID != "fresh" || fake.calls[len(fake.calls)-1].Scheduled {
		t.Errorf("last call = %+v, want the priority save", fake.calls[len(fake.calls)-1])
	}
	// The next UTC day resets the scheduled budget.
	now = now.Add(24 * time.Hour)
	if n, err := loop.Pass(ctx); err != nil || n != 1 {
		t.Fatalf("next-day pass = %d, %v; want 1", n, err)
	}
	if !fake.calls[len(fake.calls)-1].Scheduled {
		t.Errorf("next-day call = %+v, want scheduled", fake.calls[len(fake.calls)-1])
	}
}
