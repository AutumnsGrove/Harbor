package linkcheck_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/archive"
	"github.com/AutumnsGrove/Harbor/server/internal/extract"
	"github.com/AutumnsGrove/Harbor/server/internal/fetch"
	"github.com/AutumnsGrove/Harbor/server/internal/linkcheck"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
	"github.com/AutumnsGrove/Harbor/server/internal/workerclient"
)

type fakeFetcher struct {
	mu   sync.Mutex
	resp func(ctx context.Context, url string) (*linkcheck.Page, error)
	URLs []string
}

func (f *fakeFetcher) Fetch(ctx context.Context, rawURL string) (*linkcheck.Page, error) {
	f.mu.Lock()
	f.URLs = append(f.URLs, rawURL)
	f.mu.Unlock()
	return f.resp(ctx, rawURL)
}

func htmlPage(t *testing.T, pageURL, html string) *linkcheck.Page {
	t.Helper()
	u, err := parseURL(pageURL)
	if err != nil {
		t.Fatalf("parse %s: %v", pageURL, err)
	}
	return &linkcheck.Page{
		Body: strings.NewReader(html), URL: u, ContentType: "text/html; charset=utf-8", Size: int64(len(html)),
	}
}

func parseURL(raw string) (*url.URL, error) {
	return url.Parse(raw)
}

func extractText(t *testing.T, pageURL, html string) string {
	t.Helper()
	u, err := parseURL(pageURL)
	if err != nil {
		t.Fatal(err)
	}
	result, err := extract.HTML(strings.NewReader(html), u)
	if err != nil {
		t.Fatalf("extract.HTML: %v", err)
	}
	return result.Text
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// seedLinkItem makes a ready item with an old save date, stored extracted text
// and a finished archive so the test can see the archive is kept.
func seedLinkItem(t *testing.T, s *store.Store, id, pageURL string, savedAt time.Time, content string) {
	t.Helper()
	ctx := context.Background()
	if _, err := s.CreateItem(ctx, store.ItemInput{
		ID: id, URL: &pageURL, Title: id, Kind: model.KindArticle, SavedAt: savedAt,
	}); err != nil {
		t.Fatalf("CreateItem(%s): %v", id, err)
	}
	if _, _, err := s.ApplyEnrichment(ctx, id, store.Enrichment{
		Kind: model.KindArticle, KindSource: model.KindSourceAI, Summary: "s",
		PromptVersion: "test.v1", ExtractVersion: "extract.v1", ContentText: content,
	}); err != nil {
		t.Fatalf("ApplyEnrichment(%s): %v", id, err)
	}
	job, err := s.ArchiveJobForItem(ctx, id)
	if err != nil {
		t.Fatalf("ArchiveJobForItem(%s): %v", id, err)
	}
	if _, err := s.ApplyArchiveResult(ctx, id, store.ArchiveResult{
		HTMLKey: "archives/" + id + "/html", ScreenshotKey: "archives/" + id + "/screenshot",
		ContentHash: "hash-" + id, HTMLBytes: 100, ScreenshotBytes: 50,
		State: model.ArchiveDone, Generation: job.Generation, Now: savedAt.Add(time.Hour),
	}); err != nil {
		t.Fatalf("ApplyArchiveResult(%s): %v", id, err)
	}
}

func dueArchiveJobs(t *testing.T, s *store.Store, now time.Time) []model.ArchiveJob {
	t.Helper()
	jobs, err := s.DueArchiveJobs(context.Background(), now, 100)
	if err != nil {
		t.Fatalf("DueArchiveJobs: %v", err)
	}
	return jobs
}

const fixedHTML = `<html><head><title>Keeper</title></head><body><p>At dawn the keeper walks the pier.</p></body></html>`

func TestTransitionsAndArchiveRetention(t *testing.T) {
	s := openStore(t)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	pageURL := "https://example.test/pier"
	text := extractText(t, pageURL, fixedHTML)
	saved := now.Add(-60 * 24 * time.Hour)
	seedLinkItem(t, s, "item-1", pageURL, saved, text)

	status := 0
	fetcher := &fakeFetcher{resp: func(_ context.Context, u string) (*linkcheck.Page, error) {
		switch status {
		case 404:
			return nil, &fetch.HTTPError{URL: u, Status: 404}
		case 403:
			return nil, &fetch.HTTPError{URL: u, Status: 403}
		default:
			return htmlPage(t, u, fixedHTML), nil
		}
	}}
	checker := &linkcheck.Checker{Store: s, Fetcher: fetcher, Now: func() time.Time { return now }}

	// 200 → ok, unchanged text leaves the archive alone.
	n, err := checker.Pass(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("Pass day1 = %d, %v; want 1", n, err)
	}
	item, _ := s.GetItem(context.Background(), "item-1")
	if item.LinkStatus != model.LinkOK || item.LastCheckedAt == nil || !item.LastCheckedAt.Equal(now) {
		t.Errorf("after 200: status=%q checked=%v", item.LinkStatus, item.LastCheckedAt)
	}
	if jobs := dueArchiveJobs(t, s, now); len(jobs) != 0 {
		t.Errorf("unchanged page queued archive jobs: %+v", jobs)
	}

	// 404 → dead, archive kept, no re-render.
	now = now.Add(8 * 24 * time.Hour)
	status = 404
	if n, err := checker.Pass(context.Background()); err != nil || n != 1 {
		t.Fatalf("Pass day9 = %d, %v; want 1", n, err)
	}
	item, _ = s.GetItem(context.Background(), "item-1")
	if item.LinkStatus != model.LinkDead {
		t.Errorf("after 404: status=%q, want dead", item.LinkStatus)
	}
	if arch, err := s.ArchiveForItem(context.Background(), "item-1"); err != nil || arch.HTMLKey != "archives/item-1/html" || arch.ScreenshotKey != "archives/item-1/screenshot" {
		t.Errorf("archive after dead = %+v, %v; want retained", arch, err)
	}
	if jobs := dueArchiveJobs(t, s, now); len(jobs) != 0 {
		t.Errorf("404 queued an archive job: %+v", jobs)
	}

	// A transient failure confirms dead; it never resets it to error.
	now = now.Add(8 * 24 * time.Hour)
	status = 403
	if n, err := checker.Pass(context.Background()); err != nil || n != 1 {
		t.Fatalf("Pass day17 = %d, %v; want 1", n, err)
	}
	item, _ = s.GetItem(context.Background(), "item-1")
	if item.LinkStatus != model.LinkDead {
		t.Errorf("after 403 on a dead link: status=%q, want dead (not error)", item.LinkStatus)
	}

	// The page comes back → ok again.
	now = now.Add(8 * 24 * time.Hour)
	status = 200
	if n, err := checker.Pass(context.Background()); err != nil || n != 1 {
		t.Fatalf("Pass day25 = %d, %v; want 1", n, err)
	}
	item, _ = s.GetItem(context.Background(), "item-1")
	if item.LinkStatus != model.LinkOK {
		t.Errorf("after recovery: status=%q, want ok", item.LinkStatus)
	}
}

func TestTransientErrorsSetErrorAndRecover(t *testing.T) {
	s := openStore(t)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	pageURL := "https://example.test/news"
	text := extractText(t, pageURL, fixedHTML)
	seedLinkItem(t, s, "item-1", pageURL, now.Add(-45*24*time.Hour), text)

	fail := func(err error) func(context.Context, string) (*linkcheck.Page, error) {
		return func(_ context.Context, _ string) (*linkcheck.Page, error) { return nil, err }
	}
	cases := []struct {
		name string
		resp func(context.Context, string) (*linkcheck.Page, error)
	}{
		{"500", fail(&fetch.HTTPError{URL: pageURL, Status: 500})},
		{"429", fail(&fetch.HTTPError{URL: pageURL, Status: 429})},
		{"403 wall", fail(&fetch.HTTPError{URL: pageURL, Status: 403})},
		{"timeout", fail(errors.New("context deadline exceeded"))},
		{"nxdomain", fail(fetch.ErrDeadLink)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fetcher := &fakeFetcher{resp: tc.resp}
			checker := &linkcheck.Checker{Store: s, Fetcher: fetcher, Now: func() time.Time { return now }}
			if _, err := checker.Pass(context.Background()); err != nil {
				t.Fatalf("Pass: %v", err)
			}
			item, _ := s.GetItem(context.Background(), "item-1")
			want := model.LinkError
			if tc.name == "nxdomain" {
				want = model.LinkDead
			}
			if item.LinkStatus != want {
				t.Errorf("status = %q, want %q", item.LinkStatus, want)
			}
			// Put it back to ok and make it due again for the next case.
			if err := s.ApplyLinkCheck(context.Background(), "item-1", model.LinkOK, "", now.Add(-8*24*time.Hour)); err != nil {
				t.Fatal(err)
			}
			now = now.Add(24 * time.Hour)
		})
	}
}

func TestSchedulerAgeRecheckCapAndResume(t *testing.T) {
	s := openStore(t)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	old := now.Add(-40 * 24 * time.Hour)
	text := extractText(t, "https://example.test/x", fixedHTML)

	// 60 due items: old enough, not checked in the last 7 days.
	for i := 0; i < 60; i++ {
		id := "item-" + twoDigit(i)
		seedLinkItem(t, s, id, "https://example.test/x?i="+twoDigit(i), old.Add(time.Duration(i)*time.Minute), text)
	}
	// A too-young item and a recently checked one are not fetched.
	seedLinkItem(t, s, "young", "https://example.test/young", now.Add(-10*24*time.Hour), text)
	seedLinkItem(t, s, "recent", "https://example.test/recent", old, text)
	if err := s.ApplyLinkCheck(context.Background(), "recent", model.LinkOK, "", now.Add(-5*24*time.Hour)); err != nil {
		t.Fatal(err)
	}

	fetcher := &fakeFetcher{resp: func(_ context.Context, u string) (*linkcheck.Page, error) {
		return htmlPage(t, u, fixedHTML), nil
	}}
	checker := &linkcheck.Checker{Store: s, Fetcher: fetcher, Now: func() time.Time { return now }}

	n, err := checker.Pass(context.Background())
	if err != nil || n != 50 {
		t.Fatalf("day1 Pass = %d, %v; want 50", n, err)
	}
	if len(fetcher.URLs) != 50 {
		t.Fatalf("day1 fetches = %d, want 50", len(fetcher.URLs))
	}
	for _, u := range fetcher.URLs {
		if strings.Contains(u, "/young") || strings.Contains(u, "/recent") {
			t.Fatalf("checked an item that was not due: %s", u)
		}
	}
	// Same day again does nothing.
	if n, err := checker.Pass(context.Background()); err != nil || n != 0 {
		t.Fatalf("day1 second Pass = %d, %v; want 0", n, err)
	}
	// Next day picks up the remaining 10 without re-checking the first 50.
	now = now.Add(24 * time.Hour)
	if n, err := checker.Pass(context.Background()); err != nil || n != 10 {
		t.Fatalf("day2 Pass = %d, %v; want 10", n, err)
	}
	if len(fetcher.URLs) != 60 {
		t.Errorf("total fetches = %d, want 60", len(fetcher.URLs))
	}
	seen := map[string]bool{}
	for _, u := range fetcher.URLs {
		if seen[u] {
			t.Errorf("fetched %s twice", u)
		}
		seen[u] = true
	}
}

func TestSchedulerResumesAfterCrashWithoutRechecking(t *testing.T) {
	s := openStore(t)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	old := now.Add(-40 * 24 * time.Hour)
	text := extractText(t, "https://example.test/x", fixedHTML)
	for i := 0; i < 60; i++ {
		id := "item-" + twoDigit(i)
		seedLinkItem(t, s, id, "https://example.test/x?i="+twoDigit(i), old.Add(time.Duration(i)*time.Minute), text)
	}

	ctx, cancel := context.WithCancel(context.Background())
	called := 0
	first := &fakeFetcher{}
	first.resp = func(c context.Context, u string) (*linkcheck.Page, error) {
		called++
		if called == 10 {
			cancel()
			return nil, c.Err()
		}
		return htmlPage(t, u, fixedHTML), nil
	}
	checker := &linkcheck.Checker{Store: s, Fetcher: first, Now: func() time.Time { return now }}
	checked, err := checker.Pass(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("crashed Pass err = %v, want context.Canceled", err)
	}
	if checked == 0 || checked >= 50 {
		t.Errorf("crashed Pass checked = %d, want a partial slice", checked)
	}
	if _, err := s.TaskRun(context.Background(), linkcheck.TaskName); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("TaskRun after a crash = %v, want ErrNotFound (an interruption is not a run)", err)
	}
	stampedFirst := map[string]bool{}
	for _, u := range first.URLs[:checked] {
		stampedFirst[u] = true
	}

	second := &fakeFetcher{resp: func(_ context.Context, u string) (*linkcheck.Page, error) {
		return htmlPage(t, u, fixedHTML), nil
	}}
	checker2 := &linkcheck.Checker{Store: s, Fetcher: second, Now: func() time.Time { return now }}
	checked2, err := checker2.Pass(context.Background())
	if err != nil {
		t.Fatalf("resume Pass: %v", err)
	}
	if checked+checked2 != 50 {
		t.Errorf("total checked today = %d + %d, want 50", checked, checked2)
	}
	for _, u := range second.URLs {
		if stampedFirst[u] {
			t.Errorf("resume re-checked %s", u)
		}
	}
	// The day's cap is now spent even though 10 old items remain due.
	if n, err := checker2.Pass(context.Background()); err != nil || n != 0 {
		t.Errorf("spent-day Pass = %d, %v; want 0", n, err)
	}
	now = now.Add(24 * time.Hour)
	if n, err := checker2.Pass(context.Background()); err != nil || n != 10 {
		t.Errorf("next-day Pass = %d, %v; want 10", n, err)
	}
}

func TestUnchangedZeroRendersChangedOneRenderAndDeadNone(t *testing.T) {
	s := openStore(t)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	old := now.Add(-40 * 24 * time.Hour)
	pageURL := "https://example.test/article"
	text := extractText(t, pageURL, fixedHTML)
	seedLinkItem(t, s, "same", pageURL, old, text)
	changedURL := "https://example.test/changed"
	seedLinkItem(t, s, "changed", changedURL, old, extractText(t, changedURL, fixedHTML))
	deadURL := "https://example.test/dead"
	seedLinkItem(t, s, "dead", deadURL, old, extractText(t, deadURL, fixedHTML))

	newHTML := `<html><body><p>The page was rewritten with new words.</p></body></html>`
	fetcher := &fakeFetcher{resp: func(_ context.Context, u string) (*linkcheck.Page, error) {
		switch u {
		case deadURL:
			return nil, &fetch.HTTPError{URL: u, Status: 404}
		case changedURL:
			return htmlPage(t, u, newHTML), nil
		default:
			return htmlPage(t, u, fixedHTML), nil
		}
	}}
	checker := &linkcheck.Checker{Store: s, Fetcher: fetcher, Now: func() time.Time { return now }}
	n, err := checker.Pass(context.Background())
	if err != nil || n != 3 {
		t.Fatalf("Pass = %d, %v; want 3", n, err)
	}
	if len(fetcher.URLs) != 3 {
		t.Fatalf("fetches = %d, want 3", len(fetcher.URLs))
	}

	jobs := dueArchiveJobs(t, s, now)
	if len(jobs) != 1 || jobs[0].ItemID != "changed" || !jobs[0].Scheduled {
		t.Fatalf("due archive jobs = %+v, want exactly the changed item (scheduled)", jobs)
	}

	// The archive loop turns that one queued job into exactly one render ask.
	renderer := &fakeRenderer{}
	loop := &archive.Loop{Store: s, Renderer: renderer, Now: func() time.Time { return now }}
	if _, err := loop.Pass(context.Background()); err != nil {
		t.Fatalf("archive Pass: %v", err)
	}
	if len(renderer.calls) != 1 || renderer.calls[0].ItemID != "changed" || !renderer.calls[0].Scheduled {
		t.Errorf("render calls = %+v, want exactly one scheduled render for changed", renderer.calls)
	}
	if renderer.calls[0].ItemID == "same" || renderer.calls[0].ItemID == "dead" {
		t.Errorf("render calls = %+v, unchanged/dead items must not render", renderer.calls)
	}
}

type fakeRenderer struct {
	calls []workerclient.RenderRequest
}

func (f *fakeRenderer) Render(_ context.Context, req workerclient.RenderRequest) (workerclient.RenderResult, error) {
	f.calls = append(f.calls, req)
	return workerclient.RenderResult{
		ItemID: req.ItemID, URL: req.URL, ContentHash: "hash-new", BrowserMS: 100,
		Results: map[string]workerclient.RenderArtifact{
			"html":       {OK: true, Key: "archives/" + req.ItemID + "/html", Bytes: 100, SHA256: strings.Repeat("a", 64)},
			"screenshot": {OK: true, Key: "archives/" + req.ItemID + "/screenshot", Bytes: 50, SHA256: strings.Repeat("b", 64)},
		},
	}, nil
}

func twoDigit(i int) string {
	if i < 10 {
		return "0" + string(rune('0'+i))
	}
	return string(rune('0'+i/10)) + string(rune('0'+i%10))
}

func TestChangedPageDoesNotQueueAnotherRenderOnEveryRecheck(t *testing.T) {
	s := openStore(t)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	old := now.Add(-40 * 24 * time.Hour)
	pageURL := "https://example.test/moves"
	oldText := extractText(t, pageURL, fixedHTML)
	seedLinkItem(t, s, "item-1", pageURL, old, oldText)

	newHTML := `<html><body><p>The article was updated once and then stayed put.</p></body></html>`
	fetcher := &fakeFetcher{resp: func(_ context.Context, u string) (*linkcheck.Page, error) {
		return htmlPage(t, u, newHTML), nil
	}}
	checker := &linkcheck.Checker{Store: s, Fetcher: fetcher, Now: func() time.Time { return now }}
	if n, err := checker.Pass(context.Background()); err != nil || n != 1 {
		t.Fatalf("day1 Pass = %d, %v; want 1", n, err)
	}
	firstJobs := dueArchiveJobs(t, s, now)
	if len(firstJobs) != 1 {
		t.Fatalf("day1 archive jobs = %d, want the changed page queued once", len(firstJobs))
	}
	loop := &archive.Loop{Store: s, Renderer: &fakeRenderer{}, Now: func() time.Time { return now }}
	if _, err := loop.Pass(context.Background()); err != nil {
		t.Fatalf("archive Pass: %v", err)
	}
	rendered, err := s.ArchiveJobForItem(context.Background(), "item-1")
	if err != nil {
		t.Fatalf("ArchiveJobForItem: %v", err)
	}
	if rendered.State != model.ArchiveDone {
		t.Fatalf("archive job state = %q, want done", rendered.State)
	}

	// Eight days later the page is still the new one: due again, but unchanged
	// against the last observed text hash, so no second render is queued.
	now = now.Add(8 * 24 * time.Hour)
	if n, err := checker.Pass(context.Background()); err != nil || n != 1 {
		t.Fatalf("day9 Pass = %d, %v; want 1", n, err)
	}
	if jobs := dueArchiveJobs(t, s, now); len(jobs) != 0 {
		t.Fatalf("day9 queued archive jobs = %+v, want none (unchanged since last check)", jobs)
	}
	after, _ := s.ArchiveJobForItem(context.Background(), "item-1")
	if after.State != model.ArchiveDone || after.Generation != rendered.Generation {
		t.Errorf("archive job after day9 = state %q gen %d, want done gen %d untouched", after.State, after.Generation, rendered.Generation)
	}
	item, _ := s.GetItem(context.Background(), "item-1")
	if item.LastTextHash != textHashForTest(newHTML, pageURL, t) {
		t.Errorf("last_text_hash = %q, want the observed new-page hash", item.LastTextHash)
	}
}

func textHashForTest(htmlText, pageURL string, t *testing.T) string {
	t.Helper()
	text := extractText(t, pageURL, htmlText)
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
