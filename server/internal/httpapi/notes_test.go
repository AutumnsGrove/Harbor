package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// plans/08 — the item page's note preview: Markdown rendered through the same
// sanitiser as the reader, for whatever the editor currently holds.

func TestNotePreview(t *testing.T) {
	h, _ := itemsHandler(t)

	t.Run("renders Markdown for the toggle", func(t *testing.T) {
		rec := itemsRequest(h, http.MethodPost, "/api/notes/preview", map[string]any{
			"note": "A **bold** note with a [link](https://example.test) and a list:\n\n- one\n- two\n",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("POST preview = %d (body %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			HTML string `json:"html"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"<strong>bold</strong>", `href="https://example.test"`, "<li>one</li>"} {
			if !strings.Contains(body.HTML, want) {
				t.Fatalf("preview is missing %q:\n%s", want, body.HTML)
			}
		}
	})

	t.Run("strips everything hostile, like the reader", func(t *testing.T) {
		rec := itemsRequest(h, http.MethodPost, "/api/notes/preview", map[string]any{
			"note": "<script>alert(1)</script>\n\n[x](javascript:alert(1))\n\n<img src=x onerror=alert(1)>\n\n<div onclick=\"evil()\">click</div>\n",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("POST preview = %d", rec.Code)
		}
		lower := strings.ToLower(rec.Body.String())
		for _, bad := range []string{"<script", "javascript:", "onerror", "onclick", "<img"} {
			if strings.Contains(lower, bad) {
				t.Fatalf("preview kept %q: %s", bad, rec.Body.String())
			}
		}
	})

	t.Run("an empty note renders empty", func(t *testing.T) {
		rec := itemsRequest(h, http.MethodPost, "/api/notes/preview", map[string]any{"note": ""})
		if rec.Code != http.StatusOK {
			t.Fatalf("POST preview = %d", rec.Code)
		}
		var body struct {
			HTML string `json:"html"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.HTML != "" {
			t.Fatalf("empty note rendered %q", body.HTML)
		}
	})

	t.Run("is a pure render, so it answers even with no library, and only for a POST", func(t *testing.T) {
		// Rendering a note touches no table: the toggle keeps working in the
		// same broken-database state /api/status is designed for.
		cfg := testConfig(t)
		bare := New(cfg, nil, testAssets()).Handler()
		if rec := itemsRequest(bare, http.MethodPost, "/api/notes/preview", map[string]any{"note": "**hi**"}); rec.Code != http.StatusOK {
			t.Fatalf("preview without a library = %d, want 200", rec.Code)
		}
		if rec := itemsRequest(h, http.MethodGet, "/api/notes/preview", nil); rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("GET preview = %d, want 405", rec.Code)
		}
		if rec := itemsRequest(h, http.MethodPost, "/api/notes/preview", map[string]any{"body": "typo"}); rec.Code != http.StatusBadRequest {
			t.Fatalf("unknown field = %d, want 400", rec.Code)
		}
	})
}
