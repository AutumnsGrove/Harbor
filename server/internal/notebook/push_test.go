package notebook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type pushed struct {
	Path     string         `json:"path"`
	Title    string         `json:"title"`
	Body     string         `json:"body"`
	Metadata map[string]any `json:"metadata"`
}

// A fake ingest door: records every request and answers with the scripted status per path.
type fakeDoor struct {
	requests []pushed
	auth     []string
	status   map[string]int
	calls    int
}

func (d *fakeDoor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.calls++
	if r.URL.Path != "/api/ingest" || r.Method != http.MethodPost {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	d.auth = append(d.auth, r.Header.Get("Authorization"))
	var p pushed
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	d.requests = append(d.requests, p)
	status := http.StatusOK
	if s, ok := d.status[p.Path]; ok {
		status = s
	} else if s, ok := d.status["*"]; ok {
		status = s
	}
	switch status {
	case http.StatusOK:
		_ = json.NewEncoder(w).Encode(map[string]any{"path": p.Path, "hash": "h", "size": len(p.Body), "result": "created"})
	case http.StatusUnauthorized:
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"unauthorized"}}`))
	case http.StatusConflict:
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":{"code":"conflict","message":"section_changed"}}`))
	default:
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":{"code":"too_large","message":"note_too_large"}}`))
	}
}

func TestPushSendsEveryNote(t *testing.T) {
	door := &fakeDoor{}
	srv := httptest.NewServer(door)
	defer srv.Close()

	notes := Notes(sampleLibrary())
	results, err := Push(context.Background(), srv.Client(), srv.URL, "secret-token", notes)
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	if len(results) != len(notes) {
		t.Fatalf("results = %d, want %d", len(results), len(notes))
	}
	for i, r := range results {
		if r.Failed || r.Result != "created" || r.Path != notes[i].Path {
			t.Errorf("result %d = %+v", i, r)
		}
	}
	if len(door.requests) != len(notes) {
		t.Fatalf("door saw %d requests, want %d", len(door.requests), len(notes))
	}
	// the first request carries the rendered note, its path and its metadata
	if door.requests[0].Path != notes[0].Path || door.requests[0].Title != notes[0].Title ||
		door.requests[0].Body != notes[0].Body || door.requests[0].Metadata["source_app"] != App {
		t.Errorf("first request = %+v", door.requests[0])
	}
	for _, a := range door.auth {
		if a != "Bearer secret-token" {
			t.Errorf("Authorization = %q", a)
		}
	}
}

func TestPushConflictContinuesAndReports(t *testing.T) {
	notes := Notes(sampleLibrary())
	door := &fakeDoor{status: map[string]int{notes[1].Path: http.StatusConflict}}
	srv := httptest.NewServer(door)
	defer srv.Close()

	results, err := Push(context.Background(), srv.Client(), srv.URL, "tok", notes)
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	if !results[1].Failed || !strings.Contains(results[1].Message, "conflict") || !strings.Contains(results[1].Message, "section_changed") {
		t.Errorf("conflict result = %+v", results[1])
	}
	if results[0].Failed || results[2].Failed {
		t.Errorf("a conflict should not stop the run: %+v", results)
	}
}

func TestPushUnauthorizedStopsTheRun(t *testing.T) {
	notes := Notes(sampleLibrary())
	door := &fakeDoor{status: map[string]int{"*": http.StatusUnauthorized}}
	srv := httptest.NewServer(door)
	defer srv.Close()

	results, err := Push(context.Background(), srv.Client(), srv.URL, "tok", notes)
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	if door.calls != 1 {
		t.Errorf("door saw %d requests, want 1 (a 401 stops the run)", door.calls)
	}
	if !results[0].Failed || results[0].Message != "unauthorized (check HARBOR_INGEST_TOKEN)" {
		t.Errorf("first result = %+v", results[0])
	}
	for _, r := range results[1:] {
		if !r.Failed || !strings.HasPrefix(r.Message, "not attempted:") || !strings.Contains(r.Message, "HARBOR_INGEST_TOKEN") {
			t.Errorf("result = %+v, want the rest reported as not attempted", r)
		}
	}
	// the token never reaches a result message
	for _, r := range results {
		if strings.Contains(r.Message, "tok") && !strings.Contains(r.Message, "TOKEN") {
			t.Errorf("a result message carries the token: %q", r.Message)
		}
	}
}

func TestPushTooLargeIsReportedPerItem(t *testing.T) {
	notes := Notes(sampleLibrary())
	door := &fakeDoor{status: map[string]int{notes[0].Path: http.StatusRequestEntityTooLarge}}
	srv := httptest.NewServer(door)
	defer srv.Close()

	results, err := Push(context.Background(), srv.Client(), srv.URL, "tok", notes)
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	if !results[0].Failed || !strings.Contains(results[0].Message, "413") || !strings.Contains(results[0].Message, "too_large") {
		t.Errorf("too-large result = %+v", results[0])
	}
	if results[1].Failed || results[2].Failed {
		t.Errorf("a 413 should not stop the run: %+v", results)
	}
}

// An interrupted run stops and returns the context's error: it is not a batch of per-item failures to
// retry, and no note past the interruption is attempted.
func TestPushCancelledBeforeStart(t *testing.T) {
	notes := Notes(sampleLibrary())
	door := &fakeDoor{}
	srv := httptest.NewServer(door)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	results, err := Push(ctx, srv.Client(), srv.URL, "tok", notes)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if door.calls != 0 {
		t.Errorf("door saw %d requests, want none", door.calls)
	}
	if len(results) != 0 {
		t.Errorf("results = %+v, want nothing reported as failed", results)
	}
}

// cancelOnClose interrupts the context the moment the first response body is closed, so the run stops
// between notes: after one note has landed and before the next is attempted.
type cancelOnClose struct {
	io.ReadCloser
	cancel func()
}

func (c cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

type cancelAfterFirstResponse struct {
	next   http.RoundTripper
	cancel context.CancelFunc
	calls  int
}

func (t *cancelAfterFirstResponse) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(r)
	if err != nil || t.calls > 0 {
		return resp, err
	}
	t.calls++
	resp.Body = cancelOnClose{resp.Body, t.cancel}
	return resp, nil
}

func TestPushInterruptedBetweenNotes(t *testing.T) {
	notes := Notes(sampleLibrary())
	door := &fakeDoor{}
	srv := httptest.NewServer(door)
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := &http.Client{Transport: &cancelAfterFirstResponse{next: srv.Client().Transport, cancel: cancel}}

	results, err := Push(ctx, client, srv.URL, "tok", notes)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(results) != 1 || results[0].Failed || results[0].Path != notes[0].Path {
		t.Errorf("results = %+v, want just the note that landed", results)
	}
	if door.calls != 1 {
		t.Errorf("door saw %d requests, want 1", door.calls)
	}
}

func TestPushInterruptedDuringRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel() // Ctrl-C while the request is in flight; the answer never comes
		<-release
	}))
	defer srv.Close()

	results, err := Push(ctx, srv.Client(), srv.URL, "tok", Notes(sampleLibrary()))
	close(release) // let the handler return so the test server can shut down
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(results) != 0 {
		t.Errorf("results = %+v, want the interrupted note reported as neither landed nor failed", results)
	}
}

// cancelOnRead cancels the context as the answer's body is first read: after client.Do has returned the
// headers, so cancellation can only land inside io.ReadAll.
type cancelOnRead struct {
	io.ReadCloser
	once   *sync.Once
	cancel context.CancelFunc
}

func (c *cancelOnRead) Read(p []byte) (int, error) {
	c.once.Do(c.cancel)
	return c.ReadCloser.Read(p)
}

type cancelOnReadTransport struct {
	next   http.RoundTripper
	once   sync.Once
	cancel context.CancelFunc
}

func (t *cancelOnReadTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(r)
	if err != nil {
		return resp, err
	}
	resp.Body = &cancelOnRead{ReadCloser: resp.Body, once: &t.once, cancel: t.cancel}
	return resp, nil
}

// A cancel that lands after the headers arrived, while the answer's body is still being read, is the
// interruption too: not a one-item failure to report and then carry on.
func TestPushInterruptedWhileReadingTheAnswer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":"cre`))
		w.(http.Flusher).Flush()
		<-release // the answer never finishes on its own
	}))
	defer srv.Close()
	client := &http.Client{Transport: &cancelOnReadTransport{next: srv.Client().Transport, cancel: cancel}}

	results, err := Push(ctx, client, srv.URL, "tok", Notes(sampleLibrary()))
	close(release)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(results) != 0 {
		t.Errorf("results = %+v, want the interrupted note reported as neither landed nor failed", results)
	}
}

func TestPushBadConfig(t *testing.T) {
	notes := Notes(sampleLibrary())
	if _, err := Push(context.Background(), nil, "http://127.0.0.1:1", "  ", notes); err == nil ||
		!strings.Contains(err.Error(), "HARBOR_INGEST_TOKEN") {
		t.Errorf("missing token error = %v", err)
	}
	for _, bad := range []string{"ftp://x", "not a url", "http://"} {
		if _, err := Push(context.Background(), nil, bad, "tok", notes); err == nil {
			t.Errorf("base URL %q was accepted", bad)
		}
	}
}

func TestIngestEndpoint(t *testing.T) {
	cases := map[string]string{
		"":                                 "http://127.0.0.1:8902/api/ingest",
		"http://127.0.0.1:8902":            "http://127.0.0.1:8902/api/ingest",
		"http://127.0.0.1:8902/":           "http://127.0.0.1:8902/api/ingest",
		"http://127.0.0.1:8902/api/ingest": "http://127.0.0.1:8902/api/ingest",
		"https://lepotato.taild95077.ts.net:8902": "https://lepotato.taild95077.ts.net:8902/api/ingest",
	}
	for in, want := range cases {
		got, err := ingestEndpoint(in)
		if err != nil || got != want {
			t.Errorf("ingestEndpoint(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}
