// Reader highlights (phase 8): the selection the reader sends becomes an
// anchored row, the item page lists them with where each sits in the item's
// current text, the annotation editor edits note and colour, and deleting is
// explicit. A quote that is no longer in the text is stored detached and said
// so in the response — never refused, never guessed onto another sentence.
package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/extract"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

type highlightDTO struct {
	ID     string               `json:"id"`
	ItemID string               `json:"itemId"`
	Quote  string               `json:"quote"`
	Note   string               `json:"note"`
	Color  model.HighlightColor `json:"color"`
	// Detached is a reader highlight that could not be placed in the current
	// text; Reason says why in one line and it is shown separately, never
	// painted over a guessed span.
	Detached bool `json:"detached"`
	// Imported is a highlight the importer stored: a quote with no reader
	// anchor to place yet.
	Imported bool   `json:"imported,omitempty"`
	Reason   string `json:"reason,omitempty"`
	// Start and End are rune offsets into the reader text, present only when
	// the highlight is placed.
	Start     *int      `json:"start,omitempty"`
	End       *int      `json:"end,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

type highlightListResponse struct {
	Highlights []highlightDTO `json:"highlights"`
}

type highlightResponse struct {
	Highlight highlightDTO `json:"highlight"`
}

func toHighlightDTO(view store.HighlightView) highlightDTO {
	dto := highlightDTO{
		ID:        view.Highlight.ID,
		ItemID:    view.Highlight.ItemID,
		Quote:     view.Highlight.Quote,
		Note:      view.Highlight.Note,
		Color:     view.Highlight.Color,
		Imported:  view.Imported,
		Detached:  !view.Matched && !view.Imported,
		Reason:    view.Reason,
		CreatedAt: view.Highlight.CreatedAt,
	}
	if view.Matched {
		start, end := view.Start, view.End
		dto.Start, dto.End = &start, &end
	}
	return dto
}

// highlightItem reads the item a highlight request is about. A missing or
// soft-deleted item is a 404; the caller stops when this is false.
func (s *Server) highlightItem(w http.ResponseWriter, r *http.Request, itemID string) (model.Item, bool) {
	item, err := s.library.GetItem(r.Context(), itemID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such item")
		return model.Item{}, false
	case err != nil:
		s.log.Error("reading an item for its highlights", "error", err, "id", itemID)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return model.Item{}, false
	case item.DeletedAt != nil:
		writeError(w, http.StatusNotFound, "no such item")
		return model.Item{}, false
	}
	return item, true
}

// itemHighlights serves /api/items/{id}/highlights: GET lists, POST creates.
func (s *Server) itemHighlights(w http.ResponseWriter, r *http.Request, itemID string) {
	switch r.Method {
	case http.MethodGet:
		s.listHighlights(w, r, itemID)
	case http.MethodPost:
		s.createHighlight(w, r, itemID)
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) listHighlights(w http.ResponseWriter, r *http.Request, itemID string) {
	item, ok := s.highlightItem(w, r, itemID)
	if !ok {
		return
	}
	highlights, err := s.library.HighlightsForItem(r.Context(), itemID)
	if err != nil {
		s.log.Error("listing highlights", "error", err, "item", itemID)
		writeError(w, http.StatusInternalServerError, "could not read the highlights")
		return
	}
	reader := extract.RenderReader(item.ContentMD)
	views := store.ResolveHighlights(reader.Text, highlights)
	out := make([]highlightDTO, 0, len(views))
	for _, view := range views {
		out = append(out, toHighlightDTO(view))
	}
	writeJSON(w, http.StatusOK, highlightListResponse{Highlights: out})
}

func (s *Server) createHighlight(w http.ResponseWriter, r *http.Request, itemID string) {
	var req struct {
		Quote   string               `json:"quote"`
		Prefix  string               `json:"prefix"`
		Suffix  string               `json:"suffix"`
		Ordinal int                  `json:"ordinal"`
		Color   model.HighlightColor `json:"color"`
		Note    string               `json:"note"`
		Lang    string               `json:"lang"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	created, err := s.library.CreateHighlight(r.Context(), itemID, store.HighlightInput{
		Quote:   req.Quote,
		Prefix:  req.Prefix,
		Suffix:  req.Suffix,
		Ordinal: req.Ordinal,
		Color:   req.Color,
		Note:    req.Note,
		Lang:    req.Lang,
	})
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such item")
		return
	case errors.Is(err, store.ErrEmptyHighlightQuote):
		writeError(w, http.StatusBadRequest, "a highlight needs a quote")
		return
	case errors.Is(err, store.ErrUnknownHighlightColor):
		writeError(w, http.StatusBadRequest, "a highlight colour is amber, magenta, teal or blue")
		return
	case err != nil:
		s.log.Error("saving a highlight", "error", err, "item", itemID)
		writeError(w, http.StatusInternalServerError, "could not save the highlight")
		return
	}
	s.writeHighlight(w, r, created, http.StatusCreated)
}

// writeHighlight answers with one highlight resolved against its item's
// current text, the same shape the list returns.
func (s *Server) writeHighlight(w http.ResponseWriter, r *http.Request, h model.Highlight, status int) {
	item, err := s.library.GetItem(r.Context(), h.ItemID)
	if err != nil {
		s.log.Error("reading an item for a highlight response", "error", err, "id", h.ItemID)
		writeError(w, http.StatusInternalServerError, "the highlight was saved but the item could not be read")
		return
	}
	reader := extract.RenderReader(item.ContentMD)
	view := store.ResolveHighlights(reader.Text, []model.Highlight{h})[0]
	writeJSON(w, status, highlightResponse{Highlight: toHighlightDTO(view)})
}

// highlightByPath serves /api/highlights/{id}: PATCH edits note and colour,
// DELETE removes it.
func (s *Server) highlightByPath(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/highlights/")
	if id == "" || strings.Contains(id, "/") {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	switch r.Method {
	case http.MethodPatch:
		s.updateHighlight(w, r, id)
	case http.MethodDelete:
		s.deleteHighlight(w, r, id)
	default:
		w.Header().Set("Allow", "PATCH, DELETE")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) updateHighlight(w http.ResponseWriter, r *http.Request, id string) {
	var req struct {
		Note  *string               `json:"note"`
		Color *model.HighlightColor `json:"color"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	updated, err := s.library.UpdateHighlight(r.Context(), id, store.HighlightPatch{Note: req.Note, Color: req.Color})
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such highlight")
		return
	case errors.Is(err, store.ErrUnknownHighlightColor):
		writeError(w, http.StatusBadRequest, "a highlight colour is amber, magenta, teal or blue")
		return
	case err != nil:
		s.log.Error("updating a highlight", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not update the highlight")
		return
	}
	s.writeHighlight(w, r, updated, http.StatusOK)
}

func (s *Server) deleteHighlight(w http.ResponseWriter, r *http.Request, id string) {
	err := s.library.DeleteHighlight(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such highlight")
	case err != nil:
		s.log.Error("deleting a highlight", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not delete the highlight")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
