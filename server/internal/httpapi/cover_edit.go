// PUT and DELETE /api/items/{id}/cover: the person's own picture for an item
// (phase 16). An upload is type-sniffed and size-capped like a fetched cover; a
// pasted address is fetched by Harbor itself through the guarded fetcher, so a
// private address or a non-image is refused here and never stored.
package httpapi

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/AutumnsGrove/Harbor/server/internal/cover"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

func (s *Server) replaceCover(w http.ResponseWriter, r *http.Request, id string) {
	if s.covers == nil {
		writeError(w, http.StatusServiceUnavailable, "pictures are not available right now")
		return
	}
	item, err := s.library.GetItem(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such item")
		return
	}
	if err != nil {
		s.log.Error("reading an item for its picture", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return
	}

	ref, ok := s.storeCover(w, r)
	if !ok {
		return
	}
	custom := store.CoverCustom
	updated, err := s.library.UpdateItem(r.Context(), id, store.ItemPatch{CoverSource: &custom, CoverKey: ref})
	if err != nil {
		s.log.Error("saving a picture", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not save the picture")
		return
	}
	s.dropReplacedCover(r.Context(), item, ref)
	writeJSON(w, http.StatusOK, itemResponse{Item: s.detail(r, updated)})
}

// storeCover reads the request into the cover store and returns its ref. It
// writes the error response itself.
func (s *Server) storeCover(w http.ResponseWriter, r *http.Request) (string, bool) {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType == "application/json" {
		var req struct {
			URL string `json:"url"`
		}
		if !decodeJSON(w, r, &req) {
			return "", false
		}
		address := strings.TrimSpace(req.URL)
		if address == "" {
			writeError(w, http.StatusBadRequest, "paste the address of an image")
			return "", false
		}
		if _, err := s.covers.Get(r.Context(), address); err != nil {
			s.log.Debug("picture address refused", "error", err)
			writeCoverError(w, err)
			return "", false
		}
		return address, true
	}

	r.Body = http.MaxBytesReader(w, r.Body, cover.MaxBytes+1)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "that picture is too large")
		return "", false
	}
	ref, err := s.covers.Put(body)
	if err != nil {
		writeCoverError(w, err)
		return "", false
	}
	return ref, true
}

func writeCoverError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, cover.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "that picture is too large")
	case errors.Is(err, cover.ErrNoImage):
		writeError(w, http.StatusUnsupportedMediaType, "that is not a picture Harbor can use (PNG, JPEG, GIF, WebP or AVIF)")
	default:
		writeError(w, http.StatusUnprocessableEntity, "Harbor could not fetch that picture")
	}
}

func (s *Server) removeCover(w http.ResponseWriter, r *http.Request, id string) {
	item, err := s.library.GetItem(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such item")
		return
	}
	if err != nil {
		s.log.Error("reading an item for its picture", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return
	}
	none := store.CoverNone
	updated, err := s.library.UpdateItem(r.Context(), id, store.ItemPatch{CoverSource: &none})
	if err != nil {
		s.log.Error("removing a picture", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not remove the picture")
		return
	}
	s.dropReplacedCover(r.Context(), item, "")
	writeJSON(w, http.StatusOK, itemResponse{Item: s.detail(r, updated)})
}

// dropReplacedCover deletes the person's previous picture from the cover store
// once nothing wears it, so replaced objects do not pile up.
func (s *Server) dropReplacedCover(ctx context.Context, before model.Item, keep string) {
	old := before.CoverKey
	if s.covers == nil || before.CoverSource != store.CoverCustom || old == "" || old == keep {
		return
	}
	if used, err := s.library.CoverKeyInUse(ctx, old, before.ID); err != nil || used {
		return
	}
	s.covers.Remove(old)
}
