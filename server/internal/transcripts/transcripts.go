// Package transcripts fetches a saved video's captions and turns them into
// plain text for the store, FTS5 and the embedding (phase 7, plans/07).
//
// The source is Tavily's Extract API. YouTube's watch page answers 302 to
// Google's /sorry/ wall on the potato's IP, InnerTube answers LOGIN_REQUIRED
// and the caption endpoint answers 200 with 0 bytes without a browser PO
// token, so the page is read through Tavily instead of a local browser stack.
// Tavily returns the video's header, description and a "Transcript" section
// stamped [m:ss]; this package keeps only the stamped transcript lines, as
// timed paragraphs. One HTTPS call replaces the bundled yt-dlp + quickjs
// binaries the first S8 spike used: those spawned a Python runtime and a JS
// engine as child processes on a 2 GB board and took the potato down when a
// backfill ran them back to back (2026-12-19).
//
// Every outcome is a state the item keeps (`ok`, `unavailable`, `error`,
// `too_large`); a transcript never fails a save.
package transcripts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

// State is what the item's transcript_state column holds after a fetch. ” is
// "never looked"; the four values are one outcome each (plans/07 test 4).
type State string

const (
	// OK is a stored transcript.
	OK State = "ok"
	// Unavailable is a definitive answer: no captions, captions disabled, the
	// video removed or embedding disabled. Retried at most monthly.
	Unavailable State = "unavailable"
	// Error is transient: a throttle, a network failure, a missing key. Worth
	// retrying later.
	Error State = "error"
	// TooLarge is a payload past the cap; stored as a state, not refused.
	TooLarge State = "too_large"
)

// ErrTooLarge is what a Config.Get fetch reports for a payload over the cap, so
// the podcast path records too_large for the 30-day reuse instead of an error
// that would refetch on every pass.
var ErrTooLarge = errors.New("transcripts: payload too large")

// Caps. MaxChars trims a very long transcript to what the shape allows and
// keeps the item ok; MaxPayloadBytes refuses a raw caption payload past the
// cap as too_large before it is parsed or stored. A Tavily response for one
// video is a small JSON envelope around that payload, so the HTTP body cap
// leaves room for it; a bigger answer is refused unread.
const (
	MaxChars           = 500_000
	MaxPayloadBytes    = 4 << 20
	maxTavilyBodyBytes = 6 << 20
)

// Defaults. The timeout bounds one Tavily Extract call. The gap between calls
// keeps a backfill gentle on the API; the backoff is for a 429.
const (
	defaultTimeout  = 90 * time.Second
	defaultMinGap   = 2 * time.Second
	defaultCacheTTL = time.Hour
	// tavilyTimeout is the server-side extraction timeout, in seconds (the
	// API's own maximum). The client deadline is defaultTimeout.
	tavilyTimeoutSeconds = 60
)

// defaultTavilyURL is the Extract endpoint. Extraction reads the page on
// Tavily's side; the potato only posts a URL and parses the answer.
const defaultTavilyURL = "https://api.tavily.com/extract"

// Result is one fetch's outcome: a state, and when ok, the text and language.
// Reason is for the log and the error surface, never the canvas copy.
type Result struct {
	State  State
	Text   string
	Lang   string
	Reason string
}

// Config is everything the fetcher needs. Zero values get the defaults; the
// unexported fields are test hooks.
type Config struct {
	// TavilyAPIKey is the Extract API key. Empty is a normal configuration:
	// every video outcome is an error naming the missing key, never a failed
	// save.
	TavilyAPIKey string
	// TavilyURL is the Extract endpoint. Default "https://api.tavily.com/extract".
	TavilyURL string
	// Lang is the language label recorded on a successful transcript
	// (transcript_lang). Tavily's Extract returns the page's own transcript
	// text; the default label is "en".
	Lang string
	// Log defaults to slog.Default().
	Log *slog.Logger
	// Timeout bounds one Extract call.
	Timeout time.Duration
	// MinGap is the minimum time between the end of one fetch and the start of
	// the next.
	MinGap time.Duration
	// Backoffs are the waits before each retry of a 429. An empty slice
	// disables the retry (one wait is inserted per attempt).
	Backoffs []time.Duration
	// CacheTTL is how long a successful transcript is reused.
	CacheTTL time.Duration
	// Get fetches a URL for the podcast path: the episode page, its RSS feed
	// and the published transcript. Nil disables podcast transcripts.
	Get func(ctx context.Context, rawURL string) (body []byte, contentType string, err error)

	sleep func(ctx context.Context, d time.Duration) error
	now   func() time.Time
}

type cacheEntry struct {
	result  Result
	expires time.Time
}

// Fetcher is the throttled transcript source. Safe for concurrent use: one
// YouTube fetch runs at a time process-wide, and podcast fetches serialise and
// space requests per host.
type Fetcher struct {
	cfg Config

	client   *http.Client
	gate     chan struct{}
	mu       sync.Mutex
	lastDone time.Time
	cache    map[string]cacheEntry

	pacerMu sync.Mutex
	pacers  map[string]*hostPacer
}

// hostPacer is one podcast host's turnstile and the end of its last request.
// The turnstile serialises requests to that host; `last` is read and written
// only while holding it.
type hostPacer struct {
	turn chan struct{}
	mu   sync.Mutex
	last time.Time
}

// New builds a fetcher. It never fails; a missing key is the first call's
// error outcome.
func New(cfg Config) *Fetcher {
	if strings.TrimSpace(cfg.TavilyURL) == "" {
		cfg.TavilyURL = defaultTavilyURL
	}
	if strings.TrimSpace(cfg.Lang) == "" {
		cfg.Lang = "en"
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.MinGap <= 0 {
		cfg.MinGap = defaultMinGap
	}
	if cfg.Backoffs == nil {
		cfg.Backoffs = []time.Duration{8 * time.Second, 20 * time.Second}
	}
	if cfg.CacheTTL <= 0 {
		cfg.CacheTTL = defaultCacheTTL
	}
	if cfg.sleep == nil {
		cfg.sleep = sleepCtx
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}
	return &Fetcher{
		cfg:    cfg,
		client: &http.Client{Timeout: cfg.Timeout},
		gate:   make(chan struct{}, 1),
		cache:  map[string]cacheEntry{},
		pacers: map[string]*hostPacer{},
	}
}

// FetchYouTube gets the transcript for an eleven-character YouTube video id.
// Every outcome is a Result; the only error path is a cancelled context.
func (f *Fetcher) FetchYouTube(ctx context.Context, videoID string) Result {
	// Without a key every fetch fails the same way: report it before taking
	// the gate or spending the process-wide gap, so a backfill with no key is
	// instant instead of 2 s per video.
	if strings.TrimSpace(f.cfg.TavilyAPIKey) == "" {
		return Result{State: Error, Reason: "transcript fetch is not configured: TAVILY_API_KEY is empty"}
	}
	if result, ok := f.cached(videoID); ok {
		return result
	}

	select {
	case f.gate <- struct{}{}:
	case <-ctx.Done():
		return Result{State: Error, Reason: "transcript fetch cancelled"}
	}
	defer func() { <-f.gate }()

	if result, ok := f.cached(videoID); ok {
		return result
	}
	if err := f.waitGap(ctx); err != nil {
		return Result{State: Error, Reason: "transcript fetch cancelled"}
	}
	defer f.markDone()

	for attempt := 0; ; attempt++ {
		result, rateLimited := f.once(ctx, videoID)
		if !rateLimited || attempt >= len(f.cfg.Backoffs) {
			if rateLimited {
				result = Result{State: Error, Reason: "Tavily is rate-limiting transcript requests (HTTP 429); retrying later usually works: " + result.Reason}
			}
			if result.State == OK {
				f.putCache(videoID, result)
			}
			return result
		}
		f.cfg.Log.Warn("transcript fetch rate-limited; backing off", "video", videoID, "attempt", attempt+1, "backoff", f.cfg.Backoffs[attempt])
		if err := f.cfg.sleep(ctx, f.cfg.Backoffs[attempt]); err != nil {
			return Result{State: Error, Reason: "transcript fetch cancelled"}
		}
	}
}

// tavilyResponse is the slice of the Extract API's answer this package reads:
// the one successful extraction and any per-URL failure.
type tavilyResponse struct {
	Results []struct {
		URL        string `json:"url"`
		RawContent string `json:"raw_content"`
	} `json:"results"`
	FailedResults []struct {
		URL   string `json:"url"`
		Error string `json:"error"`
	} `json:"failed_results"`
}

// once is one Extract call with no throttle or cache. The bool reports whether
// the failure was a 429 worth backing off for.
func (f *Fetcher) once(ctx context.Context, videoID string) (Result, bool) {
	watch := "https://www.youtube.com/watch?v=" + videoID
	reqBody, err := json.Marshal(map[string]any{
		"urls":    []string{watch},
		"format":  "text",
		"timeout": tavilyTimeoutSeconds,
	})
	if err != nil {
		return Result{State: Error, Reason: "building the Tavily request: " + err.Error()}, false
	}
	reqCtx, cancel := context.WithTimeout(ctx, f.cfg.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, f.cfg.TavilyURL, bytes.NewReader(reqBody))
	if err != nil {
		return Result{State: Error, Reason: "building the Tavily request: " + err.Error()}, false
	}
	req.Header.Set("Authorization", "Bearer "+f.cfg.TavilyAPIKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := f.client.Do(req)
	if err != nil {
		return Result{State: Error, Reason: "reading the video's transcript through Tavily: " + err.Error()}, false
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTavilyBodyBytes+1))
	if err != nil {
		return Result{State: Error, Reason: "reading the video's transcript through Tavily: " + err.Error()}, false
	}
	if len(body) > maxTavilyBodyBytes {
		return Result{State: TooLarge, Reason: fmt.Sprintf("the Tavily answer is over %d bytes", maxTavilyBodyBytes)}, false
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return Result{State: Error, Reason: "Tavily extract answered 429 (too many requests)"}, true
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Result{State: Error, Reason: fmt.Sprintf("Tavily extract answered %d: %s", resp.StatusCode, truncate(string(body), 200))}, false
	}

	var answer tavilyResponse
	if err := json.Unmarshal(body, &answer); err != nil {
		return Result{State: Error, Reason: "Tavily's answer is not JSON: " + err.Error()}, false
	}
	if len(answer.Results) == 0 {
		if len(answer.FailedResults) > 0 {
			return Result{State: Error, Reason: "Tavily could not extract the video: " + truncate(answer.FailedResults[0].Error, 200)}, false
		}
		return Result{State: Error, Reason: "Tavily returned no extraction for the video"}, false
	}

	raw := answer.Results[0].RawContent
	if len(raw) > MaxPayloadBytes {
		return Result{State: TooLarge, Reason: fmt.Sprintf("the extracted page is %d bytes, cap %d", len(raw), MaxPayloadBytes)}, false
	}
	text, ok := parseTavilyTranscript(raw)
	if !ok {
		return Result{State: Unavailable, Reason: "the video has no stamped transcript in the extracted page"}, false
	}
	if runes := []rune(text); len(runes) > MaxChars {
		text = string(runes[:MaxChars])
	}
	return Result{State: OK, Text: text, Lang: f.cfg.Lang}, false
}

// truncate shortens an error detail for a log line and the item's reason.
func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

func (f *Fetcher) waitGap(ctx context.Context) error {
	f.mu.Lock()
	last := f.lastDone
	f.mu.Unlock()
	if last.IsZero() {
		return nil
	}
	wait := f.cfg.MinGap - f.cfg.now().Sub(last)
	if wait <= 0 {
		return nil
	}
	return f.cfg.sleep(ctx, wait)
}

func (f *Fetcher) markDone() {
	f.mu.Lock()
	f.lastDone = f.cfg.now()
	f.mu.Unlock()
}

func (f *Fetcher) cached(videoID string) (Result, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	entry, ok := f.cache[videoID]
	if !ok || f.cfg.now().After(entry.expires) {
		delete(f.cache, videoID)
		return Result{}, false
	}
	return entry.result, true
}

func (f *Fetcher) putCache(videoID string, result Result) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cache[videoID] = cacheEntry{result: result, expires: f.cfg.now().Add(f.cfg.CacheTTL)}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
