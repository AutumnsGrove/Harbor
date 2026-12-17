// Bulk actions (phase 9, J3): Delete, Tag, Add to Space and Refresh applied to
// a selection in one transaction. The store owns the atomicity and the caps.
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/purge"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

type bulkResponse struct {
	Changed int `json:"changed"`
}

func (s *Server) bulk(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	var req struct {
		Action  string   `json:"action"`
		IDs     []string `json:"ids"`
		Tags    []string `json:"tags"`
		SpaceID string   `json:"spaceId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	var (
		changed int
		err     error
	)
	switch req.Action {
	case "delete":
		changed, err = s.library.BulkDelete(ctx, req.IDs)
	case "tag":
		if len(req.Tags) == 0 {
			writeError(w, http.StatusBadRequest, "tags are required for a tag action")
			return
		}
		changed, err = s.library.BulkTag(ctx, req.IDs, req.Tags, model.TagSourceManual)
	case "add-to-space":
		if strings.TrimSpace(req.SpaceID) == "" {
			writeError(w, http.StatusBadRequest, "spaceId is required for an add-to-space action")
			return
		}
		changed, err = s.library.BulkAddToSpace(ctx, req.IDs, req.SpaceID)
	case "refresh":
		changed, err = s.library.BulkRefresh(ctx, req.IDs)
	case "purge":
		var result store.PurgeResult
		result, err = s.library.BulkPurge(ctx, req.IDs)
		if err == nil {
			// The commit already recorded the cleanup entries; run them on a
			// context that survives the request so a disconnect does not cancel
			// the Worker call. Anything still left is retried by the daily loop.
			cleanupCtx := context.WithoutCancel(ctx)
			if cleanupErr := purge.Cleanup(cleanupCtx, s.cfg.DataDir, s.objects, s.log, s.library); cleanupErr != nil {
				s.log.Warn("purge cleanup will be retried", "error", cleanupErr)
			}
			changed = result.Deleted
		}
	default:
		writeError(w, http.StatusBadRequest, "action must be delete, tag, add-to-space, refresh or purge")
		return
	}
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, bulkResponse{Changed: changed})
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "one of the items or the Space does not exist")
	case errors.Is(err, store.ErrNotManual):
		writeError(w, http.StatusBadRequest, "only manual Spaces take membership by hand")
	case errors.Is(err, store.ErrEmptyBatch), errors.Is(err, store.ErrBatchTooLarge):
		writeError(w, http.StatusBadRequest, err.Error())
	case err != nil:
		s.log.Error("bulk action", "error", err, "action", req.Action)
		writeError(w, http.StatusInternalServerError, "the bulk action did not complete")
	}
}
