// The owner's Markdown note, rendered for the item page's preview toggle
// (plans/08). It goes through extract.RenderNote — the same goldmark +
// bluemonday path as the reader — so the preview the owner reads is held to
// the same allowlist as everything else on the page.
package httpapi

import (
	"net/http"

	"github.com/AutumnsGrove/Harbor/server/internal/extract"
)

type notePreviewResponse struct {
	HTML string `json:"html"`
}

// notePreview renders the note the editor is holding, not the one last saved:
// the point of the toggle is to see what the Markdown will look like before it
// is saved.
func (s *Server) notePreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Note string `json:"note"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	writeJSON(w, http.StatusOK, notePreviewResponse{HTML: extract.RenderNote(req.Note)})
}
