package transcripts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A fake yt-dlp: answers the info call from a canned JSON body, and on the
// subtitle call writes a canned payload into the -o directory it was given, so
// the real argument building and file reading are exercised.
type fakeExec struct {
	t          *testing.T
	info       string
	infoErr    string // stderr on the info call
	infoCode   int
	payload    string // written as the .json3 file
	subErr     string
	subCode    int
	noFile     bool
	infoCalls  int
	subCalls   int
	infoArgs   [][]string
	subArgs    [][]string
	sleeps     []time.Duration
	now        time.Time
	runnerErrs []error
}

func (f *fakeExec) run(ctx context.Context, name string, args []string, stdin []byte) (string, string, error) {
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	if containsArg(args, "-j") {
		f.infoArgs = append(f.infoArgs, append([]string{name}, args...))
		f.infoCalls++
		if len(f.runnerErrs) > 0 {
			err := f.runnerErrs[0]
			f.runnerErrs = f.runnerErrs[1:]
			if err != nil {
				return "", f.infoErr, err
			}
			if f.infoCode != 0 {
				return "", f.infoErr, errors.New("exit status 1")
			}
			return f.info, f.infoErr, nil
		}
		if f.infoCode != 0 {
			return "", f.infoErr, errors.New("exit status 1")
		}
		return f.info, f.infoErr, nil
	}
	f.subArgs = append(f.subArgs, append([]string{name}, args...))
	f.subCalls++
	if f.subCode != 0 {
		return "", f.subErr, errors.New("exit status 1")
	}
	if !f.noFile {
		dir := argAfter(args, "-o")
		dir = filepath.Dir(dir)
		id := videoIDFromURL(args)
		if dir == "" || id == "" {
			return "", "bad args", errors.New("exit status 2")
		}
		lang := argAfter(args, "--sub-langs")
		if err := os.WriteFile(filepath.Join(dir, id+"."+lang+".json3"), []byte(f.payload), 0o600); err != nil {
			return "", err.Error(), err
		}
	}
	return "", "", nil
}

func (f *fakeExec) sleep(_ context.Context, d time.Duration) error {
	f.sleeps = append(f.sleeps, d)
	return nil
}

func (f *fakeExec) clock() time.Time { return f.now }

func containsArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func argAfter(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func videoIDFromURL(args []string) string {
	for _, a := range args {
		if strings.HasPrefix(a, "https://www.youtube.com/watch?v=") {
			return strings.TrimPrefix(a, "https://www.youtube.com/watch?v=")
		}
	}
	return ""
}

const manualInfo = `{
  "title": "Ruby on Rails: The Documentary",
  "subtitles": {"de": [{"ext": "json3"}], "en": [{"ext": "json3"}]},
  "automatic_captions": {"en": [{"ext": "json3"}]}
}`

const json3Body = `{"events":[{"tStartMs":0,"dDurationMs":1000,"segs":[{"utf8":"Hello there,"}]},{"tStartMs":1500,"dDurationMs":1000,"segs":[{"utf8":"general Kenobi."}]}]}`

func newTestFetcher(f *fakeExec, mutate func(*Config)) *Fetcher {
	f.t.Helper()
	f.now = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	cfg := Config{
		YtDlp:    "yt-dlp",
		QuickJS:  "/opt/qjs",
		Langs:    []string{"en"},
		MinGap:   2 * time.Second,
		Backoffs: []time.Duration{8 * time.Second, 20 * time.Second},
		CacheTTL: time.Hour,
		run:      f.run,
		sleep:    f.sleep,
		now:      f.clock,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	return New(cfg)
}

func TestFetchYouTubeGetsTheManualEnglishTrack(t *testing.T) {
	f := &fakeExec{t: t, info: manualInfo, payload: json3Body}
	fet := newTestFetcher(f, nil)

	got := fet.FetchYouTube(context.Background(), "HDKUEXBF3B4")
	if got.State != OK || got.Lang != "en" {
		t.Fatalf("result = %+v, want ok/en", got)
	}
	if got.Text != "[0:00] Hello there, general Kenobi." {
		t.Errorf("text = %q, want paragraphs stamped with their start time", got.Text)
	}
	if f.infoCalls != 1 || f.subCalls != 1 {
		t.Fatalf("calls info=%d sub=%d, want 1/1", f.infoCalls, f.subCalls)
	}
	info := strings.Join(f.infoArgs[0], " ")
	for _, want := range []string{"yt-dlp", "--js-runtimes quickjs:/opt/qjs", "youtube:player_client=web_embedded", "--ignore-no-formats-error", "--skip-download", "-j", "https://www.youtube.com/watch?v=HDKUEXBF3B4"} {
		if !strings.Contains(info, want) {
			t.Errorf("info args %q missing %q", info, want)
		}
	}
	sub := strings.Join(f.subArgs[0], " ")
	for _, want := range []string{"--js-runtimes quickjs:/opt/qjs", "youtube:player_client=web_embedded", "--ignore-no-formats-error", "--skip-download", "--no-simulate", "--sub-langs en", "--sub-format json3", "--write-subs"} {
		if !strings.Contains(sub, want) {
			t.Errorf("subtitle args %q missing %q", sub, want)
		}
	}
	if strings.Contains(sub, "--write-auto-sub") {
		t.Errorf("subtitle args %q asked for auto captions for a manual track", sub)
	}
}

func TestFetchYouTubeFallsBackToAutoCaptions(t *testing.T) {
	const autoOnly = `{"subtitles":{}, "automatic_captions":{"en":[{"ext":"json3"}]}}`
	f := &fakeExec{t: t, info: autoOnly, payload: json3Body}
	fet := newTestFetcher(f, nil)
	got := fet.FetchYouTube(context.Background(), "j0ZZfIz9R1I")
	if got.State != OK || got.Lang != "en" {
		t.Fatalf("result = %+v", got)
	}
	sub := strings.Join(f.subArgs[0], " ")
	if !strings.Contains(sub, "--write-auto-sub") || strings.Contains(sub, "--write-subs") {
		t.Errorf("subtitle args %q, want auto flag only", sub)
	}
}

func TestFetchYouTubeLanguagePreference(t *testing.T) {
	const info = `{"subtitles":{"de":[{}],"en":[{}]}, "automatic_captions":{"fr":[{}]}}`
	f := &fakeExec{t: t, info: info, payload: json3Body}
	fet := newTestFetcher(f, func(c *Config) { c.Langs = []string{"nl", "de"} })
	got := fet.FetchYouTube(context.Background(), "HDKUEXBF3B4")
	if got.State != OK || got.Lang != "de" {
		t.Fatalf("result = %+v, want de chosen by preference", got)
	}
	// A regional variant of a preferred language counts for it.
	const regional = `{"subtitles":{"en-US":[{}]}, "automatic_captions":{}}`
	f2 := &fakeExec{t: t, info: regional, payload: json3Body}
	got = newTestFetcher(f2, nil).FetchYouTube(context.Background(), "wSwBy9v3eOg")
	if got.State != OK || got.Lang != "en-US" {
		t.Errorf("regional pick = %+v, want en-US", got)
	}
}

// plans/07 test 4: four outcomes, never a failure of the save.
func TestFetchYouTubeStates(t *testing.T) {
	t.Run("no caption tracks is unavailable", func(t *testing.T) {
		f := &fakeExec{t: t, info: `{"subtitles":{}, "automatic_captions":{}}`}
		got := newTestFetcher(f, nil).FetchYouTube(context.Background(), "jD3b1s-s9bk")
		if got.State != Unavailable {
			t.Errorf("state = %q (%s), want unavailable", got.State, got.Reason)
		}
		if f.subCalls != 0 {
			t.Errorf("a subtitle was fetched for a video with no tracks")
		}
	})
	t.Run("caption maps omitted by a throttled answer is error", func(t *testing.T) {
		f := &fakeExec{t: t, info: `{"title":"some video"}`}
		got := newTestFetcher(f, nil).FetchYouTube(context.Background(), "HDKUEXBF3B4")
		if got.State != Error || !strings.Contains(got.Reason, "caption maps") {
			t.Errorf("result = %+v, want error for an answer with the maps omitted", got)
		}
		if f.subCalls != 0 {
			t.Errorf("a subtitle was fetched for an answer with no caption maps")
		}
	})
	t.Run("a removed video is unavailable", func(t *testing.T) {
		f := &fakeExec{t: t, infoErr: "ERROR: [youtube] z3pV6FHvcgM: Video unavailable", infoCode: 1}
		got := newTestFetcher(f, nil).FetchYouTube(context.Background(), "z3pV6FHvcgM")
		if got.State != Unavailable {
			t.Errorf("state = %q (%s), want unavailable", got.State, got.Reason)
		}
	})
	t.Run("unexpected failure is error", func(t *testing.T) {
		f := &fakeExec{t: t, infoErr: "ERROR: [youtube] HDKUEXBF3B4: Unable to download webpage: connection reset", infoCode: 1}
		got := newTestFetcher(f, nil).FetchYouTube(context.Background(), "HDKUEXBF3B4")
		if got.State != Error {
			t.Errorf("state = %q, want error", got.State)
		}
	})
	t.Run("missing binary is error", func(t *testing.T) {
		f := &fakeExec{t: t}
		f.runnerErrs = []error{os.ErrNotExist}
		got := newTestFetcher(f, nil).FetchYouTube(context.Background(), "HDKUEXBF3B4")
		if got.State != Error || !strings.Contains(strings.ToLower(got.Reason), "yt-dlp") {
			t.Errorf("result = %+v, want an error naming the missing binary", got)
		}
	})
	t.Run("a subtitle the runner did not write is error", func(t *testing.T) {
		f := &fakeExec{t: t, info: manualInfo, payload: json3Body, noFile: true}
		got := newTestFetcher(f, nil).FetchYouTube(context.Background(), "HDKUEXBF3B4")
		if got.State != Error {
			t.Errorf("state = %q, want error (advertised track came back empty)", got.State)
		}
	})
	t.Run("an unparseable payload is unavailable", func(t *testing.T) {
		f := &fakeExec{t: t, info: manualInfo, payload: "not json at all"}
		got := newTestFetcher(f, nil).FetchYouTube(context.Background(), "HDKUEXBF3B4")
		if got.State != Unavailable {
			t.Errorf("state = %q, want unavailable", got.State)
		}
	})
	t.Run("a huge payload is too_large", func(t *testing.T) {
		big := `{"events":[{"tStartMs":0,"segs":[{"utf8":"` + strings.Repeat("x", MaxPayloadBytes) + `"}]}]}`
		f := &fakeExec{t: t, info: manualInfo, payload: big}
		got := newTestFetcher(f, nil).FetchYouTube(context.Background(), "HDKUEXBF3B4")
		if got.State != TooLarge {
			t.Errorf("state = %q, want too_large", got.State)
		}
	})
	t.Run("a long transcript is capped, still ok", func(t *testing.T) {
		events := make([]map[string]any, 0, 2000)
		for i := 0; i < 2000; i++ {
			events = append(events, map[string]any{"tStartMs": i * 1000, "segs": []map[string]string{{"utf8": fmt.Sprintf("event%d ", i) + strings.Repeat("word ", 200)}}})
		}
		body, _ := json.Marshal(map[string]any{"events": events})
		f := &fakeExec{t: t, info: manualInfo, payload: string(body)}
		got := newTestFetcher(f, nil).FetchYouTube(context.Background(), "HDKUEXBF3B4")
		if got.State != OK {
			t.Fatalf("state = %q, want ok", got.State)
		}
		if len([]rune(got.Text)) > MaxChars {
			t.Errorf("text is %d chars, cap %d", len([]rune(got.Text)), MaxChars)
		}
		if len([]rune(got.Text)) < MaxChars-1 {
			t.Errorf("text is %d chars, want it capped at %d not thrown away", len([]rune(got.Text)), MaxChars)
		}
	})
}

func TestFetchYouTubeRetriesA429WithBackoff(t *testing.T) {
	const autoOnly = `{"subtitles":{}, "automatic_captions":{"en":[{"ext":"json3"}]}}`
	f := &fakeExec{t: t, info: autoOnly, payload: json3Body}
	// first info: 429; second info: success.
	rateLimited := errors.New("exit status 1")
	f.infoErr = "WARNING: Unable to download webpage: HTTP Error 429: Too Many Requests"
	f.runnerErrs = []error{rateLimited, nil}
	fet := newTestFetcher(f, nil)
	got := fet.FetchYouTube(context.Background(), "94TqE7ynYWs")
	if got.State != OK {
		t.Fatalf("result = %+v, want ok after the 429 backoff", got)
	}
	if f.infoCalls != 2 {
		t.Errorf("info calls = %d, want 2 (one retry)", f.infoCalls)
	}
	wantBackoff := []time.Duration{8 * time.Second}
	if len(f.sleeps) != 1 || f.sleeps[0] != wantBackoff[0] {
		t.Errorf("sleeps = %v, want the 8s backoff", f.sleeps)
	}

	// Rate-limited every time: error, after the backoffs are spent.
	f2 := &fakeExec{t: t, info: autoOnly, payload: json3Body, infoErr: "HTTP Error 429: Too Many Requests"}
	f2.runnerErrs = []error{rateLimited, rateLimited, rateLimited}
	got = newTestFetcher(f2, nil).FetchYouTube(context.Background(), "94TqE7ynYWs")
	if got.State != Error || !strings.Contains(got.Reason, "rate") {
		t.Errorf("result = %+v, want a rate-limited error", got)
	}
	want := []time.Duration{8 * time.Second, 20 * time.Second}
	if len(f2.sleeps) != len(want) || f2.sleeps[0] != want[0] || f2.sleeps[1] != want[1] {
		t.Errorf("sleeps = %v, want %v", f2.sleeps, want)
	}
}

func TestFetchYouTubeCachesSuccessesAndSpacesFetches(t *testing.T) {
	const autoOnly = `{"subtitles":{}, "automatic_captions":{"en":[{"ext":"json3"}]}}`
	f := &fakeExec{t: t, info: autoOnly, payload: json3Body}
	fet := newTestFetcher(f, nil)
	first := fet.FetchYouTube(context.Background(), "94TqE7ynYWs")
	if first.State != OK {
		t.Fatalf("first = %+v", first)
	}
	again := fet.FetchYouTube(context.Background(), "94TqE7ynYWs")
	if again.State != OK || again.Text != first.Text {
		t.Errorf("cached result = %+v", again)
	}
	if f.infoCalls != 1 {
		t.Errorf("info calls = %d, want 1 while the cache holds", f.infoCalls)
	}
	// A different video waits the minimum gap before its first call.
	before := len(f.sleeps)
	other := fet.FetchYouTube(context.Background(), "HDKUEXBF3B4")
	if other.State != OK {
		t.Fatalf("other = %+v", other)
	}
	if len(f.sleeps) <= before || f.sleeps[len(f.sleeps)-1] != 2*time.Second {
		t.Errorf("sleeps = %v, want a 2s gap before the second fetch", f.sleeps[before:])
	}
	// Past the TTL the same video is fetched again.
	f.now = f.now.Add(2 * time.Hour)
	_ = fet.FetchYouTube(context.Background(), "94TqE7ynYWs")
	if f.infoCalls != 3 {
		t.Errorf("info calls = %d, want a refetch after the cache expired", f.infoCalls)
	}
}
