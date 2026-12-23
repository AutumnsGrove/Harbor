package workerclient

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

const partialRender = `{
	"item_id": "item-1",
	"url": "https://example.test/a",
	"content_hash": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	"browser_ms": 2400,
	"results": {
		"html": {"ok": true, "key": "archives/item-1/html", "bytes": 78732, "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "ms": 152},
		"screenshot": {"ok": false, "error": "screenshot timed out", "ms": 5000}
	}
}`

func TestRenderValidatesTheRequestAndAcceptsAPartialResult(t *testing.T) {
	worker := newFakeWorker(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(partialRender))
	})
	client := newTestClient(t, worker.server.URL)

	result, err := client.Render(context.Background(), RenderRequest{
		ItemID: "item-1",
		URL:    "https://example.test/a",
		Kinds:  []string{"html", "screenshot"},
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if result.ContentHash != strings.Repeat("a", 64) || result.BrowserMS != 2400 {
		t.Errorf("result = %+v", result)
	}
	if !result.Results["html"].OK || result.Results["html"].Key != "archives/item-1/html" {
		t.Errorf("html result = %+v", result.Results["html"])
	}
	if result.Results["screenshot"].OK || result.Results["screenshot"].Error != "screenshot timed out" {
		t.Errorf("screenshot result = %+v", result.Results["screenshot"])
	}

	calls := worker.calls()
	if len(calls) != 1 || calls[0].Method != "POST" || calls[0].Path != "/render" {
		t.Fatalf("calls = %+v, want one POST /render", calls)
	}
	if calls[0].Header.Get("Authorization") != "Bearer potato-token" {
		t.Errorf("authorization = %q", calls[0].Header.Get("Authorization"))
	}
	for _, want := range []string{`"item_id":"item-1"`, `"url":"https://example.test/a"`, `"kinds":["html","screenshot"]`, `"scheduled":false`} {
		if !strings.Contains(calls[0].Body, want) {
			// scheduled false is omitted by omitempty; accept its absence.
			if want == `"scheduled":false` && !strings.Contains(calls[0].Body, "scheduled") {
				continue
			}
			t.Errorf("body %s is missing %s", calls[0].Body, want)
		}
	}
}

func TestRenderRejectsAnInvalidRequestBeforeCallingTheWorker(t *testing.T) {
	worker := newFakeWorker(t, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("worker should not have been called")
	})
	client := newTestClient(t, worker.server.URL)
	for _, req := range []RenderRequest{
		{ItemID: "../bad", URL: "https://example.test/a"},
		{ItemID: "item-1", URL: "ftp://example.test/a"},
		{ItemID: "item-1", URL: "https://example.test/a", Kinds: []string{"markdown"}},
	} {
		if _, err := client.Render(context.Background(), req); err == nil {
			t.Errorf("Render(%+v) succeeded, want validation error", req)
		}
	}
	if len(worker.calls()) != 0 {
		t.Errorf("invalid requests reached the Worker: %+v", worker.calls())
	}
}

func TestRenderRejectsAnAnswerOutsideTheContract(t *testing.T) {
	worker := newFakeWorker(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"item_id":"item-1","url":"https://example.test/a","content_hash":"","browser_ms":1,"results":{"html":{"ok":true,"bytes":1,"sha256":"` + strings.Repeat("a", 64) + `","ms":1}}}`))
	})
	client := newTestClient(t, worker.server.URL)
	_, err := client.Render(context.Background(), RenderRequest{ItemID: "item-1", URL: "https://example.test/a"})
	if err == nil || !strings.Contains(err.Error(), "render-result.schema.json") {
		t.Fatalf("err = %v, want a render-result schema error", err)
	}
}

type slowTransport struct {
	inner http.RoundTripper
	delay time.Duration
}

func (s slowTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	time.Sleep(s.delay)
	return s.inner.RoundTrip(r)
}

func TestRenderUsesItsOwnTimeoutInsteadOfThe30sDefault(t *testing.T) {
	worker := newFakeWorker(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(partialRender))
	})
	client := newTestClient(t, worker.server.URL)
	// The queue client times out at 5 ms; the render client is allowed minutes,
	// so a 30 ms transport still succeeds.
	client.WithHTTPClient(&http.Client{
		Timeout:   5 * time.Millisecond,
		Transport: slowTransport{inner: http.DefaultTransport, delay: 30 * time.Millisecond},
	})
	if _, err := client.Render(context.Background(), RenderRequest{ItemID: "item-1", URL: "https://example.test/a"}); err != nil {
		t.Fatalf("Render with slow transport: %v", err)
	}
}

func TestRenderCarriesTheScheduledBudgetRetryAfter(t *testing.T) {
	worker := newFakeWorker(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "42")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"daily scheduled browser budget spent"}`))
	})
	client := newTestClient(t, worker.server.URL)
	_, err := client.Render(context.Background(), RenderRequest{
		ItemID: "item-1", URL: "https://example.test/a", Scheduled: true,
	})
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %v, want *workerclient.Error", err)
	}
	if apiErr.Status != http.StatusTooManyRequests || apiErr.RetryAfter != 42*time.Second {
		t.Errorf("api error = %+v, want 429 with 42s retry-after", apiErr)
	}
	if apiErr.Message != "daily scheduled browser budget spent" {
		t.Errorf("message = %q", apiErr.Message)
	}
}
