// The tag manager (phase 9): list with counts, rename, merge and delete, plus
// the manual tag edit on an item (which goes through the same write path as the
// composer and the importer).
package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

type tagDTO struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type tagListResponse struct {
	Tags []tagDTO `json:"tags"`
}

type tagResponse struct {
	Tag tagDTO `json:"tag"`
}

func (s *Server) tagsCollection(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	counts, err := s.library.TagCounts(r.Context())
	if err != nil {
		s.log.Error("listing tags", "error", err)
		writeError(w, http.StatusInternalServerError, "could not read tags")
		return
	}
	out := make([]tagDTO, 0, len(counts))
	for _, tc := range counts {
		out = append(out, tagDTO{ID: tc.ID, Name: tc.Name, Count: tc.Count})
	}
	writeJSON(w, http.StatusOK, tagListResponse{Tags: out})
}

func parseTagID(raw string) (int64, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	return id, err == nil && id > 0
}

func (s *Server) tagByPath(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/tags/")
	parts := strings.Split(rest, "/")
	id, ok := parseTagID(parts[0])
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	switch {
	case len(parts) == 1:
		switch r.Method {
		case http.MethodPatch:
			s.renameTag(w, r, id)
		case http.MethodDelete:
			s.deleteTag(w, r, id)
		default:
			w.Header().Set("Allow", "PATCH, DELETE")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	case len(parts) == 2 && parts[1] == "merge":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.mergeTag(w, r, id)
	default:
		writeError(w, http.StatusNotFound, "not found")
	}
}

func (s *Server) renameTag(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "a tag needs a name")
		return
	}
	tag, err := s.library.RenameTag(r.Context(), id, req.Name)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such tag")
	case errors.Is(err, store.ErrTagExists):
		writeError(w, http.StatusConflict, "a tag with that name already exists — merge into it instead")
	case err != nil:
		s.log.Error("renaming a tag", "error", err, "tag", id)
		writeError(w, http.StatusInternalServerError, "could not rename the tag")
	default:
		count, err := s.library.TagCount(r.Context(), tag.ID)
		if err != nil {
			// The rename landed; a count that cannot be read must not turn that
			// into an error response.
			s.log.Warn("counting a renamed tag", "error", err, "tag", tag.ID)
		}
		writeJSON(w, http.StatusOK, tagResponse{Tag: tagDTO{ID: tag.ID, Name: tag.Name, Count: count}})
	}
}

func (s *Server) mergeTag(w http.ResponseWriter, r *http.Request, fromID int64) {
	var req struct {
		Into int64 `json:"into"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Into <= 0 {
		writeError(w, http.StatusBadRequest, "into is required")
		return
	}
	err := s.library.MergeTag(r.Context(), fromID, req.Into)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such tag")
	case errors.Is(err, store.ErrTagSelfMerge):
		writeError(w, http.StatusBadRequest, "a tag cannot be merged into itself")
	default:
		s.log.Error("merging tags", "error", err, "from", fromID, "into", req.Into)
		writeError(w, http.StatusInternalServerError, "could not merge the tags")
	}
}

func (s *Server) deleteTag(w http.ResponseWriter, r *http.Request, id int64) {
	err := s.library.DeleteTag(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such tag")
	case err != nil:
		s.log.Error("deleting a tag", "error", err, "tag", id)
		writeError(w, http.StatusInternalServerError, "could not delete the tag")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
