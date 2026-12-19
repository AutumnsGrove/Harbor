// The reader (phase 8): one article's extracted text rendered for reading,
// the normalised text its highlights are anchored in, and those highlights
// placed in it. The browser renders the sanitised HTML with `{@html}` and
// paints the spans by offset; it never sees the raw Markdown.
package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/extract"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

// readerItemDTO is what the reader page needs to say what it is showing: no
// tags, no details, nothing the article view does not print.
type readerItemDTO struct {
	ID      string     `json:"id"`
	Title   string     `json:"title"`
	URL     *string    `json:"url,omitempty"`
	Kind    model.Kind `json:"kind"`
	SavedAt time.Time  `json:"savedAt"`
}

type readerResponse struct {
	Item readerItemDTO `json:"item"`

	// HTML is sanitised reader HTML with a data-block id on each top-level
	// block; Text is the normalised plain text the highlights are anchored in
	// and Hash is its extraction version.
	HTML   string `json:"html"`
	Text   string `json:"text"`
	Hash   string `json:"hash"`
	Blocks int    `json:"blocks"`

	// Highlightable is true only when this piece can carry highlights:
	// articles with extracted text. PDFs and other pieces are view-only in v1.
	Highlightable bool `json:"highlightable"`

	// Listen is true when the article can be read aloud here: the piece is
	// highlightable and a Glimmer service is configured. When it is false the
	// reader shows no Listen control at all.
	Listen bool `json:"listen"`

	// Highlights is the item's highlights placed against Text (matched spans,
	// detached with a reason, or imported with no span).
	Highlights []highlightDTO `json:"highlights"`
}

// readable reports whether an item has a reader worth opening: an article
// whose extraction wrote text. This is the same rule the reader endpoint and
// the item page's Read link use, so the two cannot disagree.
func readable(item model.Item) bool {
	return item.Kind == model.KindArticle && strings.TrimSpace(item.ContentMD) != ""
}

func (s *Server) reader(w http.ResponseWriter, r *http.Request, itemID string) {
	item, ok := s.highlightItem(w, r, itemID)
	if !ok {
		return
	}
	response := readerResponse{
		Item: readerItemDTO{
			ID:      item.ID,
			Title:   item.Title,
			URL:     item.URL,
			Kind:    item.Kind,
			SavedAt: item.SavedAt,
		},
		Highlightable: readable(item),
		Listen:        readable(item) && s.glimmer != nil,
		Highlights:    []highlightDTO{},
	}
	if response.Highlightable {
		render := extract.RenderReader(item.ContentMD)
		response.HTML = render.HTML
		response.Text = render.Text
		response.Hash = render.Hash
		response.Blocks = render.Blocks

		highlights, err := s.library.HighlightsForItem(r.Context(), itemID)
		if err != nil {
			s.log.Error("listing highlights for the reader", "error", err, "item", itemID)
			writeError(w, http.StatusInternalServerError, "could not read the highlights")
			return
		}
		for _, view := range store.ResolveHighlights(render.Text, highlights) {
			response.Highlights = append(response.Highlights, toHighlightDTO(view))
		}
	}
	writeJSON(w, http.StatusOK, response)
}
