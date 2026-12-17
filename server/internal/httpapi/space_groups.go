// Space groups: the user-named headings on the Spaces list and the desktop
// drawer (plans/14-quiet-chrome.md). A group delete moves its Spaces to the
// first remaining group and never deletes a Space.
package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

// spaceGroupsCollection is GET/POST /api/space-groups.
func (s *Server) spaceGroupsCollection(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		groups, err := s.library.ListSpaceGroups(r.Context())
		if err != nil {
			s.log.Error("listing Space groups", "error", err)
			writeError(w, http.StatusInternalServerError, "could not read Space groups")
			return
		}
		writeJSON(w, http.StatusOK, spaceGroupsResponse{Groups: toSpaceGroupDTOs(groups)})
	case http.MethodPost:
		var req struct {
			Name string `json:"name"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		if strings.TrimSpace(req.Name) == "" {
			writeError(w, http.StatusBadRequest, "a group needs a name")
			return
		}
		group, err := s.library.CreateSpaceGroup(r.Context(), req.Name)
		if err != nil {
			s.log.Error("creating a Space group", "error", err)
			writeError(w, http.StatusBadRequest, "could not create the group: "+err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, spaceGroupResponse{Group: toSpaceGroupDTO(group)})
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// spaceGroupByPath is PATCH/DELETE /api/space-groups/{id}.
func (s *Server) spaceGroupByPath(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/space-groups/"), "/")
	if id == "" || strings.Contains(id, "/") {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	switch r.Method {
	case http.MethodPatch:
		var req struct {
			Name     *string `json:"name"`
			Position *int    `json:"position"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		if req.Name == nil && req.Position == nil {
			writeError(w, http.StatusBadRequest, "nothing to change")
			return
		}
		group, err := s.library.UpdateSpaceGroup(r.Context(), id, store.SpaceGroupPatch{Name: req.Name, Position: req.Position})
		switch {
		case errors.Is(err, store.ErrSpaceGroupNotFound):
			writeError(w, http.StatusNotFound, "no such Space group")
		case err != nil:
			s.log.Error("updating a Space group", "error", err, "group", id)
			writeError(w, http.StatusBadRequest, err.Error())
		default:
			writeJSON(w, http.StatusOK, spaceGroupResponse{Group: toSpaceGroupDTO(group)})
		}
	case http.MethodDelete:
		err := s.library.DeleteSpaceGroup(r.Context(), id)
		switch {
		case errors.Is(err, store.ErrSpaceGroupNotFound):
			writeError(w, http.StatusNotFound, "no such Space group")
		case err != nil:
			s.log.Error("deleting a Space group", "error", err, "group", id)
			writeError(w, http.StatusInternalServerError, "could not delete the Space group")
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	default:
		w.Header().Set("Allow", "PATCH, DELETE")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
