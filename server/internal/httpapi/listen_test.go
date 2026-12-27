package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/glimmer"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
	"github.com/google/uuid"
)

// fakeGlimmer is the smallest Glimmer that speaks the parts of its API Harbor
// uses. It checks the bearer on every request, so a missing credential fails
// the test instead of passing silently.
type fakeGlimmer struct {
	t   *testing.T
	mu  sync.Mutex
	doc struct {
		ID   string
		Text string
	}

	ready    bool
	parted   bool
	jobID    string
	jobDoc   string
	jobState string
	jobDone  int
	jobTotal int
	lastErr  string

	ensureCalls   int
	timelineCalls int
	narrateCalls  int
	jobCalls      int
	audioCalls    int
	lastRange     string
	authOK        bool
	failWith      int
	audioDelay    time.Duration
}

const fakeAudio = "abcdefghijklmnopqrstuvwxyz0123456789"

func (f *fakeGlimmer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer harbor-test-token-not-a-secret" {
		f.authOK = false
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "that bearer token is not accepted"})
		return
	}
	f.authOK = true
	if f.failWith != 0 {
		writeJSON(w, f.failWith, map[string]string{"error": "engine detail that must not reach the browser"})
		return
	}

	switch {
	case r.URL.Path == "/api/v1/documents" && r.Method == http.MethodPost:
		f.ensureCalls++
		var in struct {
			Title string `json:"title"`
			Text  string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			f.t.Errorf("glimmer: bad document body: %v", err)
		}
		if f.doc.ID == "" || f.doc.Text != in.Text {
			f.doc.ID, f.doc.Text = "doc-1", in.Text
		}
		status := http.StatusOK
		if f.ensureCalls == 1 {
			status = http.StatusCreated
		}
		writeJSON(w, status, map[string]any{"id": f.doc.ID, "text": f.doc.Text, "chunks": len(f.words())})

	case strings.HasPrefix(r.URL.Path, "/api/v1/documents/") && strings.HasSuffix(r.URL.Path, "/timeline"):
		f.timelineCalls++
		words := f.words()
		audio := any(nil)
		parts := []map[string]any{}
		duration := 0
		if f.ready {
			if f.parted {
				parts = []map[string]any{
					{"audio": "/audio/rendition/p0", "bytes": len(fakeAudio), "duration_ms": 400},
					{"audio": "/audio/rendition/p1", "bytes": len(fakeAudio), "duration_ms": 600},
				}
				audio = parts[0]["audio"]
				duration = 1000
			} else {
				audio = "/audio/assembly/aud-1"
				duration = len(words) * 100
			}
		}
		narrated := 0
		if f.ready {
			narrated = 1
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"chapter":     map[string]any{"idx": 0, "title": "", "level": 1, "start": 0, "end": len(f.doc.Text)},
			"model":       "kokoro-82m",
			"voice":       "af_heart",
			"chunks":      1,
			"narrated":    narrated,
			"first_chunk": 0,
			"ready":       f.ready,
			"duration_ms": duration,
			"audio":       audio,
			"audio_bytes": len(fakeAudio),
			"parts":       parts,
			"words":       words,
		})

	case strings.HasPrefix(r.URL.Path, "/api/v1/documents/") && strings.HasSuffix(r.URL.Path, "/narrate"):
		f.narrateCalls++
		writeJSON(w, http.StatusAccepted, map[string]any{
			"job":     f.jobJSON(f.jobID, f.jobDoc),
			"created": true,
		})

	case strings.HasPrefix(r.URL.Path, "/api/v1/jobs/"):
		f.jobCalls++
		id := strings.TrimPrefix(r.URL.Path, "/api/v1/jobs/")
		doc := f.jobDoc
		if id == "someone-elses-job" {
			doc = "another-doc"
		}
		writeJSON(w, http.StatusOK, f.jobJSON(id, doc))

	case strings.HasPrefix(r.URL.Path, "/audio/"):
		f.audioCalls++
		f.lastRange = r.Header.Get("Range")
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Cache-Control", "private, immutable")
		if f.lastRange != "" {
			first, last, ok := parseByteRange(f.lastRange, len(fakeAudio))
			if !ok {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(fakeAudio)))
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", first, last, len(fakeAudio)))
			w.Header().Set("Content-Length", fmt.Sprint(last-first+1))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte(fakeAudio[first : last+1]))
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(fakeAudio)))
		w.WriteHeader(http.StatusOK)
		if f.audioDelay > 0 {
			half := len(fakeAudio) / 2
			_, _ = w.Write([]byte(fakeAudio[:half]))
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			time.Sleep(f.audioDelay)
			_, _ = w.Write([]byte(fakeAudio[half:]))
			return
		}
		_, _ = w.Write([]byte(fakeAudio))

	default:
		http.NotFound(w, r)
	}
}

func (f *fakeGlimmer) jobJSON(id, doc string) map[string]any {
	return map[string]any{
		"id": id, "document": doc, "state": f.jobState,
		"done": f.jobDone, "total": f.jobTotal, "last_error": f.lastErr,
	}
}

// words computes Glimmer's word array from the stored text: UTF-8 byte
// offsets, 100 ms per word, in order.
func (f *fakeGlimmer) words() [][6]int {
	text := f.doc.Text
	var out [][6]int
	at := 0
	index := 0
	for i := 0; i < len(text); {
		if text[i] == ' ' {
			i++
			continue
		}
		start := i
		for i < len(text) && text[i] != ' ' {
			i++
		}
		out = append(out, [6]int{start, i, at, at + 100, 0, index})
		at += 100
		index++
	}
	return out
}

func parseByteRange(header string, size int) (int, int, bool) {
	spec, ok := strings.CutPrefix(header, "bytes=")
	if !ok {
		return 0, 0, false
	}
	startText, endText, found := strings.Cut(spec, "-")
	if !found {
		return 0, 0, false
	}
	var first, last int
	if _, err := fmt.Sscanf(startText, "%d", &first); err != nil {
		return 0, 0, false
	}
	if endText == "" {
		last = size - 1
	} else if _, err := fmt.Sscanf(endText, "%d", &last); err != nil {
		return 0, 0, false
	}
	if first < 0 || last < first || last >= size {
		return 0, 0, false
	}
	return first, last, true
}

// listenHandler builds the full HTTP stack with a real store and a fake Glimmer.
func listenHandler(t *testing.T, fake *fakeGlimmer) (http.Handler, *store.Store) {
	t.Helper()
	cfg := testConfig(t)
	library, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = library.Close() })

	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	client, err := glimmer.New(glimmer.Config{BaseURL: server.URL, Token: "harbor-test-token-not-a-secret"})
	if err != nil {
		t.Fatalf("glimmer.New: %v", err)
	}
	h := New(cfg, slog.New(slog.DiscardHandler), testAssets(), WithStore(library), WithGlimmer(client)).Handler()
	return h, library
}

func newFakeGlimmer(t *testing.T) *fakeGlimmer {
	t.Helper()
	return &fakeGlimmer{t: t, jobID: "job-1", jobDoc: "doc-1", jobState: "queued", jobTotal: 3}
}

// listenMD has a multi-byte word so byte offsets and code-point offsets differ.
const listenMD = `# Café notes

At dawn the keeper walks the pier. Café lights glow.

By noon the gulls sit on the railings.
`

func TestListenIsOffWithoutAGlimmerService(t *testing.T) {
	h, library := itemsHandler(t)
	itemID, _ := articleItem(t, h, library, articleMD)

	rec := itemsRequest(h, http.MethodGet, "/api/items/"+itemID+"/reader", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET reader = %d", rec.Code)
	}
	var body readerBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Listen {
		t.Error("reader says listen is available without a Glimmer service")
	}

	if rec := itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/listen", nil); rec.Code != http.StatusNotFound {
		t.Errorf("POST listen without Glimmer = %d, want 404", rec.Code)
	}
	if rec := itemsRequest(h, http.MethodGet, "/api/items/"+itemID+"/listen/audio", nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET listen audio without Glimmer = %d, want 404", rec.Code)
	}
}

func TestReaderOffersListenAndTheStartQueuesNarration(t *testing.T) {
	fake := newFakeGlimmer(t)
	h, library := listenHandler(t, fake)
	itemID, text := articleItem(t, h, library, listenMD)

	rec := itemsRequest(h, http.MethodGet, "/api/items/"+itemID+"/reader", nil)
	var reader readerBody
	if err := json.Unmarshal(rec.Body.Bytes(), &reader); err != nil {
		t.Fatal(err)
	}
	if !reader.Listen {
		t.Fatal("reader says listen is unavailable with Glimmer configured")
	}
	if reader.Text != text {
		t.Fatalf("reader text = %q, want %q", reader.Text, text)
	}

	start := itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/listen", nil)
	if start.Code != http.StatusAccepted {
		t.Fatalf("POST listen = %d (%s), want 202", start.Code, start.Body.String())
	}
	waiting := decode(t, start)
	if waiting["state"] != "waiting" || waiting["job"] != "job-1" {
		t.Fatalf("start = %v, want waiting on job-1", waiting)
	}
	if fake.ensureCalls != 1 || fake.narrateCalls != 1 {
		t.Errorf("glimmer calls: ensure=%d narrate=%d, want 1 and 1", fake.ensureCalls, fake.narrateCalls)
	}
	if !fake.authOK {
		t.Error("glimmer did not see the bearer token")
	}

	// The link row remembers the document and the text it was made from.
	link, err := library.GlimmerLinkForItem(t.Context(), itemID)
	if err != nil {
		t.Fatalf("GlimmerLinkForItem: %v", err)
	}
	if link.DocID != "doc-1" || link.TextHash != reader.Hash {
		t.Errorf("link = %+v, want doc-1 at hash %q", link, reader.Hash)
	}
}

func TestPollingFinishesWithWordsInCodePointsAndPlayableAudio(t *testing.T) {
	fake := newFakeGlimmer(t)
	h, library := listenHandler(t, fake)
	itemID, text := articleItem(t, h, library, listenMD)

	if rec := itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/listen", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("POST listen = %d", rec.Code)
	}

	// Still running: a waiting answer with progress.
	fake.jobState, fake.jobDone = "running", 1
	poll := itemsRequest(h, http.MethodGet, "/api/items/"+itemID+"/listen/job-1", nil)
	if poll.Code != http.StatusOK {
		t.Fatalf("poll = %d (%s)", poll.Code, poll.Body.String())
	}
	if body := decode(t, poll); body["state"] != "waiting" || body["done"] != float64(1) {
		t.Errorf("poll while running = %v", body)
	}

	// Done: the ready timeline, with offsets converted from bytes to code points.
	fake.jobState, fake.jobDone, fake.ready = "done", 3, true
	poll = itemsRequest(h, http.MethodGet, "/api/items/"+itemID+"/listen/job-1", nil)
	if poll.Code != http.StatusOK {
		t.Fatalf("poll done = %d (%s)", poll.Code, poll.Body.String())
	}
	var ready struct {
		State      string `json:"state"`
		DurationMS int    `json:"duration_ms"`
		Parts      []struct {
			Audio      string `json:"audio"`
			DurationMS int    `json:"duration_ms"`
		} `json:"parts"`
		Words [][4]int `json:"words"`
	}
	if err := json.Unmarshal(poll.Body.Bytes(), &ready); err != nil {
		t.Fatalf("ready body: %v", err)
	}
	if ready.State != "ready" || len(ready.Parts) != 1 || ready.DurationMS == 0 {
		t.Fatalf("ready = %+v", ready)
	}
	if len(ready.Words) == 0 {
		t.Fatal("ready timeline has no words")
	}
	// The first word is "Café": 4 code points, 5 bytes. The conversion must
	// index the reader's string by code points, not bytes.
	if ready.Words[0][0] != 0 || ready.Words[0][1] != 4 {
		t.Errorf("first word offsets = %v, want [0 4] for Café", ready.Words[0][:2])
	}
	for i, word := range ready.Words {
		if word[1] <= word[0] || word[3] < word[2] {
			t.Errorf("word %d = %v, want a forward span", i, word)
			break
		}
		if i > 0 && word[0] < ready.Words[i-1][0] {
			t.Errorf("words out of order at %d: %v after %v", i, word, ready.Words[i-1])
			break
		}
	}
	// Every word's slice of the reader text has to be the word Glimmer timed.
	runes := []rune(text)
	for _, word := range ready.Words {
		piece := strings.TrimSpace(string(runes[word[0]:word[1]]))
		if piece == "" {
			t.Errorf("word %v indexes an empty slice of the reader text", word)
		}
	}
	if !strings.Contains(text, string(runes[ready.Words[0][0]:ready.Words[0][1]])) {
		t.Errorf("first word is not in the reader text")
	}

	// The audio URL is Harbor's own, and a range request reaches Glimmer with
	// the same credentials and returns the slice.
	audio := request(h, http.MethodGet, ready.Parts[0].Audio, map[string]string{
		identityHeader: "autumn@grove.place",
		"Range":        "bytes=4-9",
	})
	if audio.Code != http.StatusPartialContent {
		t.Fatalf("range audio = %d (%s), want 206", audio.Code, audio.Body.String())
	}
	if audio.Body.String() != fakeAudio[4:10] {
		t.Errorf("audio body = %q, want %q", audio.Body.String(), fakeAudio[4:10])
	}
	if got := audio.Header().Get("Content-Range"); got != fmt.Sprintf("bytes 4-9/%d", len(fakeAudio)) {
		t.Errorf("Content-Range = %q", got)
	}
	if got := audio.Header().Get("Content-Type"); got != "audio/mpeg" {
		t.Errorf("Content-Type = %q, want audio/mpeg", got)
	}
	if got := audio.Header().Get("Accept-Ranges"); got != "bytes" {
		t.Errorf("Accept-Ranges = %q, want bytes", got)
	}
	if fake.lastRange != "bytes=4-9" {
		t.Errorf("glimmer saw Range %q", fake.lastRange)
	}
	if strings.Contains(ready.Parts[0].Audio, "doc-1") || strings.Contains(ready.Parts[0].Audio, "/audio/") {
		t.Errorf("audio URL %q leaks Glimmer's naming", ready.Parts[0].Audio)
	}

	// A job that belongs to another document is not this item's job.
	if rec := itemsRequest(h, http.MethodGet, "/api/items/"+itemID+"/listen/someone-elses-job", nil); rec.Code != http.StatusNotFound {
		t.Errorf("poll for another document's job = %d, want 404", rec.Code)
	}
}

func TestAFinishedNarrationStartsWithoutAskingAgain(t *testing.T) {
	fake := newFakeGlimmer(t)
	fake.ready = true
	h, library := listenHandler(t, fake)
	itemID, _ := articleItem(t, h, library, listenMD)

	start := itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/listen", nil)
	if start.Code != http.StatusOK {
		t.Fatalf("POST listen on a ready doc = %d (%s), want 200", start.Code, start.Body.String())
	}
	if body := decode(t, start); body["state"] != "ready" {
		t.Errorf("start = %v, want ready", body)
	}
	if fake.narrateCalls != 0 {
		t.Errorf("narrate was called %d times for an already-recorded article", fake.narrateCalls)
	}
}

func TestAPartedChapterComesBackAsPlayableParts(t *testing.T) {
	fake := newFakeGlimmer(t)
	fake.ready, fake.parted = true, true
	h, library := listenHandler(t, fake)
	itemID, _ := articleItem(t, h, library, listenMD)

	start := itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/listen", nil)
	if start.Code != http.StatusOK {
		t.Fatalf("POST listen = %d (%s)", start.Code, start.Body.String())
	}
	var ready struct {
		Parts []struct {
			Audio      string `json:"audio"`
			DurationMS int    `json:"duration_ms"`
		} `json:"parts"`
	}
	if err := json.Unmarshal(start.Body.Bytes(), &ready); err != nil {
		t.Fatal(err)
	}
	if len(ready.Parts) != 2 || ready.Parts[0].DurationMS != 400 || ready.Parts[1].DurationMS != 600 {
		t.Fatalf("parts = %+v, want two parts of 400 and 600 ms", ready.Parts)
	}
	if ready.Parts[0].Audio == ready.Parts[1].Audio {
		t.Error("both parts have the same URL")
	}
	// Each part's URL plays that part's audio.
	for _, part := range ready.Parts {
		rec := request(h, http.MethodGet, part.Audio, map[string]string{identityHeader: "autumn@grove.place"})
		if rec.Code != http.StatusOK || rec.Body.String() != fakeAudio {
			t.Errorf("GET %s = %d, want the audio bytes", part.Audio, rec.Code)
		}
	}
}

func TestAFailedNarrationSaysSoWithoutLeakingTheDetail(t *testing.T) {
	fake := newFakeGlimmer(t)
	fake.jobState, fake.lastErr = "failed", "openrouter returned 402: no credits left"
	h, library := listenHandler(t, fake)
	itemID, _ := articleItem(t, h, library, listenMD)

	if rec := itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/listen", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("POST listen = %d", rec.Code)
	}
	poll := itemsRequest(h, http.MethodGet, "/api/items/"+itemID+"/listen/job-1", nil)
	if poll.Code != http.StatusOK {
		t.Fatalf("poll = %d", poll.Code)
	}
	body := decode(t, poll)
	if body["state"] != "failed" || body["message"] != listenFailed {
		t.Errorf("failed poll = %v, want the host sentence", body)
	}
	if strings.Contains(poll.Body.String(), "openrouter") || strings.Contains(poll.Body.String(), "402") {
		t.Errorf("poll leaked the provider's detail: %s", poll.Body.String())
	}
}

func TestLongAudioIsNotCutByTheServersWriteTimeout(t *testing.T) {
	// The server's WriteTimeout is an absolute deadline for the whole response.
	// A file streamed beyond it must still arrive whole, because the listen
	// route clears its own deadline before copying.
	fake := newFakeGlimmer(t)
	fake.ready = true
	fake.audioDelay = 150 * time.Millisecond
	h, library := listenHandler(t, fake)
	itemID, _ := articleItem(t, h, library, listenMD)

	start := itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/listen", nil)
	if start.Code != http.StatusOK {
		t.Fatalf("POST listen = %d (%s)", start.Code, start.Body.String())
	}
	var ready struct {
		Parts []struct {
			Audio string `json:"audio"`
		} `json:"parts"`
	}
	if err := json.Unmarshal(start.Body.Bytes(), &ready); err != nil {
		t.Fatal(err)
	}
	if len(ready.Parts) == 0 {
		t.Fatal("no audio part in the ready timeline")
	}

	server := httptest.NewUnstartedServer(h)
	server.Config.WriteTimeout = 80 * time.Millisecond
	server.Start()
	defer server.Close()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+ready.Parts[0].Audio, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(identityHeader, "autumn@grove.place")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("audio request: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the streamed audio: %v", err)
	}
	if resp.StatusCode != http.StatusOK || string(body) != fakeAudio {
		t.Errorf("streamed audio = %d, %q; want 200 and the whole file", resp.StatusCode, body)
	}
}

func TestAnUpstreamFailureAnswersWithAHostSentence(t *testing.T) {
	fake := newFakeGlimmer(t)
	fake.failWith = http.StatusInternalServerError
	h, library := listenHandler(t, fake)
	itemID, _ := articleItem(t, h, library, listenMD)

	rec := itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/listen", nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("POST listen with Glimmer down = %d, want 502", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "engine detail") {
		t.Errorf("upstream detail reached the browser: %s", rec.Body.String())
	}
}

func TestAudioNeedsAStartedNarrationAndTheSameText(t *testing.T) {
	fake := newFakeGlimmer(t)
	h, library := listenHandler(t, fake)
	itemID, _ := articleItem(t, h, library, listenMD)

	rec := itemsRequest(h, http.MethodGet, "/api/items/"+itemID+"/listen/audio?src=%2Faudio%2Fassembly%2Faud-1", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("audio before listening = %d, want 404", rec.Code)
	}

	// A link from an older extraction does not serve audio for text the reader
	// no longer shows.
	if err := library.SaveGlimmerLink(t.Context(), itemID, "doc-1", "an-older-hash", time.Now().UTC()); err != nil {
		t.Fatalf("SaveGlimmerLink: %v", err)
	}
	rec = itemsRequest(h, http.MethodGet, "/api/items/"+itemID+"/listen/audio?src=%2Faudio%2Fassembly%2Faud-1", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("audio after the text changed = %d, want 404", rec.Code)
	}
}

func TestAnUnreadablePieceCannotListen(t *testing.T) {
	fake := newFakeGlimmer(t)
	h, _ := listenHandler(t, fake)
	saved := saveItem(t, h, map[string]any{"url": "https://example.com/note/" + uuid.NewString()})
	// A piece with no extracted reader text cannot be narrated.
	rec := itemsRequest(h, http.MethodPost, "/api/items/"+saved.Item.ID+"/listen", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST listen on a piece with no reader text = %d, want 409", rec.Code)
	}
	if body := decode(t, rec); body["error"] != listenNoText {
		t.Errorf("error = %v, want %q", body["error"], listenNoText)
	}
}

func TestWordOffsetsInRunes(t *testing.T) {
	// "Café ok": bytes C(0) a(1) f(2) é(3-4) space(5) o(6) k(7).
	text := "Café ok"
	words := [][6]int{
		{6, 8, 200, 400, 0, 1},
		{0, 5, 0, 200, 0, 0},
	}
	got, err := wordOffsetsInRunes(text, words)
	if err != nil {
		t.Fatalf("wordOffsetsInRunes: %v", err)
	}
	want := [][4]int{{0, 4, 0, 200}, {5, 7, 200, 400}}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("word %d = %v, want %v", i, got[i], want[i])
		}
	}

	if _, err := wordOffsetsInRunes(text, [][6]int{{4, 6, 0, 100, 0, 0}}); err == nil {
		t.Error("a byte offset inside a multi-byte character was accepted")
	}
	if _, err := wordOffsetsInRunes(text, [][6]int{{0, 99, 0, 100, 0, 0}}); err == nil {
		t.Error("an offset past the end of the text was accepted")
	}
	if _, err := wordOffsetsInRunes(text, [][6]int{{-1, 2, 0, 100, 0, 0}}); err == nil {
		t.Error("a negative offset was accepted")
	}
}
