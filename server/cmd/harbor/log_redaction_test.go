package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/build"
	"github.com/AutumnsGrove/Harbor/server/internal/enrich"
	"github.com/AutumnsGrove/Harbor/server/internal/fetch"
	"github.com/AutumnsGrove/Harbor/server/internal/httpapi"
	"github.com/AutumnsGrove/Harbor/server/internal/logsafe"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
	"github.com/AutumnsGrove/Harbor/web"
)

// A seeded value that no real log line should ever contain. Every title, URL,
// note and configured token in this test carries it, so one scan catches any of
// them reaching the encoder.
const redactionSeed = "9f2a"

// failingFetcher stands in for a page that answered 503: its error text carries
// the item's URL, which is exactly the leak the handler has to scrub.
type failingFetcher struct{ err error }

func (f failingFetcher) Fetch(context.Context, string) (*enrich.FetchedPage, error) {
	return nil, f.err
}

// plans/12's log-redaction test: drive the real HTTP surface and the enrichment
// failure path with seeded content and credentials, through the same logger
// serve builds, and scan the JSON encoder's output. Every line must parse, the
// request log must still carry its request id, and no seed may survive.
func TestLogsCarryRequestIDsAndNoSeededContent(t *testing.T) {
	title := "PRIVATE-TITLE-" + redactionSeed
	url := "https://private-" + redactionSeed + ".example/story"
	note := "PRIVATE-NOTE-" + redactionSeed

	cfg := build.Config{
		Deployment:       build.DeploymentDev,
		Port:             8080,
		DataDir:          t.TempDir(),
		UpdateDir:        t.TempDir(),
		AllowedLogin:     "autumn@grove.place",
		AllowedHosts:     []string{"localhost", "127.0.0.1", "[::1]"},
		WorkerToken:      "potato-" + redactionSeed,
		OpenRouterAPIKey: "sk-or-" + redactionSeed,
		TavilyAPIKey:     "tvly-" + redactionSeed,
		GlimmerToken:     "glimmer-" + redactionSeed,
	}
	var logged bytes.Buffer
	log := logsafe.New(&logged, slog.LevelDebug, cfg.Secrets()...)

	library, err := store.OpenWith(cfg.DataDir, log)
	if err != nil {
		t.Fatalf("store.OpenWith: %v", err)
	}
	t.Cleanup(func() { _ = library.Close() })

	item, err := library.CreateItem(context.Background(), store.ItemInput{
		ID:      "itm_redaction",
		URL:     &url,
		Title:   title,
		Note:    note,
		Summary: "PRIVATE-SUMMARY-" + redactionSeed,
	})
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}

	h := httpapi.New(cfg, log, web.Assets(), httpapi.WithStore(library)).Handler()

	requests := []struct {
		method, target, body string
	}{
		{http.MethodGet, "/api/status", ""},
		{http.MethodGet, "/api/items", ""},
		{http.MethodGet, "/api/items/" + item.ID, ""},
		{http.MethodGet, "/api/items/" + item.ID + "/highlights", ""},
		{http.MethodGet, "/api/items/" + item.ID + "/reader", ""},
		{http.MethodGet, "/api/items/" + item.ID + "/transcript", ""},
		{http.MethodGet, "/api/search?q=" + note, ""},
		{http.MethodGet, "/api/attention", ""},
		{http.MethodGet, "/api/usage", ""},
		{http.MethodPost, "/api/items", `{"url":"` + url + `","title":"` + title + `","note":"` + note + `"}`},
		{http.MethodPatch, "/api/items/" + item.ID, `{"title":"` + title + `","note":"` + note + `"}`},
	}
	for _, req := range requests {
		r := httptest.NewRequest(req.method, req.target, strings.NewReader(req.body))
		r.Host = "localhost"
		r.Header.Set("Tailscale-User-Login", "autumn@grove.place")
		if req.body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code >= 500 {
			t.Errorf("%s %s = %d: %s", req.method, req.target, rec.Code, rec.Body.String())
		}
	}

	// A failed enrichment logs the fetch error, which repeats the item's URL.
	// The production pipeline gets the same logger serve hands it.
	current, err := library.GetItem(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	en := enrich.New(
		failingFetcher{err: &fetch.HTTPError{URL: url, Status: http.StatusServiceUnavailable}},
		nil, nil, nil, library, log,
	)
	en.PromptVersion = enrich.DefaultPromptVersion
	en.EmbeddingModel = "test-model"
	en.Now = time.Now
	if err := en.Process(context.Background(), current); err == nil {
		t.Fatal("enrichment swallowed the fetch failure")
	}

	// Structured JSON with request ids still intact.
	requestLines := 0
	for _, line := range strings.Split(strings.TrimSpace(logged.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(line), &parsed); err != nil {
			t.Fatalf("log line is not JSON: %v (%q)", err, line)
		}
		if parsed["msg"] == "http request" {
			requestLines++
			if id, ok := parsed["request_id"].(string); !ok || len(id) != 16 {
				t.Errorf("request log line has no generated request_id: %s", line)
			}
		}
	}
	if requestLines != len(requests) {
		t.Errorf("logged %d request lines, want %d", requestLines, len(requests))
	}
	if !strings.Contains(logged.String(), item.ID) {
		t.Error("the log lost the item id, so it stopped being diagnostic")
	}

	// The seed must not appear anywhere: not in the title, the URL, the note,
	// the query embedding path, a stored token, nor the fetch error's URL.
	if strings.Contains(logged.String(), redactionSeed) {
		for name, value := range map[string]string{
			"title":      title,
			"url":        url,
			"note":       note,
			"worker":     cfg.WorkerToken,
			"openrouter": cfg.OpenRouterAPIKey,
			"tavily":     cfg.TavilyAPIKey,
			"glimmer":    cfg.GlimmerToken,
			"url host":   "private-" + redactionSeed + ".example",
			"summary":    "PRIVATE-SUMMARY-" + redactionSeed,
		} {
			if strings.Contains(logged.String(), value) {
				t.Errorf("the %s leaked into the log", name)
			}
		}
		t.Fatalf("the log repeated a seeded value:\n%s", logged.String())
	}
	// The failed fetch was logged with its URL scrubbed rather than dropped.
	if !strings.Contains(logged.String(), "[url]") {
		t.Errorf("expected the fetch failure to be logged with [url]:\n%s", logged.String())
	}
}
