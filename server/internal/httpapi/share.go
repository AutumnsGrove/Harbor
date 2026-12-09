// The Android share target and the quick-save page's sibling door. A web manifest
// `share_target` is a plain form POST that cannot carry a header or a token, so
// it lands on the same POST /api/items as every other in-app save and is told
// apart by its content type (design.md §5). It is tailnet-only for the same
// reason the quick page is: the identity lock already guards every /api route.
package httpapi

import (
	"errors"
	"mime"
	"net/http"
	"regexp"
	"strings"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// shareURL finds the first link in free text. Share sheets are inconsistent:
// iOS-style senders put the link in `url`, Chrome on Android often sends only
// `text` with the link inside it.
var shareURL = regexp.MustCompile(`https?://[^\s<>"']+`)

// trimLink drops what a sentence puts after a link: closing punctuation, and a
// closing bracket only when the link did not open it. `see (https://x.com/a).`
// is https://x.com/a, while a Wikipedia address keeps its own parenthesis.
func trimLink(link string) string {
	for link != "" {
		last := link[len(link)-1]
		switch {
		case strings.IndexByte(".,;:!?'\"", last) >= 0:
		case last == ')' && strings.Count(link, ")") > strings.Count(link, "("):
		case last == ']' && strings.Count(link, "]") > strings.Count(link, "["):
		case last == '}' && strings.Count(link, "}") > strings.Count(link, "{"):
		default:
			return link
		}
		link = link[:len(link)-1]
	}
	return link
}

func isFormPost(r *http.Request) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && (media == "multipart/form-data" || media == "application/x-www-form-urlencoded")
}

// shareTarget saves a form POST as source `share` and sends the browser home,
// where the pending card is. A failure is a visible JSON error page rather than
// a redirect: a share that fails silently is the thing that kills trust.
func (s *Server) shareTarget(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxItemBodyBytes)
	// ParseMultipartForm parses a urlencoded body too and then reports
	// ErrNotMultipart, which is not a failure here.
	if err := r.ParseMultipartForm(maxItemBodyBytes); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		writeError(w, http.StatusBadRequest, "the shared content could not be read")
		return
	}

	link := strings.TrimSpace(r.Form.Get("url"))
	text := strings.TrimSpace(r.Form.Get("text"))
	title := strings.TrimSpace(r.Form.Get("title"))
	if link == "" {
		link = trimLink(shareURL.FindString(text))
	}
	if link == "" {
		link = trimLink(shareURL.FindString(title))
	}

	req := saveRequest{Title: title, Note: text, Source: model.SourceShare}
	if link != "" {
		req.URL = &link
		// A note that is only the link adds nothing.
		if text == link || shareURL.FindString(text) == text {
			req.Note = ""
		}
		// Some senders repeat the link as the title; the page's own title is better.
		if title == link {
			req.Title = ""
		}
	}
	if _, ok := s.persist(w, r, req); !ok {
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
