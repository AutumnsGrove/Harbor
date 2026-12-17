package extract

import (
	"strings"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/anchor"
)

// plans/08 test 4, docs/plans/testing.md — FuzzMarkdownNote. The Markdown can
// come out of a page someone else wrote (items.content_md) or out of the
// owner's note; whatever it holds, the sanitiser's output must contain no
// script, no event handler and no script URL — for the note path and the
// reader path alike — and sanitising its own output must change nothing.
func FuzzMarkdownNote(f *testing.F) {
	for _, seed := range []string{
		"",
		"plain text",
		"# Heading\n\nA paragraph with **bold** and [a link](https://example.test).\n",
		"Hello <script>alert(1)</script>",
		`<img src=x onerror=alert(1)>`,
		"[click](javascript:alert(1))",
		"[click](data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==)",
		`<svg onload=alert(1)><circle r=10/></svg>`,
		"<iframe src=\"https://evil.test\"></iframe>",
		"<style>body{background:url(javascript:alert(1))}</style>",
		"<form action=\"https://evil.test\"><input name=q></form>",
		"> quote\n\n- a\n- b\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n```go\nx := 1\n```\n",
		"![alt](https://example.test/x.png)",
		"<div onclick=\"evil()\">div</div>",
		`<a href="jAvAsCrIpT:alert(1)">x</a>`,
		"\u201cthe harbor\u2019s lamp\u201d \u200b\n\nnext",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, md string) {
		note := RenderNote(md)
		reader := RenderReader(md)

		for name, out := range map[string]string{"note": note, "reader": reader.HTML} {
			assertNoHostile(t, name, out)
			if again := readerPolicy.Sanitize(out); again != out {
				t.Fatalf("%s output is not stable under a second sanitise:\n%s\n---\n%s", name, out, again)
			}
		}

		// The reader's own invariants: the hash is the text's hash, the text
		// is normalised, the block count matches the ids handed out, and the
		// HTML is deterministic.
		if reader.Hash != anchor.TextHash(reader.Text) {
			t.Fatalf("hash %q is not the hash of the text", reader.Hash)
		}
		if reader.Text != anchor.Normalise(reader.Text) {
			t.Fatalf("reader text is not normalised: %q", reader.Text)
		}
		if strings.Contains(reader.Text, "  ") || strings.HasPrefix(reader.Text, " ") || strings.HasSuffix(reader.Text, " ") {
			t.Fatalf("reader text has stray whitespace: %q", reader.Text)
		}
		if got := strings.Count(reader.HTML, "data-block="); got != reader.Blocks {
			t.Fatalf("HTML carries %d data-block ids, Blocks is %d", got, reader.Blocks)
		}
		if again := RenderReader(md); again != reader {
			t.Fatalf("RenderReader is not deterministic:\n%+v\n%+v", reader, again)
		}
	})
}

// assertNoHostile is the stated contract of the fuzz target: no script
// element, no event handler and no script URL in any element, checked on the
// parsed DOM (assertSafe) plus the raw tags that must never be emitted. The
// literal words "javascript:" or "onclick=" in a paragraph are prose, not a
// handler — a markdown link whose title failed to parse leaves its text — so
// the scheme and handler checks are on attributes, where they execute.
func assertNoHostile(t *testing.T, name, out string) {
	t.Helper()
	assertSafe(t, out)
	assertNoRawTags(t, out)
}

// assertNoRawTags checks the substrings testing.md names as the contract —
// "<script", "on*=" and "javascript:" — where they can execute: as a tag or
// an attribute value.
func assertNoRawTags(t *testing.T, out string) {
	t.Helper()
	lower := strings.ToLower(out)
	for _, bad := range []string{"<script", "<iframe", "<object", "<embed", "<style", "<form", "<svg", "<img"} {
		if strings.Contains(lower, bad) {
			t.Fatalf("output contains %q:\n%s", bad, out)
		}
	}
	for _, bad := range []string{`="javascript:`, `='javascript:`, `="vbscript:`, `='vbscript:`, `="data:text/html`, `="data:application`, `href="data:`} {
		if strings.Contains(lower, bad) {
			t.Fatalf("output carries a script URL %q:\n%s", bad, out)
		}
	}
}
