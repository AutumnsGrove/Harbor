package logsafe

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// The log encoder's only job on a seeded line: say what happened, never repeat
// the content or the credential. This is the unit test under the app-level one
// in cmd/harbor.
func TestRedactKeepsContentOutOfTheEncoder(t *testing.T) {
	const secret = "tok-seeded-9f2a"
	var out bytes.Buffer
	log := New(&out, slog.LevelDebug, secret)

	log.Error("a failure with everything in it",
		"error", errors.New(`fetch: Get "https://private-9f2a.example/story": dial tcp: lookup private-9f2a.example on 10.0.0.1:53: no such host`),
		"reason", "the page is gone (fetch: https://private-9f2a.example/story answered 404)",
		"title", "PRIVATE-TITLE-9f2a",
		"url", "https://private-9f2a.example/story",
		"note", "PRIVATE-NOTE-9f2a",
		"token", secret,
		"authorization", "Bearer "+secret,
		"panic", "seeded panic value "+secret,
		"item", "itm_ok",
		"attempts", 2,
	)

	if strings.Contains(out.String(), "9f2a") {
		t.Fatalf("the encoder output repeated a seeded value:\n%s", out.String())
	}
	var line map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &line); err != nil {
		t.Fatalf("not one JSON object: %v (%q)", err, out.String())
	}
	// It still says which item failed and how often, and the error still reads
	// like an error; redaction removes the content, not the diagnosis.
	if line["item"] != "itm_ok" || line["attempts"] != float64(2) {
		t.Errorf("diagnostic fields changed: %v", line)
	}
	if got := line["error"].(string); !strings.Contains(got, "[url]") || !strings.Contains(got, "[host]") {
		t.Errorf("error = %q, want the URL and host scrubbed in place", got)
	}
}

// A credential in a query string or bearer header is removed even when it is
// not one of the configured secrets.
func TestRedactScrubsCredentialShapes(t *testing.T) {
	cases := []struct {
		name string
		msg  string
		want string
	}{
		{"query token", "GET https://api.example/x?token=abc123&y=1 failed", "[url]"},
		{"bare query token", "callback?access_token=abc123 failed", "callback?access_token=[redacted] failed"},
		{"bearer", "upstream said Bearer abc.def-ghi is revoked", "Bearer [redacted]"},
		{"ftp", "ftp://files.example/a.txt refused", "[url] refused"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			log := New(&out, slog.LevelInfo)
			log.Warn("upstream failed", "error", errors.New(tc.msg))
			if strings.Contains(out.String(), "abc123") || strings.Contains(out.String(), "abc.def-ghi") {
				t.Errorf("credential survived: %s", out.String())
			}
			if tc.want != "" && !strings.Contains(out.String(), tc.want) {
				t.Errorf("output = %s, want it to contain %q", out.String(), tc.want)
			}
		})
	}
}

// A saved URL can carry parentheses, commas and semicolons; none of its tail
// may survive after the scheme is replaced.
func TestURLScrubTakesTheWholeURL(t *testing.T) {
	cases := []struct{ name, input, tail string }{
		{"wikipedia parens", "fetch: https://en.wikipedia.org/wiki/Mercury_(planet) answered 503", "(planet)"},
		{"comma", "fetch: https://example.test/a,b answered 503", ",b"},
		{"semicolon", "fetch: https://example.test/a;b answered 503", ";b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			log := New(&out, slog.LevelInfo)
			log.Warn("fetch failed", "error", errors.New(tc.input))
			if strings.Contains(out.String(), tc.tail) {
				t.Errorf("the URL tail %q survived: %s", tc.tail, out.String())
			}
			if !strings.Contains(out.String(), "[url]") {
				t.Errorf("the URL was not replaced: %s", out.String())
			}
		})
	}
}

// A group attribute is descended into; the handler must not let a title inside
// one through just because its key is not at the top level.
func TestRedactDescendsIntoGroups(t *testing.T) {
	var out bytes.Buffer
	log := New(&out, slog.LevelInfo)
	log.Info("grouped", slog.Group("item", "title", "PRIVATE-TITLE-9f2a", "id", "itm_ok"))

	if strings.Contains(out.String(), "9f2a") {
		t.Errorf("grouped title survived: %s", out.String())
	}
	if !strings.Contains(out.String(), `"id":"itm_ok"`) {
		t.Errorf("grouped id was lost: %s", out.String())
	}
}

// A value too short to be a credential is not used for replacement, so a
// stray one-character config value cannot turn every log line into [redacted].
func TestShortSecretsAreIgnored(t *testing.T) {
	var out bytes.Buffer
	log := New(&out, slog.LevelInfo, "a", "  ")
	log.Info("a sentence", "path", "/api/items/a")

	if !strings.Contains(out.String(), `"path":"/api/items/a"`) {
		t.Errorf("a short value was treated as a secret: %s", out.String())
	}
}
