// The archive viewer API (phase 11, plans/11). The Worker writes archive bytes
// straight to R2; the potato never proxies them. These endpoints return a
// short-lived presigned Location (302) or the viewer's metadata, and generate a
// PDF on demand when none is cached yet.
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/store"
	"github.com/AutumnsGrove/Harbor/server/internal/workerclient"
)

// ArchiveClient is the part of the Worker client archives need: presign one
// known R2 key and render on demand (PDF). Tests use a fake.
type ArchiveClient interface {
	Presign(ctx context.Context, key string, download bool) (workerclient.PresignResult, error)
	Render(ctx context.Context, req workerclient.RenderRequest) (workerclient.RenderResult, error)
}

type archiveSummaryDTO struct {
	HTML       bool       `json:"html"`
	Screenshot bool       `json:"screenshot"`
	PDF        bool       `json:"pdf"`
	UpdatedAt  *time.Time `json:"updatedAt,omitempty"`
}

type archiveItemDTO struct {
	ID    string  `json:"id"`
	Title string  `json:"title"`
	URL   *string `json:"url,omitempty"`
}

type archiveResponse struct {
	Item        archiveItemDTO `json:"item"`
	Available   bool           `json:"available"`
	HTML        bool           `json:"html"`
	Screenshot  bool           `json:"screenshot"`
	PDF         bool           `json:"pdf"`
	ContentHash string         `json:"contentHash,omitempty"`
	UpdatedAt   *time.Time     `json:"updatedAt,omitempty"`
}

func (s *Server) archiveSummary(itemID string) *archiveSummaryDTO {
	if s.library == nil {
		return nil
	}
	archive, err := s.library.ArchiveForItem(context.Background(), itemID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		s.log.Warn("reading an item's archive", "item", itemID, "error", err)
		return nil
	}
	if archive.HTMLKey == "" && archive.ScreenshotKey == "" && archive.PDFKey == "" {
		return nil
	}
	updated := archive.UpdatedAt
	return &archiveSummaryDTO{
		HTML:       archive.HTMLKey != "",
		Screenshot: archive.ScreenshotKey != "",
		PDF:        archive.PDFKey != "",
		UpdatedAt:  &updated,
	}
}

func (s *Server) itemArchive(w http.ResponseWriter, r *http.Request, itemID, tail string) {
	switch tail {
	case "":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.archiveInfo(w, r, itemID)
	case "html", "screenshot":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.archiveRedirect(w, r, itemID, tail)
	case "pdf":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.archivePDF(w, r, itemID)
	default:
		writeError(w, http.StatusNotFound, "not found")
	}
}

func (s *Server) archiveInfo(w http.ResponseWriter, r *http.Request, itemID string) {
	item, err := s.library.GetItem(r.Context(), itemID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such item")
		return
	}
	if err != nil {
		s.log.Error("reading an item for its archive", "error", err, "id", itemID)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return
	}
	resp := archiveResponse{
		Item: archiveItemDTO{ID: item.ID, Title: item.Title, URL: item.URL},
	}
	archive, err := s.library.ArchiveForItem(r.Context(), itemID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusOK, resp)
		return
	case err != nil:
		s.log.Error("reading an item's archive", "error", err, "id", itemID)
		writeError(w, http.StatusInternalServerError, "could not read the archive")
		return
	}
	resp.Available = archive.HTMLKey != "" || archive.ScreenshotKey != "" || archive.PDFKey != ""
	resp.HTML = archive.HTMLKey != ""
	resp.Screenshot = archive.ScreenshotKey != ""
	resp.PDF = archive.PDFKey != ""
	resp.ContentHash = archive.ContentHash
	updated := archive.UpdatedAt
	resp.UpdatedAt = &updated
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) archiveRedirect(w http.ResponseWriter, r *http.Request, itemID, kind string) {
	archive, err := s.library.ArchiveForItem(r.Context(), itemID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "this item has no archive")
		return
	}
	if err != nil {
		s.log.Error("reading an item's archive", "error", err, "id", itemID)
		writeError(w, http.StatusInternalServerError, "could not read the archive")
		return
	}
	var key string
	switch kind {
	case "html":
		key = archive.HTMLKey
	case "screenshot":
		key = archive.ScreenshotKey
	case "pdf":
		key = archive.PDFKey
	}
	if key == "" {
		writeError(w, http.StatusNotFound, "that archive part is not available")
		return
	}
	s.redirectToPresigned(w, r, key, kind)
}

func (s *Server) redirectToPresigned(w http.ResponseWriter, r *http.Request, key, kind string) {
	if s.archiveClient == nil {
		writeError(w, http.StatusServiceUnavailable, "archives are not configured")
		return
	}
	download := r.URL.Query().Get("download") == "1"
	signed, err := s.archiveClient.Presign(r.Context(), key, download)
	if err != nil {
		s.log.Error("presigning archive artifact", "kind", kind, "error", err)
		writeError(w, http.StatusBadGateway, "could not open the archive")
		return
	}
	// Redirect only: archive bytes come from R2, never through the potato.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", signed.URL)
	w.WriteHeader(http.StatusFound)
}

// archivePDF serves the cached PDF, or asks the Worker for one on demand once.
// The PDF is cached in the archive row like the HTML and screenshot; a second
// click is an immediate presigned redirect.
func (s *Server) archivePDF(w http.ResponseWriter, r *http.Request, itemID string) {
	archive, err := s.library.ArchiveForItem(r.Context(), itemID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.log.Error("reading an item's archive", "error", err, "id", itemID)
		writeError(w, http.StatusInternalServerError, "could not read the archive")
		return
	}
	if err == nil && archive.PDFKey != "" {
		s.redirectToPresigned(w, r, archive.PDFKey, "pdf")
		return
	}
	if s.archiveClient == nil {
		writeError(w, http.StatusServiceUnavailable, "archives are not configured")
		return
	}
	item, err := s.library.GetItem(r.Context(), itemID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such item")
		return
	}
	if err != nil {
		s.log.Error("reading an item for a PDF", "error", err, "id", itemID)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return
	}
	if item.URL == nil || strings.TrimSpace(*item.URL) == "" {
		writeError(w, http.StatusNotFound, "this item has no page to make a PDF from")
		return
	}
	job, err := s.library.ArchiveJobForItem(r.Context(), itemID)
	if err != nil {
		s.log.Error("reading an item's archive job", "error", err, "id", itemID)
		writeError(w, http.StatusConflict, "this item's archive is not ready; try again")
		return
	}
	result, err := s.archiveClient.Render(r.Context(), workerclient.RenderRequest{
		ItemID: itemID,
		URL:    *item.URL,
		Kinds:  []string{"pdf"},
	})
	if err != nil {
		s.log.Error("rendering a PDF on demand", "error", err, "id", itemID)
		writeError(w, http.StatusBadGateway, "could not make a PDF right now")
		return
	}
	pdf := result.Results["pdf"]
	if !pdf.OK || pdf.Key == "" {
		s.log.Warn("the PDF render did not succeed", "id", itemID, "error", pdf.Error)
		writeError(w, http.StatusBadGateway, "could not make a PDF right now")
		return
	}
	if _, err := s.library.ApplyArchiveResult(r.Context(), itemID, store.ArchiveResult{
		PDFKey:     pdf.Key,
		PDFBytes:   pdf.Bytes,
		Generation: job.Generation,
		Attempts:   job.Attempts,
		Now:        time.Now().UTC(),
	}); err != nil {
		switch {
		case errors.Is(err, store.ErrItemGone):
			writeError(w, http.StatusNotFound, "no such item")
		case errors.Is(err, store.ErrStaleArchive):
			writeError(w, http.StatusConflict, "the item changed while the PDF was made; try again")
		default:
			s.log.Error("storing an on-demand PDF", "error", err, "id", itemID)
			writeError(w, http.StatusInternalServerError, "could not store the PDF")
		}
		return
	}
	s.redirectToPresigned(w, r, pdf.Key, "pdf")
}
