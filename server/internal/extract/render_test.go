package extract

import (
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/AutumnsGrove/Harbor/server/internal/anchor"
)

// forbiddenTags may never appear in reader or note output, whatever the input.
var forbiddenTags = map[string]bool{
	"script": true, "style": true, "iframe": true, "frame": true, "frameset": true,
	"object": true, "embed": true, "applet": true, "form": true, "input": true,
	"button": true, "select": true, "textarea": true, "link": true, "meta": true,
	"base": true, "img": true, "image": true, "svg": true, "math": true,
	"video": true, "audio": true, "source": true, "template": true, "noscript": true,
}

// assertSafe parses the output and checks the allowlist from the outside: no
// forbidden element, no on* handler, no style attribute, and every URL in an
// href is http, https or mailto.
func assertSafe(t *testing.T, out string) {
	t.Helper()
	nodes, err := parseFragment(out)
	if err != nil {
		t.Fatalf("output does not parse: %v\n%s", err, out)
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if forbiddenTags[strings.ToLower(n.Data)] {
				t.Fatalf("forbidden element <%s> in output:\n%s", n.Data, out)
			}
			for _, a := range n.Attr {
				key := strings.ToLower(a.Key)
				if strings.HasPrefix(key, "on") {
					t.Fatalf("event handler %s=%q in output:\n%s", a.Key, a.Val, out)
				}
				if key == "style" {
					t.Fatalf("style attribute in output:\n%s", out)
				}
				if key == "href" || key == "src" || key == "action" || key == "formaction" {
					u, err := url.Parse(strings.TrimSpace(a.Val))
					if err != nil {
						t.Fatalf("unparsable %s=%q in output:\n%s", a.Key, a.Val, out)
					}
					switch strings.ToLower(u.Scheme) {
					case "http", "https", "mailto":
					default:
						t.Fatalf("URL scheme %q is not allowed (%s=%q):\n%s", u.Scheme, a.Key, a.Val, out)
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for _, n := range nodes {
		walk(n)
	}
}

// countBlocks reports how many data-block attributes appear in html.
func countBlocks(t *testing.T, s string) int {
	t.Helper()
	nodes, err := parseFragment(s)
	if err != nil {
		t.Fatalf("output does not parse: %v", err)
	}
	count := 0
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			for _, a := range n.Attr {
				if a.Key == "data-block" {
					count++
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for _, n := range nodes {
		walk(n)
	}
	return count
}

func TestRenderReader(t *testing.T) {
	t.Run("an article gets numbered blocks, normalised text and a version hash", func(t *testing.T) {
		md := "# The Harbor at Dusk\n\nFirst paragraph here.\n\nSecond paragraph with **weight**.\n"
		r := RenderReader(md)
		if r.Blocks != 3 {
			t.Fatalf("blocks = %d, want 3", r.Blocks)
		}
		for _, want := range []string{`data-block="0"`, `data-block="1"`, `data-block="2"`} {
			if !strings.Contains(r.HTML, want) {
				t.Fatalf("HTML is missing %s:\n%s", want, r.HTML)
			}
		}
		if n := countBlocks(t, r.HTML); n != r.Blocks {
			t.Fatalf("HTML carries %d data-block attributes, Blocks says %d", n, r.Blocks)
		}
		if want := "The Harbor at Dusk First paragraph here. Second paragraph with weight."; r.Text != want {
			t.Fatalf("text = %q, want %q", r.Text, want)
		}
		if r.Hash != anchor.TextHash(r.Text) {
			t.Fatalf("hash = %q, want anchor.TextHash(Text)", r.Hash)
		}
		if strings.Contains(r.HTML, "**") {
			t.Fatalf("markdown was not converted:\n%s", r.HTML)
		}
		assertSafe(t, r.HTML)
	})

	t.Run("empty markdown is empty and safe", func(t *testing.T) {
		r := RenderReader("")
		if r.HTML != "" || r.Text != "" || r.Blocks != 0 {
			t.Fatalf("empty markdown rendered %+v", r)
		}
		if r.Hash != anchor.TextHash("") {
			t.Fatalf("hash = %q, want the hash of the empty text", r.Hash)
		}
	})

	t.Run("a blockquote, a list, a table and code render sensibly", func(t *testing.T) {
		md := strings.Join([]string{
			"> A quiet word from the dock.",
			"",
			"- first item",
			"- second item",
			"",
			"| Name | Value |",
			"| ---- | ----- |",
			"| lamp | lit   |",
			"",
			"```go",
			"lit := true",
			"```",
		}, "\n")
		r := RenderReader(md)
		assertSafe(t, r.HTML)
		for _, want := range []string{
			"<blockquote", "<ul", "<li", "<table", "<th", "<td", "<pre", `<code class="language-go">`,
		} {
			if !strings.Contains(r.HTML, want) {
				t.Fatalf("HTML is missing %q:\n%s", want, r.HTML)
			}
		}
		// Nested elements never carry a block id: only the top-level block does.
		if strings.Count(r.HTML, "data-block") != r.Blocks {
			t.Fatalf("wrong number of data-block attributes:\n%s", r.HTML)
		}
		if r.Blocks != 4 {
			t.Fatalf("blocks = %d, want 4 (quote, list, table, code)", r.Blocks)
		}
		for _, want := range []string{"A quiet word from the dock.", "first item second item", "Name Value lamp lit", "lit := true"} {
			if !strings.Contains(r.Text, want) {
				t.Fatalf("text is missing %q: %q", want, r.Text)
			}
		}
	})

	t.Run("a selection from the reader's text resolves against the reader", func(t *testing.T) {
		md := "# The Harbor\n\nAt dawn the keeper walks the pier and sees that the lamp is lit.\n\nBy noon the gulls sit on the railings and the lamp is lit.\n"
		r := RenderReader(md)
		quote := "the gulls sit on the railings"
		at := strings.Index(anchor.Normalise(r.Text), quote)
		if at < 0 {
			t.Fatalf("quote not in the reader text %q", r.Text)
		}
		// The occurrence count the client works out, by hand here.
		ordinal := strings.Count(r.Text[:at], quote)
		a, err := anchor.Build(r.Text, quote, r.Text[:at], r.Text[at+len(quote):], ordinal, "en")
		if err != nil {
			t.Fatal(err)
		}
		res := anchor.Resolve(r.Text, a)
		if !res.Matched || res.Method != anchor.MethodExact {
			t.Fatalf("matched=%v method=%q reason=%q", res.Matched, res.Method, res.Reason)
		}
		if res.Anchor.TextHash != r.Hash {
			t.Fatalf("resolved anchor version %q, reader hash %q", res.Anchor.TextHash, r.Hash)
		}
		got := []rune(r.Text)[res.Start:res.End]
		if string(got) != quote {
			t.Fatalf("span holds %q, want %q", string(got), quote)
		}
	})

	t.Run("images are not shown in the reader", func(t *testing.T) {
		// Decision recorded in plans/08: the reader would hotlink the original
		// page's files; images come from the archive in phase 11.
		r := RenderReader("Before the picture.\n\n![a lamp on the dock](https://example.test/lamp.png)\n\nAfter the picture.\n")
		if strings.Contains(r.HTML, "<img") || strings.Contains(r.HTML, "example.test") {
			t.Fatalf("the reader kept an image:\n%s", r.HTML)
		}
		assertSafe(t, r.HTML)
	})
}

func TestRenderReaderStripsHostileMarkdown(t *testing.T) {
	payloads := []struct {
		name string
		md   string
	}{
		{"raw script tag", "Hello <script>alert(1)</script> world"},
		{"script tag with attributes", `<script src="https://evil.test/x.js"></script>`},
		{"img onerror", `<img src=x onerror=alert(1)>`},
		{"svg onload", `<svg onload=alert(1)><circle r=10 /></svg>`},
		{"iframe", `<iframe src="https://evil.test/"></iframe>`},
		{"style block", `<style>body{background:url(javascript:alert(1))}</style>`},
		{"div onclick", `<div onclick="steal()">click me</div>`},
		{"form and input", `<form action="https://evil.test"><input name="q" value="x"></form>`},
		{"javascript link", "[click](javascript:alert(1))"},
		{"jAvAsCrIpT link", "[click](jAvAsCrIpT:alert(1))"},
		{"javascript link with entity", "[click](&#106;avascript:alert(1))"},
		{"vbscript link", "[click](vbscript:msgbox(1))"},
		{"data link", "[click](data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==)"},
		{"javascript image", "![alt](javascript:alert(1))"},
		{"autolink javascript", "<javascript:alert(1)>"},
		{"markdown link with title and handler", `[click](https://example.test "t" onclick="evil()")`},
		{"heading with script", "# Title <script>alert(1)</script>"},
		{"nested in list", "- item <img src=x onerror=alert(1)>\n- another <script>alert(1)</script>"},
		{"raw html block", "<table><tr><td onclick=x>cell</td></tr></table>"},
		{"object embed", `<object data="https://evil.test/x.swf"></object><embed src="https://evil.test/y.swf">`},
		{"meta refresh", `<meta http-equiv="refresh" content="0;url=https://evil.test">`},
		{"style attribute", `<p style="background:url(javascript:alert(1))">text</p>`},
	}
	for _, tc := range payloads {
		t.Run(tc.name+" (reader)", func(t *testing.T) {
			r := RenderReader(tc.md)
			assertSafe(t, r.HTML)
			assertNoRawTags(t, r.HTML)
		})
		t.Run(tc.name+" (note)", func(t *testing.T) {
			out := RenderNote(tc.md)
			assertSafe(t, out)
			assertNoRawTags(t, out)
		})
	}
}

func TestRenderNote(t *testing.T) {
	t.Run("renders markdown and carries no reader block ids", func(t *testing.T) {
		out := RenderNote("A **bold** note with a [link](https://example.test) and a list:\n\n1. one\n2. two\n")
		assertSafe(t, out)
		if !strings.Contains(out, "<strong>bold</strong>") {
			t.Fatalf("note did not render markdown:\n%s", out)
		}
		if !strings.Contains(out, `href="https://example.test"`) {
			t.Fatalf("note dropped a safe link:\n%s", out)
		}
		if strings.Contains(out, "data-block") {
			t.Fatalf("note output carries reader block ids:\n%s", out)
		}
	})

	t.Run("links carry nofollow", func(t *testing.T) {
		out := RenderNote("[link](https://example.test)")
		if !strings.Contains(out, "nofollow") {
			t.Fatalf("note link is missing rel=nofollow:\n%s", out)
		}
	})

	t.Run("a figure keeps its caption and loses its image", func(t *testing.T) {
		// The sanitiser's own policy, exercised on the HTML a future renderer
		// might feed it: figure and figcaption are allowed, img is not.
		out := readerPolicy.Sanitize(`<figure><img src="https://example.test/x.png" onerror="evil()"><figcaption>A caption</figcaption></figure>`)
		if strings.Contains(out, "<img") || strings.Contains(out, "onerror") || strings.Contains(out, "example.test") {
			t.Fatalf("figure kept its image or handler: %s", out)
		}
		if !strings.Contains(out, "A caption") {
			t.Fatalf("figure lost its caption: %s", out)
		}
	})

	t.Run("sanitising is idempotent", func(t *testing.T) {
		out := RenderNote("# Title\n\nBody with [a link](https://example.test) and <script>x</script>.\n")
		if again := readerPolicy.Sanitize(out); again != out {
			t.Fatalf("sanitiser is not idempotent:\n%s\n---\n%s", out, again)
		}
	})
}
