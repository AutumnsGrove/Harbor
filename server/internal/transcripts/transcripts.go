// Package transcripts fetches a saved video's captions and turns them into
// plain text for the store, FTS5 and the embedding (phase 7, plans/07).
//
// The source is yt-dlp, not a hand-rolled HTTP call. Spike S8 (2026-12-18)
// measured it on the potato: the watch page answers 302 to Google's /sorry/
// wall, InnerTube answers LOGIN_REQUIRED, and the caption endpoint answers 200
// with 0 bytes without a browser PO token. yt-dlp with the web_embedded client
// and its n-challenge solver returned usable text for 8/10 real library videos;
// 2/10 had a clean "no captions" answer. quickjs-ng is the JS runtime (2.5 MB,
// static), so Node stays out of the image.
//
// The per-IP throttle is real and outlives the burst (observed 20+ minutes on
// the potato), so fetches run one at a time process-wide with a minimum gap, a
// 429 backoff and a short success cache. Every outcome is a state the item
// keeps (`ok`, `unavailable`, `error`, `too_large`); a transcript never fails a
// save.
package transcripts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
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
	// Unavailable is a definitive answer: no tracks, captions disabled, the
	// video removed or embedding disabled. Retried at most monthly.
	Unavailable State = "unavailable"
	// Error is transient: a throttle, a network failure, a missing binary, an
	// advertised track that came back empty. Worth retrying later.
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
// cap as too_large before it is parsed or stored.
const (
	MaxChars        = 500_000
	MaxPayloadBytes = 4 << 20
)

// Defaults. The timeout is per yt-dlp invocation and generous because the
// solver runs JavaScript on the potato's Cortex-A53.
const (
	defaultTimeout  = 90 * time.Second
	defaultMinGap   = 2 * time.Second
	defaultCacheTTL = time.Hour
)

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
	// YtDlp is the binary name or path. Default "yt-dlp".
	YtDlp string
	// QuickJS is the JS runtime yt-dlp solves the n challenge with; rendered
	// as --js-runtimes quickjs:<path>. Default "qjs".
	QuickJS string
	// Langs is the preferred language order; a regional variant (en-US) counts
	// for its base (en). Default ["en"].
	Langs []string
	// Log defaults to slog.Default().
	Log *slog.Logger
	// Timeout bounds one yt-dlp invocation.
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

	run   func(ctx context.Context, name string, args []string, stdin []byte) (stdout, stderr string, err error)
	sleep func(ctx context.Context, d time.Duration) error
	now   func() time.Time
}

type cacheEntry struct {
	result  Result
	expires time.Time
}

// Fetcher is the throttled transcript source. Safe for concurrent use: one
// fetch runs at a time process-wide.
type Fetcher struct {
	cfg Config

	gate     chan struct{}
	mu       sync.Mutex
	lastDone time.Time
	cache    map[string]cacheEntry
}

// New builds a fetcher. It never fails; a missing binary is the first call's
// error outcome.
func New(cfg Config) *Fetcher {
	if strings.TrimSpace(cfg.YtDlp) == "" {
		cfg.YtDlp = "yt-dlp"
	}
	if strings.TrimSpace(cfg.QuickJS) == "" {
		cfg.QuickJS = "qjs"
	}
	if len(cfg.Langs) == 0 {
		cfg.Langs = []string{"en"}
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
	if cfg.run == nil {
		cfg.run = execRunner
	}
	if cfg.sleep == nil {
		cfg.sleep = sleepCtx
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}
	return &Fetcher{cfg: cfg, gate: make(chan struct{}, 1), cache: map[string]cacheEntry{}}
}

// FetchYouTube gets the transcript for an eleven-character YouTube video id.
// Every outcome is a Result; the only error path is a cancelled context.
func (f *Fetcher) FetchYouTube(ctx context.Context, videoID string) Result {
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
				result = Result{State: Error, Reason: "YouTube is rate-limiting transcript requests from this box (HTTP 429); retrying later usually works: " + result.Reason}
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

// once is one info-then-subtitle attempt with no throttle or cache. The bool
// reports whether the failure was a 429 worth backing off for.
func (f *Fetcher) once(ctx context.Context, videoID string) (Result, bool) {
	watch := "https://www.youtube.com/watch?v=" + videoID
	infoOut, infoErr, err := f.ytdlp(ctx, append(f.baseArgs(), "--skip-download", "-j", watch)...)
	if err != nil {
		return f.failure("reading the video's info", infoErr, infoOut, err)
	}
	var info ytDlpInfo
	if err := json.Unmarshal([]byte(infoOut), &info); err != nil {
		return Result{State: Error, Reason: "yt-dlp's video info is not JSON: " + err.Error()}, false
	}
	subtitles, automatic, present := info.tracks()
	if !present {
		return Result{State: Error, Reason: "yt-dlp's player answer omitted the caption maps (throttled?)"}, false
	}
	lang, auto, ok := pickTrack(subtitles, automatic, f.cfg.Langs)
	if !ok {
		return Result{State: Unavailable, Reason: "the video has no caption tracks (captions disabled or embedding disabled)"}, false
	}

	dir, err := os.MkdirTemp("", "harbor-transcript-")
	if err != nil {
		return Result{State: Error, Reason: "could not make a temp dir: " + err.Error()}, false
	}
	defer os.RemoveAll(dir)

	args := append(f.baseArgs(),
		"--skip-download",
		"--no-simulate",
		"--sub-langs", lang,
		"--sub-format", "json3",
		"-o", filepath.Join(dir, "%(id)s"),
	)
	if auto {
		args = append(args, "--write-auto-sub")
	} else {
		args = append(args, "--write-subs")
	}
	args = append(args, watch)
	subOut, subErr, err := f.ytdlp(ctx, args...)
	if err != nil {
		return f.failure("fetching the caption track", subErr, subOut, err)
	}

	file, err := firstSubtitleFile(dir)
	if err != nil {
		return Result{State: Error, Reason: fmt.Sprintf("yt-dlp exited 0 but wrote no subtitle file for %s", lang)}, false
	}
	size, err := fileSize(file)
	if err != nil {
		return Result{State: Error, Reason: "reading the caption payload: " + err.Error()}, false
	}
	if size > MaxPayloadBytes {
		return Result{State: TooLarge, Reason: fmt.Sprintf("the caption payload is %d bytes, cap %d", size, MaxPayloadBytes)}, false
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return Result{State: Error, Reason: "reading the caption payload: " + err.Error()}, false
	}
	cues, err := ParseJSON3(data)
	if err != nil {
		return Result{State: Unavailable, Reason: "the caption payload could not be read: " + err.Error()}, false
	}
	// Paragraphs carry their start time (`[m:ss] `) so the item page can link
	// into the video; the words are the same for FTS and the embedding.
	text := TimedPlain(cues)
	if auto {
		text = TimedPlainAuto(cues)
	}
	if text == "" {
		return Result{State: Unavailable, Reason: "the caption track was empty"}, false
	}
	if runes := []rune(text); len(runes) > MaxChars {
		text = string(runes[:MaxChars])
	}
	return Result{State: OK, Text: text, Lang: lang}, false
}

// baseArgs is the flag set both yt-dlp calls share. The web_embedded client
// and --ignore-no-formats-error are what get past the bot check; quickjs is
// the n-challenge runtime.
func (f *Fetcher) baseArgs() []string {
	return []string{
		"--js-runtimes", "quickjs:" + f.cfg.QuickJS,
		"--extractor-args", "youtube:player_client=web_embedded",
		"--ignore-no-formats-error",
		"--no-warnings",
	}
}

// ytdlp runs one invocation bounded by the configured timeout. Both stdout and
// stderr are captured so a 429 or a terminal answer can be recognised even
// when yt-dlp exits non-zero.
func (f *Fetcher) ytdlp(ctx context.Context, args ...string) (stdout, stderr string, err error) {
	runCtx, cancel := context.WithTimeout(ctx, f.cfg.Timeout)
	defer cancel()
	return f.cfg.run(runCtx, f.cfg.YtDlp, args, nil)
}

// terminalMessages are yt-dlp's answers that say the video has nothing to give
// and a retry will not change it (spike S8's removed video and disabled
// captions cases). They are "unavailable", not an error.
var terminalMessages = []string{
	"video unavailable",
	"this video is unavailable",
	"private video",
	"been removed",
	"account associated with this video has been terminated",
	"video has been removed",
	"members-only",
	"sign in to confirm your age",
	"playback on other websites has been disabled", // embedding disabled
}

// failure turns a non-zero yt-dlp exit into an outcome. A 429 is retried by
// the caller; a terminal message is unavailable; everything else is error.
func (f *Fetcher) failure(step, stderr, stdout string, err error) (Result, bool) {
	detail := lastLine(stderr)
	if detail == "" {
		detail = lastLine(stdout)
	}
	combined := strings.ToLower(stderr + "\n" + stdout + "\n" + err.Error())
	if strings.Contains(combined, "429") && strings.Contains(combined, "too many requests") {
		return Result{State: Error, Reason: step + ": " + firstNonEmpty(detail, err.Error())}, true
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return Result{State: Error, Reason: "yt-dlp is not installed (or its quickjs runtime is missing): " + err.Error()}, false
	}
	for _, phrase := range terminalMessages {
		if strings.Contains(combined, phrase) {
			return Result{State: Unavailable, Reason: step + ": " + firstNonEmpty(detail, phrase)}, false
		}
	}
	return Result{State: Error, Reason: step + ": " + firstNonEmpty(detail, err.Error())}, false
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

// execRunner is the real runner: exec.CommandContext with stdout and stderr
// captured separately, never mixing them into one buffer.
func execRunner(ctx context.Context, name string, args []string, stdin []byte) (string, string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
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

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
