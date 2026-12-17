// The reader's rendering of extracted Markdown, and the one sanitiser the
// reader and the owner's Markdown notes share.
//
// The Markdown in items.content_md came out of a page somebody else wrote, so
// the HTML built from it is untrusted. It is sanitised here, on the server,
// with an allowlist — goldmark does not pass raw HTML through in the first
// place, and bluemonday then holds the allowed tags and attributes to a short
// list, so `{@html}` in the web shell only ever sees this payload and the CSP
// stays a second layer rather than the only one (plans/08 "Risks").
package extract

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/AutumnsGrove/Harbor/server/internal/anchor"
)

// Reader is an item's extracted text rendered for reading.
type Reader struct {
	// HTML is sanitised HTML. Every top-level block carries data-block="<n>",
	// n counting from zero in document order — the only positional hint a
	// selection reports, and never the anchor itself.
	HTML string
	// Text is the reader's plain text in reading order, blocks joined by a
	// space and normalised by anchor.Normalise. It is what highlights are
	// anchored in.
	Text string
	// Hash is anchor.TextHash(Text): the extraction version highlights store.
	Hash string
	// Blocks is how many top-level block ids were handed out.
	Blocks int
}

// readerMarkdown builds the reader's HTML. GFM covers the tables, lists and
// strikethrough that html-to-markdown emits; raw HTML is left off, which is
// goldmark's default and the first of the two layers.
var readerMarkdown = goldmark.New(goldmark.WithExtensions(extension.GFM))

// blockTags are the elements that start and end a block of text: they get a
// data-block id at the top level, and their boundaries become a space when
// the reader's text is flattened.
var blockTags = map[string]bool{
	"p": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"blockquote": true, "pre": true, "hr": true,
	"ul": true, "ol": true, "li": true, "dl": true, "dt": true, "dd": true,
	"table": true, "thead": true, "tbody": true, "tfoot": true, "tr": true, "td": true, "th": true, "caption": true,
	"figure": true, "figcaption": true,
}

// blockElements is blockTags' keys, for the bluemonday attribute policy.
var blockElements = func() []string {
	names := make([]string, 0, len(blockTags))
	for name := range blockTags {
		names = append(names, name)
	}
	return names
}()

var (
	digitValue = regexp.MustCompile(`^[0-9]{1,6}$`)
	cellAlign  = regexp.MustCompile(`^(left|right|center)$`)
	codeLang   = regexp.MustCompile(`^language-[A-Za-z0-9_+#.-]{1,32}$`)
)

// readerPolicy is the allowlist both the reader and note previews are held to.
// No images: the reader would hotlink the original page's files, and images
// come from the archive in phase 11 (plans/08 "Build-time decisions"). No
// scripts, styles, forms, frames or embeds, no inline attributes.
var readerPolicy = func() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowElements(
		"a", "p", "br", "hr", "blockquote", "pre", "code",
		"strong", "b", "em", "i", "u", "s", "del", "ins", "mark", "sub", "sup",
		"ul", "ol", "li", "dl", "dt", "dd",
		"h1", "h2", "h3", "h4", "h5", "h6",
		"table", "thead", "tbody", "tfoot", "tr", "th", "td", "caption",
		"figure", "figcaption", "abbr", "cite", "q", "small", "span",
	)
	p.AllowAttrs("href", "title").OnElements("a")
	p.AllowAttrs("title").OnElements("abbr")
	p.AllowAttrs("data-block").Matching(digitValue).OnElements(blockElements...)
	p.AllowAttrs("align").Matching(cellAlign).OnElements("th", "td")
	p.AllowAttrs("class").Matching(codeLang).OnElements("code")
	p.AllowURLSchemes("http", "https", "mailto")
	p.RequireNoFollowOnLinks(true)
	return p
}()

// RenderReader renders extracted Markdown as the reader shows it, alongside
// the normalised text and version hash highlights anchor against.
func RenderReader(markdown string) Reader {
	rendered := convertMarkdown(markdown)
	withIDs, blocks := addBlockIDs(rendered)
	clean := readerPolicy.Sanitize(withIDs)
	text := textOf(clean)
	return Reader{
		HTML:   clean,
		Text:   text,
		Hash:   anchor.TextHash(text),
		Blocks: blocks,
	}
}

// RenderNote renders the owner's Markdown note for the item page preview,
// through the same sanitiser and with no reader block ids.
func RenderNote(markdown string) string {
	return readerPolicy.Sanitize(convertMarkdown(markdown))
}

func convertMarkdown(markdown string) string {
	var buf bytes.Buffer
	if err := readerMarkdown.Convert([]byte(markdown), &buf); err != nil {
		// goldmark only fails if its writer does; a broken note must not take
		// the item page down, and the text is still shown raw by the shell.
		return ""
	}
	return buf.String()
}

// parseFragment parses an HTML fragment the way it sits in a body, without
// inventing html and body wrappers.
func parseFragment(s string) ([]*html.Node, error) {
	context := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	return html.ParseFragment(strings.NewReader(s), context)
}

// addBlockIDs numbers the top-level blocks from zero and renders the fragment
// back to HTML. Only top-level blocks get ids: a list's items or a blockquote's
// paragraphs are inside their block, and a selection says which block it began
// in anyway, which is a hint at most.
func addBlockIDs(rendered string) (string, int) {
	nodes, err := parseFragment(rendered)
	if err != nil {
		return rendered, 0
	}
	blocks := 0
	for _, n := range nodes {
		if n.Type == html.ElementNode && blockTags[n.Data] {
			n.Attr = append(n.Attr, html.Attribute{Key: "data-block", Val: strconv.Itoa(blocks)})
			blocks++
		}
	}
	var b bytes.Buffer
	for _, n := range nodes {
		if err := html.Render(&b, n); err != nil {
			return rendered, 0
		}
	}
	return b.String(), blocks
}

// textOf flattens sanitised reader HTML to normalised plain text: text nodes
// in document order, a space at every block boundary and <br>, then
// anchor.Normalise. Both sides of a highlight are cut from the same text, so
// the browser must flatten the DOM the same way (web/src/lib/reader).
func textOf(clean string) string {
	nodes, err := parseFragment(clean)
	if err != nil {
		return ""
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			b.WriteString(n.Data)
			return
		case html.ElementNode:
			boundary := blockTags[n.Data] || n.Data == "br"
			if boundary {
				b.WriteByte(' ')
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
			if boundary {
				b.WriteByte(' ')
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for _, n := range nodes {
		walk(n)
	}
	return anchor.Normalise(b.String())
}
