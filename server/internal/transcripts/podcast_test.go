package transcripts

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// plans/07 test 8: a podcast episode with a published transcript uses it; one
// without sets unavailable; no audio is ever fetched (assert on every URL the
// fetcher asked for).

const podcastPage = `<!doctype html><html><head>
<title>Episode 12 — The Metric System</title>
<link rel="alternate" type="application/rss+xml" title="Feed" href="/feed.xml">
</head><body>Show notes</body></html>`

const podcastFeed = `<?xml version="1.0"?><rss version="2.0"
  xmlns:podcast="https://podcastindex.org/namespace/1.0"><channel>
<item>
  <title>Episode 11 — Something Else</title>
  <link>https://pod.example/episodes/11</link>
  <enclosure url="https://cdn.example/11.mp3" type="audio/mpeg" length="1"/>
</item>
<item>
  <title>Episode 12 — The Metric System</title>
  <link>https://pod.example/episodes/12</link>
  <enclosure url="https://cdn.example/12.mp3" type="audio/mpeg" length="1"/>
  <podcast:transcript url="https://cdn.example/12.vtt" type="text/vtt"/>
</item>
</channel></rss>`

const podcastVTT = "WEBVTT\n\n00:00:01.000 --> 00:00:04.000\nWelcome to the show.\n\n00:01:02.000 --> 00:01:05.000\nThe metric system was a revolution.\n"

type fakePodcastHTTP struct {
	t     *testing.T
	pages map[string]struct {
		body string
		typ  string
	}
	fail  map[string]error
	asked []string
}

func (f *fakePodcastHTTP) get(_ context.Context, rawURL string) ([]byte, string, error) {
	f.asked = append(f.asked, rawURL)
	if err, ok := f.fail[rawURL]; ok {
		return nil, "", err
	}
	page, ok := f.pages[rawURL]
	if !ok {
		f.t.Fatalf("unexpected fetch: %s (asked: %v)", rawURL, f.asked)
	}
	return []byte(page.body), page.typ, nil
}

func newPodcastFetcher(t *testing.T, h *fakePodcastHTTP) *Fetcher {
	t.Helper()
	return New(Config{
		Get:   h.get,
		now:   func() time.Time { return time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC) },
		sleep: func(context.Context, time.Duration) error { return nil },
	})
}

func podcastHTTP(t *testing.T, transcript string) *fakePodcastHTTP {
	return &fakePodcastHTTP{t: t, pages: map[string]struct {
		body string
		typ  string
	}{
		"https://pod.example/episodes/12": {podcastPage, "text/html"},
		"https://pod.example/feed.xml":    {podcastFeed, "application/rss+xml"},
		"https://cdn.example/12.vtt":      {transcript, "text/vtt"},
	}}
}

func TestFetchPodcastUsesThePublishedTranscript(t *testing.T) {
	h := podcastHTTP(t, podcastVTT)
	got := newPodcastFetcher(t, h).FetchPodcast(context.Background(), "https://pod.example/episodes/12")
	if got.State != OK {
		t.Fatalf("result = %+v, want ok", got)
	}
	if !strings.Contains(got.Text, "[0:01] Welcome to the show.") || !strings.Contains(got.Text, "[1:02] The metric system was a revolution.") {
		t.Errorf("text = %q, want timed paragraphs", got.Text)
	}
	// The page, the feed and the transcript — never an enclosure or audio URL.
	for _, asked := range h.asked {
		if strings.Contains(asked, ".mp3") || strings.Contains(asked, "11") {
			t.Errorf("fetched %s; audio or another episode must never be requested", asked)
		}
	}
	if len(h.asked) != 3 {
		t.Errorf("asked %d URLs (%v), want 3", len(h.asked), h.asked)
	}
}

func TestFetchPodcastWithoutAPublishedTranscriptIsUnavailable(t *testing.T) {
	t.Run("the feed has no transcript for the episode", func(t *testing.T) {
		h := podcastHTTP(t, podcastVTT)
		h.pages["https://pod.example/feed.xml"] = struct {
			body string
			typ  string
		}{strings.Replace(podcastFeed, `<podcast:transcript url="https://cdn.example/12.vtt" type="text/vtt"/>`, "", 1), "application/rss+xml"}
		got := newPodcastFetcher(t, h).FetchPodcast(context.Background(), "https://pod.example/episodes/12")
		if got.State != Unavailable {
			t.Errorf("result = %+v, want unavailable", got)
		}
	})
	t.Run("the page links no feed", func(t *testing.T) {
		h := &fakePodcastHTTP{t: t, pages: map[string]struct {
			body string
			typ  string
		}{"https://pod.example/episodes/12": {"<html><body>no feed</body></html>", "text/html"}}}
		got := newPodcastFetcher(t, h).FetchPodcast(context.Background(), "https://pod.example/episodes/12")
		if got.State != Unavailable {
			t.Errorf("result = %+v, want unavailable", got)
		}
		if len(h.asked) != 1 {
			t.Errorf("asked %v, want just the page", h.asked)
		}
	})
	t.Run("a network failure is error", func(t *testing.T) {
		h := podcastHTTP(t, podcastVTT)
		h.fail = map[string]error{"https://pod.example/feed.xml": errors.New("connection reset")}
		got := newPodcastFetcher(t, h).FetchPodcast(context.Background(), "https://pod.example/episodes/12")
		if got.State != Error {
			t.Errorf("result = %+v, want error", got)
		}
	})
	t.Run("no fetcher configured is unavailable", func(t *testing.T) {
		got := New(Config{}).FetchPodcast(context.Background(), "https://pod.example/episodes/12")
		if got.State != Unavailable {
			t.Errorf("result = %+v, want unavailable", got)
		}
	})
}
