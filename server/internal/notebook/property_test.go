package notebook

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"pgregory.net/rapid"
)

// Whatever words an item carries — markers, hl comments, quotes, blank lines, no title at all — the
// rendered note parses cleanly as the door's marked sections, carries only Harbor's own section names in
// their fixed order, stays under the door's cap, and lands on a safe path under Harbor's folders.
func TestRenderInvariants(t *testing.T) {
	t1 := time.Date(2026, 11, 18, 18, 0, 0, 0, time.UTC)
	kindGen := rapid.SampledFrom([]string{"article", "book", "paper", "podcast", "video", "movie",
		"product", "image", "recipe", "tweet", "place", "note", "", "..", "a/b", "Product Reviews"})
	rapid.Check(t, func(t *rapid.T) {
		text := func(label string) string { return rapid.String().Draw(t, label) }
		id := "0190aaaa-1111-7000-8000-000000000001"
		item := model.Item{
			Seq: 1, ID: id, Title: text("title"), Kind: model.Kind(kindGen.Draw(t, "kind")),
			Summary: text("summary"), Note: text("note"), ContentMD: text("content"),
			CreatedAt: t1, SavedAt: t1, UpdatedAt: t1,
		}
		if rapid.Bool().Draw(t, "url") {
			item.URL = sp(text("url"))
		}
		lib := model.Library{
			Items: []model.Item{item},
			Tags:  map[string][]string{id: {text("tag1"), text("tag2")}},
			Highlights: []model.Highlight{{
				ID: text("hlid"), ItemID: id, Quote: text("quote"), Note: text("hlnote"),
				Color: model.HighlightColor(text("color")), Detached: rapid.Bool().Draw(t, "detached"), CreatedAt: t1,
			}},
		}

		notes := Notes(lib)
		if len(notes) != 1 {
			t.Fatalf("notes = %d", len(notes))
		}
		n := notes[0]

		// a safe path inside one of Harbor's folders, ending in .md
		lit := strings.HasPrefix(n.Path, "Literature/Harbor/")
		saved := strings.HasPrefix(n.Path, "Saved/")
		if !lit && !saved {
			t.Fatalf("path %q is in neither folder", n.Path)
		}
		if !strings.HasSuffix(n.Path, ".md") || strings.Count(n.Path, "/") > 2 || strings.Contains(n.Path, "..") {
			t.Fatalf("path %q is not one safe note path", n.Path)
		}

		// the title is one the door accepts: at most 200 characters, no control characters
		if chars := utf8.RuneCountInString(n.Title); chars == 0 || chars > MaxTitleChars {
			t.Fatalf("title is %d characters: %q", chars, n.Title)
		}
		for i := 0; i < len(n.Title); i++ {
			if n.Title[i] < 0x20 || n.Title[i] == 0x7f {
				t.Fatalf("title carries a control character: %q", n.Title)
			}
		}

		// under the door's cap and a full file: frontmatter closed, then only our markers
		if len(n.Bytes) > MaxNoteBytes {
			t.Fatalf("note is %d bytes, over the cap", len(n.Bytes))
		}
		if !strings.HasPrefix(string(n.Bytes), "---\n") {
			t.Fatalf("note has no frontmatter:\n%s", n.Bytes)
		}
		end := strings.Index(string(n.Bytes)[4:], "\n---\n")
		if end < 0 {
			t.Fatalf("frontmatter never closes:\n%s", n.Bytes)
		}
		body := string(n.Bytes)[4+end+len("\n---\n"):]

		sections, err := parseSections(body)
		if err != nil {
			t.Fatalf("%v\ntitle=%q summary=%q note=%q content=%q quote=%q hlnote=%q",
				err, item.Title, item.Summary, item.Note, item.ContentMD, lib.Highlights[0].Quote, lib.Highlights[0].Note)
		}
		next := 0
		order := []string{"summary", "notes", "content", "highlights"}
		for _, s := range sections {
			if s.app != App {
				t.Fatalf("section app = %q", s.app)
			}
			for next < len(order) && order[next] != s.name {
				next++
			}
			if next == len(order) {
				t.Fatalf("section %q is out of order or unknown in %v", s.name, sectionNames(sections))
			}
			next++
		}
	})
}
