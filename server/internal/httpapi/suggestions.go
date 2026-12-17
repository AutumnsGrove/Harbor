// Space suggestions: list the pending ideas, accept one (creating the auto
// Space under the user's own name) or dismiss one (remembered by fingerprint).
package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

type suggestionDTO struct {
	ID    string          `json:"id"`
	Label string          `json:"label"`
	Rule  json.RawMessage `json:"rule"`
}

type suggestionListResponse struct {
	Suggestions []suggestionDTO `json:"suggestions"`
}

func (s *Server) suggestionsCollection(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	suggestions, err := s.library.PendingSuggestions(r.Context())
	if err != nil {
		s.log.Error("listing Space suggestions", "error", err)
		writeError(w, http.StatusInternalServerError, "could not read suggestions")
		return
	}
	out := make([]suggestionDTO, 0, len(suggestions))
	for _, sg := range suggestions {
		rule := json.RawMessage(sg.RuleJSON)
		if !json.Valid(rule) {
			rule = json.RawMessage("{}")
		}
		out = append(out, suggestionDTO{ID: sg.ID, Label: sg.Label, Rule: rule})
	}
	writeJSON(w, http.StatusOK, suggestionListResponse{Suggestions: out})
}

func (s *Server) suggestionByPath(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/suggestions/")
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[0] == "" {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	id, action := parts[0], parts[1]
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	switch action {
	case "dismiss":
		err := s.library.DismissSuggestion(r.Context(), id)
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "no such suggestion")
		case err != nil:
			s.log.Error("dismissing a Space suggestion", "error", err, "id", id)
			writeError(w, http.StatusInternalServerError, "could not dismiss the suggestion")
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	case "accept":
		var req struct {
			Name string `json:"name"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		if strings.TrimSpace(req.Name) == "" {
			writeError(w, http.StatusBadRequest, "a Space needs a name")
			return
		}
		space, err := s.library.AcceptSuggestion(r.Context(), id, strings.TrimSpace(req.Name))
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "no such suggestion")
		case err != nil:
			s.log.Error("accepting a Space suggestion", "error", err, "id", id)
			writeError(w, http.StatusInternalServerError, "could not accept the suggestion")
		default:
			count, err := s.spaceResolver().Count(r.Context(), space)
			if err != nil {
				s.log.Warn("counting a suggested Space", "error", err, "space", space.ID)
			}
			writeJSON(w, http.StatusCreated, spaceResponse{Space: toSpaceDTO(space, count)})
		}
	default:
		writeError(w, http.StatusNotFound, "not found")
	}
}
