package notebook

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// The shared export shape (ink docs/EXPORT.md, ink D41/D122) is the spec these tests hold Harbor to:
// frontmatter in the fixed key order with Harbor's own key last, then one managed section per non-empty
// part of the item, markers escaped so her words can never become markup.

func at(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 18, 0, 0, 0, time.UTC)
}

func sp(s string) *string { return &s }

func sampleLibrary() model.Library {
	t1 := at(2026, 11, 18)
	del := at(2026, 12, 1)
	const (
		teaID    = "0190aaaa-1111-7000-8000-000000000001"
		pancake  = "0190bbbb-2222-7000-8000-000000000002"
		reminder = "0190cccc-3333-7000-8000-000000000003"
	)
	return model.Library{
		Items: []model.Item{
			{
				Seq: 1, ID: teaID, URL: sp("https://example.com/a-post"), Title: "A Post About Tea",
				Note: "Try the oolong.", Kind: model.KindArticle, Summary: "A short summary of tea.",
				ContentMD: "# Tea\n\nSome *markdown* here.",
				CreatedAt: t1, SavedAt: t1.Add(time.Hour), UpdatedAt: at(2026, 11, 20),
			},
			{
				Seq: 2, ID: pancake, URL: sp("https://kitchen.example/pancakes"), Title: "Sourdough pancakes",
				Kind: model.KindRecipe,
				// a recipe with nothing but a title and a link: frontmatter only, no sections
				CreatedAt: t1, SavedAt: t1, UpdatedAt: t1,
			},
			{
				Seq: 3, ID: reminder, Title: "A Reminder", Note: "Buy milk.", Kind: model.KindNote,
				CreatedAt: t1, SavedAt: t1, UpdatedAt: t1, DeletedAt: &del,
			},
		},
		Tags: map[string][]string{
			teaID: {"drinks", "tea"},
		},
		Highlights: []model.Highlight{
			{
				ID: "0190hl-1", ItemID: teaID, Quote: "Rest, then cook.", Note: "Fifteen minutes, not five.",
				Color: "amber", CreatedAt: t1,
			},
		},
	}
}

func TestNotesGolden(t *testing.T) {
	notes := Notes(sampleLibrary())
	if len(notes) != 3 {
		t.Fatalf("notes = %d, want 3", len(notes))
	}

	cases := []struct {
		path string
		want string
	}{
		{
			path: "Literature/Harbor/a-post-about-tea.md",
			want: `---
title: "A Post About Tea"
aliases: []
created: "2026-11-18T18:00:00Z"
updated: "2026-11-20T18:00:00Z"
tags: ["drinks", "tea"]
source_app: "harbor"
source_id: "0190aaaa-1111-7000-8000-000000000001"
source_url: "https://example.com/a-post"
kind: "article"
deleted: false
export_version: 1
harbor_saved_at: "2026-11-18T19:00:00Z"
---
<!-- app:harbor section=summary -->
A short summary of tea.
<!-- /app -->
<!-- app:harbor section=notes -->
Try the oolong.
<!-- /app -->
<!-- app:harbor section=content -->
# Tea

Some *markdown* here.
<!-- /app -->
<!-- app:harbor section=highlights -->
> Rest, then cook.
<!-- hl id=0190hl-1 color=amber -->

Fifteen minutes, not five.

<!-- /app -->
`,
		},
		{
			path: "Saved/recipe/sourdough-pancakes.md",
			want: `---
title: "Sourdough pancakes"
aliases: []
created: "2026-11-18T18:00:00Z"
updated: "2026-11-18T18:00:00Z"
tags: []
source_app: "harbor"
source_id: "0190bbbb-2222-7000-8000-000000000002"
source_url: "https://kitchen.example/pancakes"
kind: "recipe"
deleted: false
export_version: 1
harbor_saved_at: "2026-11-18T18:00:00Z"
---
`,
		},
		{
			path: "Saved/note/a-reminder.md",
			want: `---
title: "A Reminder"
aliases: []
created: "2026-11-18T18:00:00Z"
updated: "2026-11-18T18:00:00Z"
tags: []
source_app: "harbor"
source_id: "0190cccc-3333-7000-8000-000000000003"
kind: "note"
deleted: true
export_version: 1
harbor_saved_at: "2026-11-18T18:00:00Z"
---
<!-- app:harbor section=notes -->
Buy milk.
<!-- /app -->
`,
		},
	}
	for i, c := range cases {
		if notes[i].Path != c.path {
			t.Errorf("note %d path = %q, want %q", i, notes[i].Path, c.path)
		}
		if string(notes[i].Bytes) != c.want {
			t.Errorf("note %s:\n got:\n%s\nwant:\n%s", c.path, notes[i].Bytes, c.want)
		}
		if notes[i].Body != string(notes[i].Bytes)[len(notes[i].Bytes)-len(notes[i].Body):] {
			t.Errorf("note %s: Body is not the tail of Bytes", c.path)
		}
	}
}

// The folder rule she settled: things read, listened to or watched live under Literature/Harbor/; every
// other kind lives under Saved/<kind-slug>/ (ink docs/EXPORT.md).
func TestFolders(t *testing.T) {
	cases := []struct {
		kind model.Kind
		want string
	}{
		{model.KindArticle, "Literature/Harbor"},
		{model.KindBook, "Literature/Harbor"},
		{model.KindPaper, "Literature/Harbor"},
		{model.KindPodcast, "Literature/Harbor"},
		{model.KindVideo, "Literature/Harbor"},
		{model.KindMovie, "Literature/Harbor"},
		{model.KindProduct, "Saved/product"},
		{model.KindImage, "Saved/image"},
		{model.KindRecipe, "Saved/recipe"},
		{model.KindTweet, "Saved/tweet"},
		{model.KindPlace, "Saved/place"},
		{model.KindNote, "Saved/note"},
		{model.Kind(""), "Saved/other"},
		{model.Kind("Product Reviews"), "Saved/product-reviews"},
		{model.Kind("a/b"), "Saved/a-b"},
		{model.Kind(".."), "Saved/other"},
		{model.Kind("ÄÖÜ"), "Saved/other"},
	}
	for _, c := range cases {
		if got := Folder(c.kind); got != c.want {
			t.Errorf("Folder(%q) = %q, want %q", c.kind, got, c.want)
		}
	}
}

func TestSlugsAndCollisions(t *testing.T) {
	t1 := at(2026, 11, 18)
	item := func(seq int64, id, title string, kind model.Kind) model.Item {
		return model.Item{Seq: seq, ID: id, Title: title, Kind: kind, CreatedAt: t1, SavedAt: t1, UpdatedAt: t1}
	}
	lib := model.Library{Items: []model.Item{
		item(1, "0190aaaa-1111-7000-8000-000000000001", "The Hobbit", model.KindBook),
		item(2, "0190bbbb-2222-7000-8000-000000000002", "the hobbit", model.KindBook), // collides case-insensitively
		item(3, "0190cccc-3333-7000-8000-000000000003", "!!!", model.KindArticle),     // nothing usable left
		item(4, "0190dddd-4444-7000-8000-000000000004", strings.Repeat("A long title ", 10), model.KindArticle),
		item(5, "0190eeee-5555-7000-8000-000000000005", "The Hobbit", model.KindProduct), // another folder: no collision
		item(6, "0190ffff-6666-7000-8000-000000000006", "  ", model.KindNote),            // empty title
	}}
	notes := Notes(lib)
	want := []string{
		"Literature/Harbor/the-hobbit.md",
		"Literature/Harbor/the-hobbit-0190bbbb.md",
		"Literature/Harbor/untitled.md",
		"Literature/Harbor/" + strings.TrimRight(strings.Repeat("a-long-title-", 10)[:80], "-") + ".md",
		"Saved/product/the-hobbit.md",
		"Saved/note/untitled.md",
	}
	for i, w := range want {
		if notes[i].Path != w {
			t.Errorf("note %d path = %q, want %q", i, notes[i].Path, w)
		}
	}
	if notes[5].Title != "Untitled" {
		t.Errorf("empty title = %q, want Untitled", notes[5].Title)
	}
}

// Item text that would read as a marker — a closing marker, a start marker, an hl comment — is written
// with its leading "<" escaped, so the note's own markers are the only ones the door's parser sees.
func TestMarkerEscaping(t *testing.T) {
	t1 := at(2026, 11, 18)
	lib := model.Library{
		Items: []model.Item{{
			Seq: 1, ID: "0190aaaa-1111-7000-8000-000000000001", Title: "Tricky", Kind: model.KindArticle,
			Summary:   "before\n<!-- /app -->\nafter",
			Note:      "  <!-- app:harbor section=summary -->\nindented",
			ContentMD: "text\n<!-- /app -->\n<!-- hl id=x color=red -->\n<!-- just a comment -->",
			CreatedAt: t1, SavedAt: t1, UpdatedAt: t1,
		}},
		Highlights: []model.Highlight{{
			ID: "0190hl-2", ItemID: "0190aaaa-1111-7000-8000-000000000001",
			Quote: "quote\n<!-- /app -->\nmore", Note: "note\n<!-- /app -->", Color: "sky",
			CreatedAt: t1,
		}},
	}
	got := string(Notes(lib)[0].Bytes)

	sections := parseMarkers(t, got)
	wantNames := []string{"summary", "notes", "content", "highlights"}
	if len(sections) != len(wantNames) {
		t.Fatalf("sections = %v, want %v\n%s", sectionNames(sections), wantNames, got)
	}
	for i, name := range wantNames {
		if sections[i].name != name || sections[i].app != App {
			t.Errorf("section %d = %s:%s, want harbor:%s", i, sections[i].app, sections[i].name, name)
		}
	}
	// every marker-looking line in her words now starts with &lt; (or sits inside a blockquote)
	for _, raw := range []string{"<!-- /app -->\nafter", "<!-- app:harbor section=summary -->\nindented"} {
		if strings.Contains(got, raw) {
			t.Errorf("her words kept a live marker line %q:\n%s", raw, got)
		}
	}
	if !strings.Contains(got, "&lt;!-- /app -->") {
		t.Errorf("escaped marker missing:\n%s", got)
	}
	// the hl comment is still in the file, built from our own id and colour
	if !strings.Contains(got, "<!-- hl id=0190hl-2 color=sky -->") {
		t.Errorf("hl comment missing:\n%s", got)
	}
}

// A note over the door's 1 MiB cap is written without its content section instead of refusing to go or
// mangling the text.
func TestOverCapDropsContent(t *testing.T) {
	t1 := at(2026, 11, 18)
	lib := model.Library{Items: []model.Item{{
		Seq: 1, ID: "0190aaaa-1111-7000-8000-000000000001", Title: "Long", Kind: model.KindArticle,
		Summary: "Still here.", Note: "And this.", ContentMD: strings.Repeat("word ", 300000),
		CreatedAt: t1, SavedAt: t1, UpdatedAt: t1,
	}}}
	n := Notes(lib)[0]
	if len(n.Bytes) > MaxNoteBytes {
		t.Errorf("note is %d bytes, over the %d cap", len(n.Bytes), MaxNoteBytes)
	}
	got := string(n.Bytes)
	if strings.Contains(got, "section=content") {
		t.Errorf("over-cap note still carries content:\n%.200s", got)
	}
	for _, want := range []string{"section=summary", "section=notes", "Still here.", "And this."} {
		if !strings.Contains(got, want) {
			t.Errorf("over-cap note lost %q", want)
		}
	}
}

func TestNotesAreDeterministic(t *testing.T) {
	lib := sampleLibrary()
	a, b := Notes(lib), Notes(lib)
	if len(a) != len(b) {
		t.Fatalf("lengths differ")
	}
	for i := range a {
		if a[i].Path != b[i].Path || string(a[i].Bytes) != string(b[i].Bytes) {
			t.Errorf("note %d differs between two renders", i)
		}
	}
}

// The title is what the door accepts (ink docs/INGEST.md): at most 200 characters, no control
// characters, and whitespace collapsed. Four real Harbor titles ran past 200 and were refused
// `title_too_long` on the first push.
func TestTitleFitsTheDoor(t *testing.T) {
	t1 := at(2026, 11, 18)
	lib := model.Library{Items: []model.Item{
		{
			Seq: 1, ID: "0190aaaa-1111-7000-8000-000000000001", Title: strings.Repeat("Long title ", 30),
			Kind: model.KindArticle, CreatedAt: t1, SavedAt: t1, UpdatedAt: t1,
		},
		{
			Seq: 2, ID: "0190bbbb-2222-7000-8000-000000000002", Title: "A title\nwith\tbreaks\x00in it\u0085and\u009bmore",
			Kind: model.KindNote, CreatedAt: t1, SavedAt: t1, UpdatedAt: t1,
		},
	}}
	notes := Notes(lib)
	if n := utf8.RuneCountInString(notes[0].Title); n != MaxTitleChars {
		t.Errorf("long title is %d runes, want %d", n, MaxTitleChars)
	}
	if strings.HasSuffix(notes[0].Title, " ") || strings.TrimSpace(notes[0].Title) == "" {
		t.Errorf("long title = %q", notes[0].Title)
	}
	if !strings.Contains(string(notes[0].Bytes), "title: \""+notes[0].Title+"\"\n") {
		t.Errorf("frontmatter title differs from the payload title:\n%.300s", notes[0].Bytes)
	}
	if notes[1].Title != "A title with breaks in it and more" {
		t.Errorf("title with control characters = %q", notes[1].Title)
	}
}

// The content section is the reader's markdown and only that: the extracted text is never used in its
// place (for a video page it is the raw page script; she settled reader markdown only, Q6).
func TestContentIsTheReaderMarkdownOnly(t *testing.T) {
	t1 := at(2026, 11, 18)
	lib := model.Library{Items: []model.Item{
		{
			Seq: 1, ID: "0190aaaa-1111-7000-8000-000000000001", Title: "A Video", Kind: model.KindVideo,
			ContentText: "var ytInitialPlayerResponse = {\"responseContext\":{}}", Summary: "A talk.",
			CreatedAt: t1, SavedAt: t1, UpdatedAt: t1,
		},
		{
			Seq: 2, ID: "0190bbbb-2222-7000-8000-000000000002", Title: "An Article", Kind: model.KindArticle,
			ContentMD: "# Readable\n\nWords.", ContentText: "raw extracted text",
			CreatedAt: t1, SavedAt: t1, UpdatedAt: t1,
		},
	}}
	notes := Notes(lib)
	if got := string(notes[0].Bytes); strings.Contains(got, "section=content") || strings.Contains(got, "ytInitialPlayerResponse") {
		t.Errorf("a video's extracted text was written as content:\n%s", got)
	}
	if !strings.Contains(string(notes[0].Bytes), "section=summary") {
		t.Errorf("the video lost its summary:\n%s", notes[0].Bytes)
	}
	got := string(notes[1].Bytes)
	if !strings.Contains(got, "# Readable") || strings.Contains(got, "raw extracted text") {
		t.Errorf("content should be the reader's markdown, not the extracted text:\n%s", got)
	}
}

// The highlight rules from the shared shape: a detached mark keeps its place with stale=true, and a mark
// without an annotation has no paragraph.
func TestHighlightVariants(t *testing.T) {
	t1 := at(2026, 11, 18)
	id := "0190aaaa-1111-7000-8000-000000000001"
	lib := model.Library{
		Items: []model.Item{{
			Seq: 1, ID: id, Title: "Two Marks", Kind: model.KindBook, CreatedAt: t1, SavedAt: t1, UpdatedAt: t1,
		}},
		Highlights: []model.Highlight{
			{ID: "h1", ItemID: id, Quote: "Kept.", Color: "amber", CreatedAt: t1},
			{ID: "h2", ItemID: id, Quote: "Line one\nline two.", Color: "rose", Detached: true, CreatedAt: t1},
		},
	}
	got := string(Notes(lib)[0].Bytes)
	for _, want := range []string{
		"> Kept.\n<!-- hl id=h1 color=amber -->\n\n",
		"> Line one\n> line two.\n<!-- hl id=h2 color=rose stale=true -->\n\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

// foundSection is one managed region found in a rendered note.
type foundSection struct{ app, name, content string }

// parseMarkers walks a note the way the door does (ink internal/ingest/sections.go): a marker inside an
// open section, an unclosed marker or a duplicate is a failure, and an hl comment is content.
func parseMarkers(t *testing.T, body string) []foundSection {
	t.Helper()
	out, err := parseSections(body)
	if err != nil {
		t.Fatalf("%v\nin:\n%s", err, body)
	}
	return out
}

func parseSections(body string) ([]foundSection, error) {
	var out []foundSection
	var open *foundSection
	seen := map[string]bool{}
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "<!-- app:") {
			if !strings.HasSuffix(trimmed, "-->") {
				return nil, fmt.Errorf("malformed marker line %q", line)
			}
			fields := strings.Fields(strings.TrimSuffix(strings.TrimPrefix(trimmed, "<!-- app:"), "-->"))
			if len(fields) != 2 || !strings.HasPrefix(fields[1], "section=") || open != nil {
				return nil, fmt.Errorf("bad or nested marker %q", line)
			}
			open = &foundSection{app: fields[0], name: strings.TrimPrefix(fields[1], "section=")}
			continue
		}
		if trimmed == "<!-- /app -->" {
			if open == nil {
				return nil, fmt.Errorf("closing marker with nothing open")
			}
			if seen[open.app+"\x00"+open.name] {
				return nil, fmt.Errorf("duplicate section %s:%s", open.app, open.name)
			}
			seen[open.app+"\x00"+open.name] = true
			out = append(out, *open)
			open = nil
			continue
		}
		if open != nil {
			open.content += line + "\n"
		}
	}
	if open != nil {
		return nil, fmt.Errorf("unclosed marker %s:%s", open.app, open.name)
	}
	return out, nil
}

func sectionNames(sections []foundSection) []string {
	out := make([]string, len(sections))
	for i, s := range sections {
		out[i] = s.name
	}
	return out
}
