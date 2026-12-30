// Package notebook is Harbor's half of the shared export shape the notebook's ingest door receives
// (ink docs/EXPORT.md, ink D41/D122). It turns the library into one markdown note per item under
// Literature/Harbor/ (things read, listened to or watched) or Saved/<kind-slug>/ (everything else),
// written either to a folder by `harbor export --out DIR --format notebook` or sent to POST /api/ingest
// by `harbor export --format notebook --push` — one renderer, so the two are the same file.
//
// It is pure: no SQL, no network, no clock. The caller supplies the library (from store.ExportLibrary)
// and the time; the only filesystem and network code lives in WriteDir and Push behind injected paths
// and clients.
package notebook

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// App is the app name in every frontmatter's source_app and in every section's app marker.
const App = "harbor"

// ExportVersion is the shared contract version (ink docs/EXPORT.md).
const ExportVersion = 1

// Folder is where Harbor's reading, listening and watching live in the notebook's vault; everything else
// goes under Saved/<kind-slug>/ (the folders she settled, docs/open-questions.md Q1).
const (
	LiteratureFolder = "Literature/Harbor"
	SavedFolder      = "Saved"
)

// MaxSlug is the file-name stem cap, matching the notebook's ingest rule; MaxKindSlug is EXPORT.md's cap
// for the folder under Saved/; MaxTitleChars is the door's title cap (ink docs/INGEST.md), in runes.
const (
	MaxSlug       = 80
	MaxKindSlug   = 40
	MaxTitleChars = 200
)

// MaxNoteBytes is the door's cap on a composed note (frontmatter + body): 1 MiB (ink docs/INGEST.md).
// A note over it is written without its content section rather than refused on arrival.
const MaxNoteBytes = 1 << 20

// Note is one exported item: its vault path, the body sent to the ingest door, the frontmatter metadata,
// and the exact file bytes (frontmatter + body).
type Note struct {
	Path     string
	Title    string
	Body     string
	Metadata map[string]any
	Bytes    []byte
}

// literatureKinds are the kinds that belong under Literature/Harbor/: everything read, listened to or
// watched. Every other kind goes under Saved/<kind-slug>/.
var literatureKinds = map[model.Kind]bool{
	model.KindArticle: true,
	model.KindBook:    true,
	model.KindPaper:   true,
	model.KindPodcast: true,
	model.KindVideo:   true,
	model.KindMovie:   true,
}

// Folder is the vault folder an item of this kind lives in.
func Folder(kind model.Kind) string {
	if literatureKinds[kind] {
		return LiteratureFolder
	}
	return SavedFolder + "/" + KindSlug(string(kind))
}

// Notes renders every item into a note. Deterministic: items follow their seq (never reused), so two
// exports of an unchanged library are byte-identical, and paths are unique within a folder — a title slug
// that collides with an earlier item appends the item's short id (EXPORT.md's rule), case-insensitively.
func Notes(library model.Library) []Note {
	items := append([]model.Item(nil), library.Items...)
	sort.SliceStable(items, func(i, j int) bool { return items[i].Seq < items[j].Seq })

	highlights := make(map[string][]model.Highlight, len(library.Highlights))
	for _, h := range library.Highlights {
		highlights[h.ItemID] = append(highlights[h.ItemID], h)
	}

	used := make(map[string]bool, len(items))
	out := make([]Note, 0, len(items))
	for _, item := range items {
		title := displayTitle(item.Title)
		dir := Folder(item.Kind)
		stem := Slug(title)
		path := dir + "/" + stem + ".md"
		if used[strings.ToLower(path)] {
			path = dir + "/" + stem + "-" + shortID(item.ID) + ".md"
		}
		if used[strings.ToLower(path)] {
			path = dir + "/" + stem + "-" + fileToken(item.ID, "item") + ".md"
		}
		used[strings.ToLower(path)] = true

		meta := metadataFor(item, library.Tags[item.ID])
		fm := frontmatter(title, meta)
		body := fitSections(fm, sectionsFor(item, highlights[item.ID]))
		out = append(out, Note{
			Path:     path,
			Title:    title,
			Body:     body,
			Metadata: meta,
			Bytes:    []byte(fm + body),
		})
	}
	return out
}

// displayTitle is the title the door accepts (ink docs/INGEST.md): whitespace and control characters
// collapsed to single spaces, at most 200 characters, "Untitled" when nothing is left. Harbor titles are
// page titles, and four in the live library ran past 200 characters and were refused `title_too_long`.
func displayTitle(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, raw)
	t := strings.Join(strings.Fields(cleaned), " ")
	if t == "" {
		return "Untitled"
	}
	if runes := []rune(t); len(runes) > MaxTitleChars {
		t = strings.TrimRight(string(runes[:MaxTitleChars]), " ")
		if t == "" {
			return "Untitled"
		}
	}
	return t
}

// metadataFor is the frontmatter key/value map for one item: EXPORT.md's keys plus Harbor's own
// (harbor_saved_at, the third clock). The title is the payload's own field, not a metadata key.
func metadataFor(item model.Item, tags []string) map[string]any {
	sorted := append([]string(nil), tags...)
	sort.Strings(sorted)
	if sorted == nil {
		sorted = []string{}
	}
	meta := map[string]any{
		"aliases":         []string{},
		"created":         rfc3339(item.CreatedAt),
		"updated":         rfc3339(item.UpdatedAt),
		"tags":            sorted,
		"source_app":      App,
		"source_id":       item.ID,
		"kind":            string(item.Kind),
		"deleted":         item.DeletedAt != nil,
		"export_version":  ExportVersion,
		"harbor_saved_at": rfc3339(item.SavedAt),
	}
	if item.URL != nil && strings.TrimSpace(*item.URL) != "" {
		meta["source_url"] = *item.URL
	}
	return meta
}

func rfc3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// Slug is the file-name stem for a title: lowercased, runs outside a-z0-9 collapsed to one "-", trimmed,
// at most 80 characters, "untitled" when nothing is left (the notebook's slug rule, ink D122).
func Slug(title string) string { return slugify(title, MaxSlug, "untitled") }

// KindSlug is EXPORT.md's rule for the folder under Saved/: the same shape at most 40 characters, and
// "other" when nothing is left (so "product reviews" becomes "product-reviews", ".." becomes "other").
func KindSlug(kind string) string { return slugify(kind, MaxKindSlug, "other") }

func slugify(in string, max int, fallback string) string {
	var b strings.Builder
	lastDash := true // a leading dash is never written
	for _, r := range strings.ToLower(in) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case !lastDash:
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > max {
		out = strings.TrimRight(out[:max], "-")
	}
	if out == "" {
		return fallback
	}
	return out
}

// shortID is the id stem a colliding file name carries: the first eight characters when the id is long
// enough, otherwise the whole id, kept to the safe token alphabet so an id can never leave the folder.
func shortID(id string) string {
	token := fileToken(id, "")
	if len(token) > 8 {
		token = token[:8]
	}
	if token == "" {
		return "item"
	}
	return token
}

// fileToken keeps an id to the letters, digits, "_" and "-" a file name can carry without escaping.
func fileToken(raw, fallback string) string {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-':
			b.WriteByte(c)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return fallback
	}
	return out
}

// section is one marked region of a note's body.
type section struct {
	name string
	text string
}

// sectionsFor builds the marked sections for one item, in the fixed order: summary, notes (her own note
// on the item), content (the reader's markdown only), highlights. A section with nothing in it is left
// out entirely. The content section never falls back to the extracted text: for a video page that text is
// the raw page script (`var ytInitialPlayerResponse = {…}`), 78 MB of it in the live library, and she
// settled on reader markdown only (docs/open-questions.md Q6).
func sectionsFor(item model.Item, highlights []model.Highlight) []section {
	var out []section
	if s := sectionText(item.Summary); s != "" {
		out = append(out, section{"summary", neutraliseMarkers(s)})
	}
	if s := sectionText(item.Note); s != "" {
		out = append(out, section{"notes", neutraliseMarkers(s)})
	}
	if s := sectionText(item.ContentMD); s != "" {
		out = append(out, section{"content", neutraliseMarkers(s)})
	}
	if hs := highlightsText(highlights); hs != "" {
		out = append(out, section{"highlights", hs})
	}
	return out
}

// sectionText trims the blank edges of a section's words and leaves the rest exactly as stored.
func sectionText(raw string) string {
	return strings.Trim(raw, "\r\n")
}

// highlightsText is the managed section the notebook replaces on every re-send: each highlight a
// blockquote with its hl comment (the stable id and colour) and her annotation as the paragraph after it
// (EXPORT.md). A detached mark keeps its place with stale=true.
func highlightsText(highlights []model.Highlight) string {
	if len(highlights) == 0 {
		return ""
	}
	var b strings.Builder
	for _, h := range highlights {
		for _, line := range strings.Split(h.Quote, "\n") {
			if line == "" {
				b.WriteString(">\n")
				continue
			}
			fmt.Fprintf(&b, "> %s\n", escapeMarkdownLine(line))
		}
		stale := ""
		if h.Detached {
			stale = " stale=true"
		}
		fmt.Fprintf(&b, "<!-- hl id=%s color=%s%s -->\n",
			markerToken(h.ID, "highlight"), markerToken(string(h.Color), "amber"), stale)
		if note := strings.TrimSpace(h.Note); note != "" {
			b.WriteString("\n")
			b.WriteString(neutraliseMarkers(note))
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// renderSections writes the marked sections back to back, each marker alone on its line, exactly as the
// door's parser (ink internal/ingest/sections.go) reads them.
func renderSections(sections []section) string {
	var b strings.Builder
	for _, s := range sections {
		b.WriteString("<!-- app:" + App + " section=" + s.name + " -->\n")
		if s.text != "" {
			b.WriteString(s.text)
			if !strings.HasSuffix(s.text, "\n") {
				b.WriteString("\n")
			}
		}
		b.WriteString("<!-- /app -->\n")
	}
	return b.String()
}

// fitSections renders the sections under the door's note cap. A note that would exceed the cap sheds
// sections in order — content first, then highlights, summary and finally notes — rather than have its
// words truncated or be refused with 413 on arrival. Two items in the real library carry content over
// 900 KB; everything else fits whole.
func fitSections(frontmatter string, sections []section) string {
	keep := append([]section(nil), sections...)
	for {
		body := renderSections(keep)
		if len(frontmatter)+len(body) <= MaxNoteBytes {
			return body
		}
		drop := -1
		for _, name := range []string{"content", "highlights", "summary", "notes"} {
			for i, s := range keep {
				if s.name == name {
					drop = i
					break
				}
			}
			if drop >= 0 {
				break
			}
		}
		if drop < 0 {
			return body
		}
		keep = append(keep[:drop], keep[drop+1:]...)
	}
}

// d41Order is the shared frontmatter key order (EXPORT.md).
var d41Order = []string{
	"title", "aliases", "created", "updated", "tags", "source_app", "source_id", "source_url", "kind",
	"deleted", "export_version",
}

// frontmatter renders the note's YAML block exactly as the notebook's ingest door composes it: EXPORT.md's
// fixed key order then extras sorted, strings double-quoted, lists inline.
func frontmatter(title string, meta map[string]any) string {
	var b strings.Builder
	b.WriteString("---\n")
	used := map[string]bool{"title": true}
	b.WriteString("title: " + quote(title) + "\n")
	for _, key := range d41Order {
		if key == "title" {
			continue
		}
		v, ok := meta[key]
		if !ok {
			continue
		}
		used[key] = true
		b.WriteString(key + ": " + renderValue(v) + "\n")
	}
	extra := make([]string, 0, len(meta))
	for key := range meta {
		if !used[key] {
			extra = append(extra, key)
		}
	}
	sort.Strings(extra)
	for _, key := range extra {
		b.WriteString(key + ": " + renderValue(meta[key]) + "\n")
	}
	b.WriteString("---\n")
	return b.String()
}

func renderValue(v any) string {
	switch x := v.(type) {
	case string:
		return quote(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int:
		return fmt.Sprintf("%d", x)
	case []string:
		parts := make([]string, 0, len(x))
		for _, s := range x {
			parts = append(parts, quote(s))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	default:
		return quote(fmt.Sprint(x))
	}
}

// quote double-quotes a string as one safe YAML scalar: quotes, backslashes, control characters and the
// Unicode line breaks are escaped, nothing else is touched (ink's internal/ingest quoteYAML).
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || r == 0x7f || r == 0x85 || r == 0x2028 || r == 0x2029 {
				fmt.Fprintf(&b, `\u%04x`, r)
				continue
			}
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// neutraliseMarkers keeps item text from becoming markup the notebook's parser reads: a line that begins
// an HTML comment (surrounding whitespace ignored) — a section marker, an hl comment or anything that
// looks like one — has its leading "<" written as &lt;, which renders as the same text and can never open
// a comment, a marker or a highlight. Quote lines are already prefixed ("> "), so only raw paragraphs
// need it.
func neutraliseMarkers(text string) string {
	if !strings.Contains(text, "<!--") {
		return text
	}
	lines := strings.Split(text, "\n")
	changed := false
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "<!--") {
			lines[i] = strings.Replace(line, "<", "&lt;", 1)
			changed = true
		}
	}
	if !changed {
		return text
	}
	return strings.Join(lines, "\n")
}

// markerToken keeps an id or colour to the plain token the hl comment expects ([A-Za-z0-9_-]), turning
// anything else into "-" and falling back when nothing is left, so an id can never end the comment early
// or carry a section marker into the file.
func markerToken(raw, fallback string) string {
	token := fileToken(raw, fallback)
	if token == "" {
		return fallback
	}
	return token
}

// escapeMarkdownLine keeps a quote line from becoming a heading or a list inside the blockquote it sits
// in. The quote is the page's words, not the writer's Markdown, so a leading marker is escaped, not
// trusted.
func escapeMarkdownLine(line string) string {
	if line == "" {
		return ""
	}
	switch line[0] {
	case '#', '-', '*', '+', '>', '=':
		return "\\" + line
	}
	digits := 0
	for digits < len(line) && line[digits] >= '0' && line[digits] <= '9' {
		digits++
	}
	if digits > 0 && digits < len(line) && (line[digits] == '.' || line[digits] == ')') {
		return "\\" + line
	}
	return line
}
