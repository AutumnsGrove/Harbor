package glimmer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The contract these tests pin is Glimmer's docs/API.md: the bearer credential
// on every call, POST /documents idempotent on the text, narrate returning a
// job, the timeline's word arrays, and audio streamed with ranges.

const testToken = "harbor-test-token-not-a-secret"

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := New(Config{BaseURL: server.URL, Token: testToken})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return client
}

func TestNewRefusesBadConfiguration(t *testing.T) {
	for name, cfg := range map[string]Config{
		"no address":    {Token: testToken},
		"no token":      {BaseURL: "https://glimmer.example"},
		"not a URL":     {BaseURL: "lepotato", Token: testToken},
		"wrong scheme":  {BaseURL: "ftp://glimmer.example", Token: testToken},
		"with password": {BaseURL: "https://u:p@glimmer.example", Token: testToken},
	} {
		if _, err := New(cfg); err == nil {
			t.Errorf("%s: New() error = nil, want a rejection", name)
		}
	}
}

func TestEnsureDocumentPostsTextWithTheBearer(t *testing.T) {
	var gotAuth, gotMethod, gotPath, gotContentType string
	var gotBody map[string]string
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotMethod, gotPath, gotContentType = r.Method, r.URL.Path, r.Header.Get("Content-Type")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"doc-1","text":"the reader text","chunks":3}`))
	})

	doc, err := client.EnsureDocument(context.Background(), "the reader text", "A Title")
	if err != nil {
		t.Fatalf("EnsureDocument() error = %v", err)
	}
	if doc.ID != "doc-1" || doc.Text != "the reader text" || doc.Chunks != 3 {
		t.Errorf("doc = %+v", doc)
	}
	if gotAuth != "Bearer "+testToken {
		t.Errorf("Authorization = %q, want the configured bearer", gotAuth)
	}
	if gotMethod != http.MethodPost || gotPath != "/api/v1/documents" {
		t.Errorf("request = %s %s, want POST /api/v1/documents", gotMethod, gotPath)
	}
	if gotContentType != "application/json" {
		t.Errorf("Content-Type = %q", gotContentType)
	}
	if gotBody["text"] != "the reader text" || gotBody["title"] != "A Title" {
		t.Errorf("body = %v", gotBody)
	}
}

func TestEnsureDocumentTreatsAnExistingDocumentAsSuccess(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"doc-1"}`))
	})
	doc, err := client.EnsureDocument(context.Background(), "same text", "Title")
	if err != nil || doc.ID != "doc-1" {
		t.Fatalf("EnsureDocument() = %+v, %v; want doc-1, nil", doc, err)
	}
}

func TestTimelineDecodesWordsAndAudio(t *testing.T) {
	var gotPath, gotQuery string
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		_, _ = w.Write([]byte(`{
			"chapter":{"idx":0,"title":"","level":1,"start":0,"end":70},
			"model":"kokoro-82m","voice":"af_heart","chunks":3,"narrated":3,"first_chunk":0,
			"ready":true,"duration_ms":2600,"audio":"/audio/assembly/deadbeef","audio_bytes":71,
			"parts":[],"words":[[0,3,0,200,0,0],[4,8,200,400,0,1]]
		}`))
	})

	tl, err := client.Timeline(context.Background(), "doc-1")
	if err != nil {
		t.Fatalf("Timeline() error = %v", err)
	}
	if gotPath != "/api/v1/documents/doc-1/timeline" || gotQuery != "chapter=0" {
		t.Errorf("request = %s?%s, want chapter 0 of doc-1", gotPath, gotQuery)
	}
	if !tl.Ready || tl.Audio != "/audio/assembly/deadbeef" || tl.DurationMS != 2600 {
		t.Errorf("timeline = %+v", tl)
	}
	if len(tl.Words) != 2 || tl.Words[0] != [6]int{0, 3, 0, 200, 0, 0} || tl.Words[1][1] != 8 {
		t.Errorf("words = %v", tl.Words)
	}
}

func TestNarrateAndJob(t *testing.T) {
	var paths []string
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/api/v1/documents/doc-1/narrate":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"job":{"id":"job-1","document":"doc-1","state":"queued","done":0,"total":3},"created":true}`))
		case "/api/v1/jobs/job-1":
			_, _ = w.Write([]byte(`{"id":"job-1","document":"doc-1","state":"done","done":3,"total":3,"last_error":""}`))
		default:
			http.NotFound(w, r)
		}
	})

	job, err := client.Narrate(context.Background(), "doc-1")
	if err != nil || job.ID != "job-1" || job.State != "queued" {
		t.Fatalf("Narrate() = %+v, %v", job, err)
	}
	done, err := client.Job(context.Background(), "job-1")
	if err != nil || done.State != "done" || done.Done != 3 {
		t.Fatalf("Job() = %+v, %v", done, err)
	}
	if strings.Join(paths, ",") != "POST /api/v1/documents/doc-1/narrate,GET /api/v1/jobs/job-1" {
		t.Errorf("requests = %v", paths)
	}
}

func TestAnErrorNeverContainsTheToken(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"that bearer token is not accepted"}`))
	})
	for _, call := range []func() error{
		func() error { _, err := client.EnsureDocument(context.Background(), "text", "title"); return err },
		func() error { _, err := client.Timeline(context.Background(), "doc-1"); return err },
		func() error { _, err := client.Narrate(context.Background(), "doc-1"); return err },
		func() error { _, err := client.Job(context.Background(), "job-1"); return err },
	} {
		err := call()
		if err == nil {
			t.Fatal("call succeeded, want an error")
		}
		if strings.Contains(err.Error(), testToken) {
			t.Errorf("error leaked the token: %v", err)
		}
		if !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "not accepted") {
			t.Errorf("error = %q, want the status and Glimmer's message", err)
		}
	}
}

func TestOpenAudioForwardsTheRangeAndRefusesOtherPaths(t *testing.T) {
	var gotAuth, gotRange, gotPath string
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotRange = r.Header.Get("Range")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Range", "bytes 19-30/71")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("[The curb was "))
	})

	resp, err := client.OpenAudio(context.Background(), "/audio/assembly/deadbeef", "bytes=19-30")
	if err != nil {
		t.Fatalf("OpenAudio() error = %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		t.Errorf("status = %d, want 206", resp.StatusCode)
	}
	if gotAuth != "Bearer "+testToken || gotRange != "bytes=19-30" || gotPath != "/audio/assembly/deadbeef" {
		t.Errorf("upstream request: auth=%q range=%q path=%q", gotAuth, gotRange, gotPath)
	}

	for _, path := range []string{"", "/api/v1/documents", "https://elsewhere.example/audio/x", "/audio/../api/v1/documents", "/audio/x?y=1", "//evil/audio/x"} {
		if _, err := client.OpenAudio(context.Background(), path, ""); err == nil {
			t.Errorf("OpenAudio(%q) error = nil, want a refusal", path)
		}
	}
}

func TestRedirectsAreNotFollowedWithTheToken(t *testing.T) {
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the client followed a redirect to %s with the token", r.URL)
		w.WriteHeader(http.StatusOK)
	}))
	defer destination.Close()
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL+"/api/v1/documents", http.StatusFound)
	})

	_, err := client.Timeline(context.Background(), "doc-1")
	if err == nil {
		t.Fatal("Timeline() followed a redirect, want an error")
	}
}
