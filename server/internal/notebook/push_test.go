package notebook

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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
	for _, r := range results {
		if !r.Failed || !strings.Contains(r.Message, "HARBOR_INGEST_TOKEN") {
			t.Errorf("result = %+v", r)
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
