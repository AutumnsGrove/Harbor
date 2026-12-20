package transcripts

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeClock is the test clock and sleeper the fetcher accepts through its
// unexported hooks, so cache expiry and retry backoff are deterministic.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func (f *fakeClock) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fakeClock) sleep(_ context.Context, d time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sleeps = append(f.sleeps, d)
	return nil
}

func (f *fakeClock) advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
}

// tavilyServer serves the Extract API's envelope around one raw_content string.
type tavilyServer struct {
	mu     sync.Mutex
	bodies []string
	auths  []string
	// status and payload, when set, replace the canned answer per call; the
	// handler pops one entry per request, falling back to the defaults.
	statuses []int
	payloads []string
}

func (s *tavilyServer) handler(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", ct)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading request body: %v", err)
		}
		s.mu.Lock()
		s.bodies = append(s.bodies, string(body))
		s.auths = append(s.auths, r.Header.Get("Authorization"))
		status := http.StatusOK
		payload := `{"results":[{"url":"https://www.youtube.com/watch?v=HDKUEXBF3B4","raw_content":""}],"failed_results":[]}`
		if len(s.statuses) > 0 {
			status = s.statuses[0]
			s.statuses = s.statuses[1:]
		}
		if len(s.payloads) > 0 {
			payload = s.payloads[0]
			s.payloads = s.payloads[1:]
		}
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, payload)
	}
}

func tavilyBody(rawContent string) string {
	answer := map[string]any{
		"results": []map[string]any{{
			"url":         "https://www.youtube.com/watch?v=HDKUEXBF3B4",
			"raw_content": rawContent,
		}},
		"failed_results": []any{},
	}
	body, _ := json.Marshal(answer)
	return string(body)
}

func newTestFetcher(t *testing.T, srv *tavilyServer, clk *fakeClock, mutate func(*Config)) *Fetcher {
	t.Helper()
	httpSrv := httptest.NewServer(srv.handler(t))
	t.Cleanup(httpSrv.Close)
	if clk == nil {
		clk = &fakeClock{now: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	}
	cfg := Config{
		TavilyAPIKey: "tvly-test-key",
		TavilyURL:    httpSrv.URL,
		MinGap:       2 * time.Second,
		Backoffs:     []time.Duration{8 * time.Second, 20 * time.Second},
		CacheTTL:     time.Hour,
		sleep:        clk.sleep,
		now:          clk.clock,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	return New(cfg)
}

const transcriptPage = `Mac Miller - 5 Dollar Pony Rides
Channel: Mac Miller (verified)
5.09M subscribers
Description
Balloonerism is out now.
Transcript
[0:00] Hello there,
[0:00] general Kenobi.
`

func TestFetchYouTubeGetsTheStampedTranscript(t *testing.T) {
	srv := &tavilyServer{payloads: []string{tavilyBody(transcriptPage)}}
	fet := newTestFetcher(t, srv, nil, nil)

	got := fet.FetchYouTube(context.Background(), "HDKUEXBF3B4")
	if got.State != OK {
		t.Fatalf("result = %+v, want ok", got)
	}
	if got.Lang != "en" {
		t.Errorf("lang = %q, want the configured label en", got.Lang)
	}
	if got.Text != "[0:00] Hello there, general Kenobi." {
		t.Errorf("text = %q, want paragraphs stamped with their start time and free of the header", got.Text)
	}
	if len(srv.bodies) != 1 {
		t.Fatalf("requests = %d, want 1", len(srv.bodies))
	}
	if srv.auths[0] != "Bearer tvly-test-key" {
		t.Errorf("Authorization = %q, want the bearer key", srv.auths[0])
	}
	var sent struct {
		URLs   []string `json:"urls"`
		Format string   `json:"format"`
	}
	if err := json.Unmarshal([]byte(srv.bodies[0]), &sent); err != nil {
		t.Fatalf("request body is not JSON: %v (%s)", err, srv.bodies[0])
	}
	if len(sent.URLs) != 1 || sent.URLs[0] != "https://www.youtube.com/watch?v=HDKUEXBF3B4" {
		t.Errorf("urls = %v, want the watch URL", sent.URLs)
	}
	if sent.Format != "text" {
		t.Errorf("format = %q, want text", sent.Format)
	}
}

func TestFetchYouTubeTranscriptDoesNotDoubleClean(t *testing.T) {
	// An entity that decodes to angle brackets must survive: cleaning twice
	// would decode &lt; then strip the decoded "< ... >" as a tag.
	page := "Title\nTranscript\n[0:00] if a &lt; b and c &gt; d then run\n"
	parsed, ok := parseTavilyTranscript(page)
	if !ok {
		t.Fatal("parseTavilyTranscript returned no text")
	}
	want := "[0:00] if a < b and c > d then run"
	if parsed != want {
		t.Errorf("text = %q, want %q", parsed, want)
	}
}

func TestFetchYouTubeTranscriptParagraphsBreakOnPauses(t *testing.T) {
	page := "Title\nTranscript\n[0:00] first thought\n[0:10] still the first thought\n[2:00] a much later thought\n"
	parsed, ok := parseTavilyTranscript(page)
	if !ok {
		t.Fatal("parseTavilyTranscript returned no text")
	}
	want := "[0:00] first thought still the first thought\n\n[2:00] a much later thought"
	if parsed != want {
		t.Errorf("text = %q, want %q", parsed, want)
	}
}

func TestFetchYouTubeStates(t *testing.T) {
	t.Run("a Transcript heading with no stamped lines is unavailable", func(t *testing.T) {
		srv := &tavilyServer{payloads: []string{tavilyBody("Title\nTranscript\nFollow along using the transcript.\nShow transcript\nImage 16 ### Channel\nVideo details\n")}}
		got := newTestFetcher(t, srv, nil, nil).FetchYouTube(context.Background(), "7Cbsq83rJJw")
		if got.State != Unavailable {
			t.Errorf("state = %q (%s), want unavailable", got.State, got.Reason)
		}
	})
	t.Run("a page with no Transcript heading is unavailable", func(t *testing.T) {
		srv := &tavilyServer{payloads: []string{tavilyBody("Title\nDescription\njust the description\n")}}
		got := newTestFetcher(t, srv, nil, nil).FetchYouTube(context.Background(), "HDKUEXBF3B4")
		if got.State != Unavailable {
			t.Errorf("state = %q (%s), want unavailable", got.State, got.Reason)
		}
	})
	t.Run("a per-URL failure is error", func(t *testing.T) {
		payload := `{"results":[],"failed_results":[{"url":"https://www.youtube.com/watch?v=HDKUEXBF3B4","error":"Failed to retrieve content"}]}`
		srv := &tavilyServer{payloads: []string{payload}}
		got := newTestFetcher(t, srv, nil, nil).FetchYouTube(context.Background(), "HDKUEXBF3B4")
		if got.State != Error || !strings.Contains(got.Reason, "Failed to retrieve content") {
			t.Errorf("result = %+v, want error carrying the per-URL failure", got)
		}
	})
	t.Run("a non-2xx answer is error", func(t *testing.T) {
		srv := &tavilyServer{statuses: []int{http.StatusInternalServerError}, payloads: []string{"boom"}}
		got := newTestFetcher(t, srv, nil, nil).FetchYouTube(context.Background(), "HDKUEXBF3B4")
		if got.State != Error || !strings.Contains(got.Reason, "500") {
			t.Errorf("result = %+v, want error naming the status", got)
		}
	})
	t.Run("an unparseable answer is error", func(t *testing.T) {
		srv := &tavilyServer{payloads: []string{"not json at all"}}
		got := newTestFetcher(t, srv, nil, nil).FetchYouTube(context.Background(), "HDKUEXBF3B4")
		if got.State != Error {
			t.Errorf("state = %q, want error", got.State)
		}
	})
	t.Run("a missing key is an error naming the env var", func(t *testing.T) {
		srv := &tavilyServer{}
		clk := &fakeClock{now: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
		fet := newTestFetcher(t, srv, clk, func(c *Config) { c.TavilyAPIKey = "" })
		got := fet.FetchYouTube(context.Background(), "HDKUEXBF3B4")
		if got.State != Error || !strings.Contains(got.Reason, "TAVILY_API_KEY") {
			t.Errorf("result = %+v, want an error naming TAVILY_API_KEY", got)
		}
		if len(srv.bodies) != 0 {
			t.Errorf("made %d request(s) without a key", len(srv.bodies))
		}
		// A second video catches a reintroduced gap: the first fetch leaves
		// lastDone set, so waitGap would sleep 2 s before the key check if the
		// check moved back behind it.
		got = fet.FetchYouTube(context.Background(), "dQw4w9WgXcQ")
		if got.State != Error || !strings.Contains(got.Reason, "TAVILY_API_KEY") {
			t.Errorf("second result = %+v, want the missing-key error", got)
		}
		if len(clk.sleeps) != 0 {
			t.Errorf("sleeps = %v, want none for a missing key", clk.sleeps)
		}
	})
	t.Run("a huge payload is too_large", func(t *testing.T) {
		big := "Transcript\n[0:00] " + strings.Repeat("x", MaxPayloadBytes)
		srv := &tavilyServer{payloads: []string{tavilyBody(big)}}
		got := newTestFetcher(t, srv, nil, nil).FetchYouTube(context.Background(), "HDKUEXBF3B4")
		if got.State != TooLarge {
			t.Errorf("state = %q, want too_large", got.State)
		}
	})
	t.Run("a long transcript is capped, still ok", func(t *testing.T) {
		var lines []string
		lines = append(lines, "Transcript")
		for i := 0; i < 2000; i++ {
			lines = append(lines, formatStamp(i*60)+" event"+strings.Repeat(" word", 200))
		}
		srv := &tavilyServer{payloads: []string{tavilyBody(strings.Join(lines, "\n"))}}
		got := newTestFetcher(t, srv, nil, nil).FetchYouTube(context.Background(), "HDKUEXBF3B4")
		if got.State != OK {
			t.Fatalf("state = %q (%s), want ok", got.State, got.Reason)
		}
		if len([]rune(got.Text)) > MaxChars {
			t.Errorf("text is %d chars, cap %d", len([]rune(got.Text)), MaxChars)
		}
		if len([]rune(got.Text)) < MaxChars-10 {
			t.Errorf("text is %d chars, want it capped at %d not thrown away", len([]rune(got.Text)), MaxChars)
		}
	})
}

// formatStamp writes a m:ss stamp the way Tavily's transcript lines carry them.
func formatStamp(seconds int) string {
	return "[" + cueStamp(time.Duration(seconds)*time.Second) + "]"
}

func TestFetchYouTubeRetriesA429WithBackoff(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	srv := &tavilyServer{
		statuses: []int{http.StatusTooManyRequests, http.StatusOK},
		payloads: []string{"rate limited", tavilyBody(transcriptPage)},
	}
	fet := newTestFetcher(t, srv, clk, nil)
	got := fet.FetchYouTube(context.Background(), "HDKUEXBF3B4")
	if got.State != OK {
		t.Fatalf("result = %+v, want ok after the 429 backoff", got)
	}
	if len(srv.bodies) != 2 {
		t.Errorf("requests = %d, want 2 (one retry)", len(srv.bodies))
	}
	if len(clk.sleeps) != 1 || clk.sleeps[0] != 8*time.Second {
		t.Errorf("sleeps = %v, want the 8s backoff", clk.sleeps)
	}

	// Rate-limited every time: error, after the backoffs are spent.
	srv2 := &tavilyServer{
		statuses: []int{http.StatusTooManyRequests, http.StatusTooManyRequests, http.StatusTooManyRequests},
		payloads: []string{"rate limited", "rate limited", "rate limited"},
	}
	clk2 := &fakeClock{now: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	got = newTestFetcher(t, srv2, clk2, nil).FetchYouTube(context.Background(), "HDKUEXBF3B4")
	if got.State != Error || !strings.Contains(got.Reason, "rate") {
		t.Errorf("result = %+v, want a rate-limited error", got)
	}
	want := []time.Duration{8 * time.Second, 20 * time.Second}
	if len(clk2.sleeps) != len(want) || clk2.sleeps[0] != want[0] || clk2.sleeps[1] != want[1] {
		t.Errorf("sleeps = %v, want %v", clk2.sleeps, want)
	}
}

func TestFetchYouTubeCachesSuccessesAndSpacesFetches(t *testing.T) {
	clk := &fakeClock{now: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	srv := &tavilyServer{payloads: []string{
		tavilyBody(transcriptPage),
		tavilyBody(transcriptPage),
		tavilyBody(transcriptPage),
	}}
	fet := newTestFetcher(t, srv, clk, nil)
	first := fet.FetchYouTube(context.Background(), "94TqE7ynYWs")
	if first.State != OK {
		t.Fatalf("first = %+v", first)
	}
	again := fet.FetchYouTube(context.Background(), "94TqE7ynYWs")
	if again.State != OK || again.Text != first.Text {
		t.Errorf("cached result = %+v", again)
	}
	if len(srv.bodies) != 1 {
		t.Errorf("requests = %d, want 1 while the cache holds", len(srv.bodies))
	}
	// A different video waits the minimum gap before its first call.
	before := len(clk.sleeps)
	other := fet.FetchYouTube(context.Background(), "HDKUEXBF3B4")
	if other.State != OK {
		t.Fatalf("other = %+v", other)
	}
	if len(clk.sleeps) <= before || clk.sleeps[len(clk.sleeps)-1] != 2*time.Second {
		t.Errorf("sleeps = %v, want a 2s gap before the second fetch", clk.sleeps[before:])
	}
	// Past the TTL the same video is fetched again.
	clk.advance(2 * time.Hour)
	_ = fet.FetchYouTube(context.Background(), "94TqE7ynYWs")
	if len(srv.bodies) != 3 {
		t.Errorf("requests = %d, want a refetch after the cache expired", len(srv.bodies))
	}
}
