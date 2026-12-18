// Explicit item-page actions (plans/17): Fetch again and Summarize again force
// a page the queue already called ready back through the pipeline. Hand-edited
// fields stay protected by the same rule every other enrich pass uses.
package httpapi

import (
	"errors"
	"net/http"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

func (s *Server) forceFetch(w http.ResponseWriter, r *http.Request, id string) {
	s.forceItem(w, r, id, model.QueueModeFetch)
}

func (s *Server) forceSummarize(w http.ResponseWriter, r *http.Request, id string) {
	s.forceItem(w, r, id, model.QueueModeSummarize)
}

func (s *Server) forceItem(w http.ResponseWriter, r *http.Request, id, mode string) {
	if !s.requireLibrary(w) {
		return
	}
	item, _, err := s.library.ForceItem(r.Context(), id, mode)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such item")
	case errors.Is(err, store.ErrDeletedItem):
		writeError(w, http.StatusConflict, "restore this item before reading it again")
	case errors.Is(err, store.ErrImageText):
		writeError(w, http.StatusUnprocessableEntity, "this picture has no page or text to read yet")
	case err != nil:
		s.log.Error("forcing an item", "error", err, "id", id, "mode", mode)
		writeError(w, http.StatusInternalServerError, "could not queue the item")
	default:
		writeJSON(w, http.StatusOK, itemResponse{Item: s.detail(r, item)})
	}
}
