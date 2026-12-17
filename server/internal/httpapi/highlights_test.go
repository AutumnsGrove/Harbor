package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/anchor"
	"github.com/AutumnsGrove/Harbor/server/internal/extract"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
	"github.com/google/uuid"
)

// plans/08 — reader highlights over HTTP: a selection becomes an anchored
// highlight, the list says where each sits in the item's current text, the
// annotation editor edits note and colour, deleting is explicit.

const articleMD = `# The Harbor at Dusk

At dawn the keeper walks the pier and sees that the lamp is lit. He writes it down in the log.

By noon the gulls sit on the railings and the lamp is lit. Nobody notices in the daylight.

At night the boats come home past the breakwater and the lamp is lit. Every window glows.
`

// articleItem saves an item and gives it extracted Markdown, the way the
// enrichment job does.
func articleItem(t *testing.T, h http.Handler, library *store.Store, markdown string) (itemID, text string) {
	t.Helper()
	saved := saveItem(t, h, map[string]any{"url": "https://example.com/article/" + uuid.NewString()})
	if _, _, err := library.ApplyEnrichment(context.Background(), saved.Item.ID, store.Enrichment{
		Kind:        model.KindArticle,
		ContentMD:   markdown,
		ContentText: "a plain text stand-in",
	}); err != nil {
		t.Fatalf("ApplyEnrichment: %v", err)
	}
	return saved.Item.ID, extract.RenderReader(markdown).Text
}

// selection is the body the reader posts for a selection in text: the quote and
// up to forty characters either side of its ordinal-th occurrence.
func selection(t *testing.T, text, quote string, ordinal int) map[string]any {
	t.Helper()
	norm := []rune(anchor.Normalise(text))
	q := []rune(anchor.Normalise(quote))
	found := -1
	count := 0
	for i := 0; i+len(q) <= len(norm); i++ {
		if string(norm[i:i+len(q)]) == string(q) {
			if count == ordinal {
				found = i
				break
			}
			count++
			i += len(q) - 1
		}
	}
	if found < 0 {
		t.Fatalf("text has no occurrence %d of %q", ordinal, quote)
	}
	prefix := norm[:found]
	if len(prefix) > anchor.Context {
		prefix = prefix[len(prefix)-anchor.Context:]
	}
	end := found + len(q)
	suffix := norm[end:]
	if len(suffix) > anchor.Context {
		suffix = suffix[:anchor.Context]
	}
	return map[string]any{
		"quote":   quote,
		"prefix":  string(prefix),
		"suffix":  string(suffix),
		"ordinal": ordinal,
	}
}

type highlightBody struct {
	ID        string    `json:"id"`
	ItemID    string    `json:"itemId"`
	Quote     string    `json:"quote"`
	Note      string    `json:"note"`
	Color     string    `json:"color"`
	Detached  bool      `json:"detached"`
	Imported  bool      `json:"imported"`
	Reason    string    `json:"reason"`
	Start     *int      `json:"start"`
	End       *int      `json:"end"`
	CreatedAt time.Time `json:"createdAt"`
}

func decodeHighlight(t *testing.T, body []byte) highlightBody {
	t.Helper()
	var out struct {
		Highlight highlightBody `json:"highlight"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("not a highlight response: %v (body %s)", err, body)
	}
	return out.Highlight
}

func decodeHighlightList(t *testing.T, body []byte) []highlightBody {
	t.Helper()
	var out struct {
		Highlights []highlightBody `json:"highlights"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("not a highlight list: %v (body %s)", err, body)
	}
	return out.Highlights
}

func TestCreateHighlightOverHTTP(t *testing.T) {
	h, library := itemsHandler(t)
	itemID, text := articleItem(t, h, library, articleMD)

	body := selection(t, text, "the gulls sit on the railings", 0)
	body["color"] = "teal"
	body["note"] = "a nice line"
	rec := itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/highlights", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST highlight = %d (body %s), want 201", rec.Code, rec.Body.String())
	}
	got := decodeHighlight(t, rec.Body.Bytes())
	if got.ID == "" || got.ItemID != itemID {
		t.Fatalf("highlight = %+v", got)
	}
	if got.Detached || got.Reason != "" || got.Imported {
		t.Fatalf("a quote in the text came back detached: %+v", got)
	}
	if got.Color != "teal" || got.Note != "a nice line" || got.Quote != "the gulls sit on the railings" {
		t.Fatalf("fields = %+v", got)
	}
	if got.Start == nil || got.End == nil {
		t.Fatalf("a placed highlight needs its span: %+v", got)
	}
	runes := []rune(text)
	if gotString := string(runes[*got.Start:*got.End]); gotString != "the gulls sit on the railings" {
		t.Fatalf("span [%d,%d) holds %q", *got.Start, *got.End, gotString)
	}

	// The colour defaults to amber when the reader does not pick one.
	second := selection(t, text, "Every window glows.", 0)
	rec = itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/highlights", second)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST default-colour highlight = %d (body %s)", rec.Code, rec.Body.String())
	}
	if defaulted := decodeHighlight(t, rec.Body.Bytes()); defaulted.Color != "amber" {
		t.Fatalf("default colour = %q, want amber", defaulted.Color)
	}
}

func TestCreateHighlightDetachedOverHTTP(t *testing.T) {
	// plans/08 test 6: the extraction changed between render and save. The
	// selection is stored and marked detached, not refused.
	h, library := itemsHandler(t)
	itemID, _ := articleItem(t, h, library, articleMD)

	rec := itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/highlights", map[string]any{
		"quote": "a sentence the page never had", "prefix": "the ", "suffix": " end", "ordinal": 0,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST detached highlight = %d (body %s), want 201", rec.Code, rec.Body.String())
	}
	got := decodeHighlight(t, rec.Body.Bytes())
	if !got.Detached {
		t.Fatalf("a quote not in the text came back attached: %+v", got)
	}
	if got.Reason == "" {
		t.Fatal("a detached highlight must carry a reason")
	}
	if got.Start != nil || got.End != nil {
		t.Fatalf("a detached highlight must carry no span: %+v", got)
	}
}

func TestCreateHighlightRejections(t *testing.T) {
	h, library := itemsHandler(t)
	itemID, _ := articleItem(t, h, library, articleMD)

	cases := []struct {
		name   string
		target string
		body   any
		want   int
	}{
		{"empty quote", "/api/items/" + itemID + "/highlights", map[string]any{"quote": "  "}, http.StatusBadRequest},
		{"unknown colour", "/api/items/" + itemID + "/highlights", map[string]any{"quote": "Every window glows.", "color": "puce"}, http.StatusBadRequest},
		{"unknown field", "/api/items/" + itemID + "/highlights", map[string]any{"quote": "Every window glows.", "colour": "teal"}, http.StatusBadRequest},
		{"not an object", "/api/items/" + itemID + "/highlights", []string{"quote"}, http.StatusBadRequest},
		{"missing item", "/api/items/no-such-item/highlights", map[string]any{"quote": "Every window glows."}, http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := itemsRequest(h, http.MethodPost, tc.target, tc.body)
			if rec.Code != tc.want {
				t.Fatalf("status = %d (body %s), want %d", rec.Code, rec.Body.String(), tc.want)
			}
		})
	}

	t.Run("a soft-deleted item takes no highlights", func(t *testing.T) {
		deletedID, deletedText := articleItem(t, h, library, articleMD)
		del := itemsRequest(h, http.MethodDelete, "/api/items/"+deletedID, nil)
		if del.Code != http.StatusNoContent {
			t.Fatalf("DELETE item = %d", del.Code)
		}
		rec := itemsRequest(h, http.MethodPost, "/api/items/"+deletedID+"/highlights", selection(t, deletedText, "Every window glows.", 0))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("POST to a deleted item = %d (body %s), want 404", rec.Code, rec.Body.String())
		}
		rec = itemsRequest(h, http.MethodGet, "/api/items/"+deletedID+"/highlights", nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET on a deleted item = %d (body %s), want 404", rec.Code, rec.Body.String())
		}
	})
}

func TestListHighlightsOverHTTP(t *testing.T) {
	h, library := itemsHandler(t)
	itemID, text := articleItem(t, h, library, articleMD)

	placed := selection(t, text, "the lamp is lit.", 2)
	rec := itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/highlights", placed)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST placed = %d (body %s)", rec.Code, rec.Body.String())
	}
	placedID := decodeHighlight(t, rec.Body.Bytes()).ID

	rec = itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/highlights", map[string]any{"quote": "never was in the text"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST detached = %d (body %s)", rec.Code, rec.Body.String())
	}
	detachedID := decodeHighlight(t, rec.Body.Bytes()).ID

	if err := library.ReplaceImportedHighlights(context.Background(), itemID, []string{"an imported quote"}); err != nil {
		t.Fatalf("ReplaceImportedHighlights: %v", err)
	}

	rec = itemsRequest(h, http.MethodGet, "/api/items/"+itemID+"/highlights", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET list = %d (body %s)", rec.Code, rec.Body.String())
	}
	list := decodeHighlightList(t, rec.Body.Bytes())
	if len(list) != 3 {
		t.Fatalf("list = %d highlights, want 3: %+v", len(list), list)
	}

	var sawPlaced, sawDetached, sawImported bool
	for _, hl := range list {
		switch hl.ID {
		case placedID:
			sawPlaced = true
			if hl.Detached || hl.Start == nil || hl.End == nil {
				t.Fatalf("placed highlight = %+v", hl)
			}
			runes := []rune(text)
			if got := string(runes[*hl.Start:*hl.End]); got != "the lamp is lit." {
				t.Fatalf("span holds %q", got)
			}
			// Ordinal 2 is the third occurrence, in the last paragraph.
			if *hl.Start <= len([]rune(text[:strings.Index(text, "At night")]))-1 {
				t.Fatalf("ordinal 2 resolved to rune %d, before the last paragraph", *hl.Start)
			}
		case detachedID:
			sawDetached = true
			if !hl.Detached || hl.Reason == "" || hl.Start != nil {
				t.Fatalf("detached highlight = %+v", hl)
			}
		default:
			sawImported = true
			if !hl.Imported || hl.Detached || hl.Start != nil || hl.Reason != "" {
				t.Fatalf("imported highlight = %+v", hl)
			}
			if hl.Quote != "an imported quote" || hl.Color != "amber" || hl.Note != "" {
				t.Fatalf("imported highlight invented fields: %+v", hl)
			}
		}
	}
	if !sawPlaced || !sawDetached || !sawImported {
		t.Fatalf("list is missing a kind: placed=%v detached=%v imported=%v", sawPlaced, sawDetached, sawImported)
	}
}

func TestUpdateHighlightOverHTTP(t *testing.T) {
	h, library := itemsHandler(t)
	itemID, text := articleItem(t, h, library, articleMD)
	rec := itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/highlights", selection(t, text, "Every window glows.", 0))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d (body %s)", rec.Code, rec.Body.String())
	}
	h1 := decodeHighlight(t, rec.Body.Bytes())

	t.Run("note and colour persist", func(t *testing.T) {
		rec := itemsRequest(h, http.MethodPatch, "/api/highlights/"+h1.ID, map[string]any{"note": "the last line", "color": "magenta"})
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH = %d (body %s)", rec.Code, rec.Body.String())
		}
		got := decodeHighlight(t, rec.Body.Bytes())
		if got.Note != "the last line" || got.Color != "magenta" {
			t.Fatalf("updated = %+v", got)
		}
		if got.Start == nil || got.End == nil {
			t.Fatalf("update response lost the span: %+v", got)
		}

		// Clears the note, leaves the colour.
		rec = itemsRequest(h, http.MethodPatch, "/api/highlights/"+h1.ID, map[string]any{"note": ""})
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH clear = %d (body %s)", rec.Code, rec.Body.String())
		}
		got = decodeHighlight(t, rec.Body.Bytes())
		if got.Note != "" || got.Color != "magenta" {
			t.Fatalf("after clearing note: %+v", got)
		}

		// And it is what the list returns afterwards.
		rec = itemsRequest(h, http.MethodGet, "/api/items/"+itemID+"/highlights", nil)
		list := decodeHighlightList(t, rec.Body.Bytes())
		if len(list) != 1 || list[0].Note != "" || list[0].Color != "magenta" {
			t.Fatalf("list after update = %+v", list)
		}
	})

	t.Run("rejections", func(t *testing.T) {
		if rec := itemsRequest(h, http.MethodPatch, "/api/highlights/"+h1.ID, map[string]any{"color": "puce"}); rec.Code != http.StatusBadRequest {
			t.Fatalf("bad colour = %d (body %s), want 400", rec.Code, rec.Body.String())
		}
		if rec := itemsRequest(h, http.MethodPatch, "/api/highlights/"+h1.ID, map[string]any{"colour": "teal"}); rec.Code != http.StatusBadRequest {
			t.Fatalf("unknown field = %d (body %s), want 400", rec.Code, rec.Body.String())
		}
		if rec := itemsRequest(h, http.MethodPatch, "/api/highlights/no-such-highlight", map[string]any{"note": "x"}); rec.Code != http.StatusNotFound {
			t.Fatalf("missing highlight = %d (body %s), want 404", rec.Code, rec.Body.String())
		}
	})
}

func TestDeleteHighlightOverHTTP(t *testing.T) {
	h, library := itemsHandler(t)
	itemID, text := articleItem(t, h, library, articleMD)
	rec := itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/highlights", selection(t, text, "the gulls sit on the railings", 0))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d (body %s)", rec.Code, rec.Body.String())
	}
	id := decodeHighlight(t, rec.Body.Bytes()).ID

	rec = itemsRequest(h, http.MethodDelete, "/api/highlights/"+id, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d (body %s), want 204", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("204 carried a body: %s", rec.Body.String())
	}

	rec = itemsRequest(h, http.MethodGet, "/api/items/"+itemID+"/highlights", nil)
	if list := decodeHighlightList(t, rec.Body.Bytes()); len(list) != 0 {
		t.Fatalf("the highlight is still listed: %+v", list)
	}
	if rec := itemsRequest(h, http.MethodDelete, "/api/highlights/"+id, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("second DELETE = %d (body %s), want 404", rec.Code, rec.Body.String())
	}
}

func TestHighlightRoutesRefuseOtherMethods(t *testing.T) {
	h, library := itemsHandler(t)
	itemID, _ := articleItem(t, h, library, articleMD)

	cases := []struct {
		method, target, allow string
	}{
		{http.MethodPut, "/api/items/" + itemID + "/highlights", "GET, POST"},
		{http.MethodDelete, "/api/items/" + itemID + "/highlights", "GET, POST"},
		{http.MethodPost, "/api/highlights/some-id", "PATCH, DELETE"},
		{http.MethodGet, "/api/highlights/some-id", "PATCH, DELETE"},
	}
	for _, tc := range cases {
		rec := itemsRequest(h, tc.method, tc.target, nil)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s = %d, want 405", tc.method, tc.target, rec.Code)
		}
		if got := rec.Header().Get("Allow"); got != tc.allow {
			t.Fatalf("%s %s Allow = %q, want %q", tc.method, tc.target, got, tc.allow)
		}
	}

	for _, target := range []string{"/api/highlights/", "/api/highlights/a/b"} {
		if rec := itemsRequest(h, http.MethodDelete, target, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("DELETE %s = %d, want 404", target, rec.Code)
		}
	}
}

func TestHighlightRoutesNeedTheLibrary(t *testing.T) {
	cfg := testConfig(t)
	h := New(cfg, nil, testAssets()).Handler()
	for _, tc := range []struct{ method, target string }{
		{http.MethodGet, "/api/items/x/highlights"},
		{http.MethodPatch, "/api/highlights/x"},
	} {
		rec := itemsRequest(h, tc.method, tc.target, nil)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s without a library = %d, want 503", tc.method, tc.target, rec.Code)
		}
	}
}

// The reader paints spans from the list, so the list's offsets must be against
// the same text the reader endpoint serves. That text comes from the same
// renderer; this pins the two together.
func TestHighlightSpanMatchesTheReaderText(t *testing.T) {
	h, library := itemsHandler(t)
	itemID, text := articleItem(t, h, library, articleMD)
	quote := "past the breakwater"
	rec := itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/highlights", selection(t, text, quote, 0))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d (body %s)", rec.Code, rec.Body.String())
	}
	got := decodeHighlight(t, rec.Body.Bytes())
	if got.Start == nil || got.End == nil {
		t.Fatalf("no span: %+v", got)
	}
	runes := []rune(extract.RenderReader(articleMD).Text)
	if string(runes[*got.Start:*got.End]) != quote {
		t.Fatalf("span holds %q, want %q", string(runes[*got.Start:*got.End]), quote)
	}
	if got.Quote != quote {
		t.Fatalf("quote = %q", got.Quote)
	}
}
