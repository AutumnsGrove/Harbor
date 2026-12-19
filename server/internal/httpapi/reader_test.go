package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/extract"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

type readerBody struct {
	Item struct {
		ID    string     `json:"id"`
		Title string     `json:"title"`
		URL   *string    `json:"url"`
		Kind  model.Kind `json:"kind"`
	} `json:"item"`
	HTML          string          `json:"html"`
	Text          string          `json:"text"`
	Hash          string          `json:"hash"`
	Blocks        int             `json:"blocks"`
	Highlightable bool            `json:"highlightable"`
	Listen        bool            `json:"listen"`
	Highlights    []highlightBody `json:"highlights"`
}

func TestReaderEndpoint(t *testing.T) {
	h, library := itemsHandler(t)
	itemID, text := articleItem(t, h, library, articleMD)

	rec := itemsRequest(h, http.MethodGet, "/api/items/"+itemID+"/reader", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET reader = %d (body %s)", rec.Code, rec.Body.String())
	}
	var body readerBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("reader response is not JSON: %v", err)
	}
	if !body.Highlightable {
		t.Fatal("an article with extracted text is not highlightable")
	}
	if body.Item.ID != itemID || body.Item.Kind != model.KindArticle || body.Item.Title == "" {
		t.Fatalf("item = %+v", body.Item)
	}
	rendered := extract.RenderReader(articleMD)
	if body.HTML != rendered.HTML {
		t.Fatalf("html differs from RenderReader")
	}
	if body.Text != rendered.Text || body.Text != text {
		t.Fatalf("text = %q, want the reader's normalised text %q", body.Text, text)
	}
	if body.Hash != rendered.Hash {
		t.Fatalf("hash = %q, want %q", body.Hash, rendered.Hash)
	}
	if body.Blocks != rendered.Blocks {
		t.Fatalf("blocks = %d, want %d", body.Blocks, rendered.Blocks)
	}
	if body.Highlights == nil || len(body.Highlights) != 0 {
		t.Fatalf("highlights = %v, want an empty list", body.Highlights)
	}

	// A highlight created through the API comes back in the reader, placed on
	// the reader's own text.
	post := itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/highlights", selection(t, text, "the gulls sit on the railings", 0))
	if post.Code != http.StatusCreated {
		t.Fatalf("POST highlight = %d (body %s)", post.Code, post.Body.String())
	}
	placed := decodeHighlight(t, post.Body.Bytes())

	rec = itemsRequest(h, http.MethodGet, "/api/items/"+itemID+"/reader", nil)
	body = readerBody{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Highlights) != 1 {
		t.Fatalf("reader returned %d highlights, want 1", len(body.Highlights))
	}
	got := body.Highlights[0]
	if got.ID != placed.ID || got.Detached || got.Start == nil || got.End == nil {
		t.Fatalf("highlight = %+v", got)
	}
	runes := []rune(body.Text)
	if span := string(runes[*got.Start:*got.End]); span != "the gulls sit on the railings" {
		t.Fatalf("span holds %q", span)
	}
	if got.Color != "amber" {
		t.Fatalf("colour = %q", got.Color)
	}
}

func TestReaderViewOnly(t *testing.T) {
	h, library := itemsHandler(t)

	t.Run("a PDF is view-only", func(t *testing.T) {
		saved := saveItem(t, h, map[string]any{"url": "https://example.com/paper/" + t.Name()})
		if _, _, err := library.ApplyEnrichment(context.Background(), saved.Item.ID, store.Enrichment{
			Kind:        model.KindPaper,
			ContentMD:   "the text layer of a paper",
			ContentText: "the text layer of a paper",
		}); err != nil {
			t.Fatalf("ApplyEnrichment: %v", err)
		}
		rec := itemsRequest(h, http.MethodGet, "/api/items/"+saved.Item.ID+"/reader", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET reader = %d (body %s)", rec.Code, rec.Body.String())
		}
		var body readerBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Highlightable {
			t.Fatal("a PDF came back highlightable")
		}
		if body.HTML != "" || body.Text != "" || len(body.Highlights) != 0 {
			t.Fatalf("a view-only piece carried reader content: %+v", body)
		}
	})

	t.Run("an article not yet read has no reader", func(t *testing.T) {
		saved := saveItem(t, h, map[string]any{"url": "https://example.com/unread/" + t.Name()})
		rec := itemsRequest(h, http.MethodGet, "/api/items/"+saved.Item.ID+"/reader", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET reader = %d", rec.Code)
		}
		var body readerBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Highlightable || body.HTML != "" {
			t.Fatalf("an unread article carried reader content: %+v", body)
		}
	})
}

func TestReaderRejections(t *testing.T) {
	h, library := itemsHandler(t)
	itemID, _ := articleItem(t, h, library, articleMD)

	if rec := itemsRequest(h, http.MethodPost, "/api/items/"+itemID+"/reader", map[string]any{}); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST reader = %d, want 405", rec.Code)
	}
	if rec := itemsRequest(h, http.MethodGet, "/api/items/no-such-item/reader", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing item reader = %d, want 404", rec.Code)
	}

	deletedID, _ := articleItem(t, h, library, articleMD)
	if rec := itemsRequest(h, http.MethodDelete, "/api/items/"+deletedID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE item = %d", rec.Code)
	}
	if rec := itemsRequest(h, http.MethodGet, "/api/items/"+deletedID+"/reader", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("deleted item reader = %d, want 404", rec.Code)
	}
}

// The item page decides whether to offer Read from the item DTO, and the reader
// decides whether to allow highlighting from the same rule; they must agree.
func TestItemReportsReadable(t *testing.T) {
	h, library := itemsHandler(t)
	itemID, _ := articleItem(t, h, library, articleMD)

	rec := itemsRequest(h, http.MethodGet, "/api/items/"+itemID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET item = %d", rec.Code)
	}
	var detail struct {
		Item struct {
			Readable bool `json:"readable"`
		} `json:"item"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if !detail.Item.Readable {
		t.Fatal("an article with extracted text does not report readable")
	}

	saved := saveItem(t, h, map[string]any{"url": "https://example.com/noreader/" + t.Name()})
	rec = itemsRequest(h, http.MethodGet, "/api/items/"+saved.Item.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET item = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), `"readable":true`) {
		t.Fatal("an item with no extraction reports readable")
	}
}
