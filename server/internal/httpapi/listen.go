// The reader's Listen control (Glimmer read-along).
//
// Harbor sends its normalised reader text to Glimmer once, remembers which
// Glimmer document holds it, and proxies the timeline and the audio so the
// browser only ever talks to Harbor and the bearer token stays on the server.
// The timeline's word offsets are UTF-8 byte offsets in Glimmer's canonical
// text — which is the reader text Harbor sent — and are converted here to the
// code-point offsets Harbor's own reader and DOM source map already use.
package httpapi

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AutumnsGrove/Harbor/server/internal/extract"
	"github.com/AutumnsGrove/Harbor/server/internal/glimmer"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

// Browser-facing copy for the ways listening can fail. The canvas never says
// which service was called; the server log has the detail.
const (
	listenNotSetUp   = "Listening is not set up on this Harbor."
	listenNoText     = "This piece has no reader text to read aloud."
	listenNothing    = "There is nothing in this article to read aloud."
	listenFirst      = "Start listening to this article first."
	listenNoJob      = "There is no such listening job for this article."
	listenFailed     = "Couldn't make audio for this article right now. Try Listen again in a moment."
	listenUpstream   = "The narration service didn't answer. Try Listen again in a moment."
	listenMismatch   = "The narration wouldn't line up with this page. Try Listen again after the page is read once more."
	listenUnreadable = "Couldn't read the audio for this article."
)

// listenPartDTO is one playable file of an article's narration. Most articles
// are one file; a long chapter the fallback recorded in pieces is several, and
// their durations are play-order boundaries on one clock.
type listenPartDTO struct {
	Audio      string `json:"audio"`
	DurationMS int    `json:"duration_ms"`
}

// listenReadyDTO is the timeline the reader needs once narration is done.
// Words are [start, end, startMs, endMs] in code points of the reader's own
// text and milliseconds on the audio's clock.
type listenReadyDTO struct {
	State      string          `json:"state"`
	DurationMS int             `json:"duration_ms"`
	Parts      []listenPartDTO `json:"parts"`
	Words      [][4]int        `json:"words"`
}

// listenWaitingDTO is a narration still being recorded, with its job id so the
// reader can poll Harbor for the finish.
type listenWaitingDTO struct {
	State string `json:"state"`
	Job   string `json:"job,omitempty"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
}

// listenFailedDTO is a narration that will not finish by waiting.
type listenFailedDTO struct {
	State   string `json:"state"`
	Message string `json:"message"`
}

// itemListen routes /api/items/{id}/listen, /listen/audio and /listen/{job}.
func (s *Server) itemListen(w http.ResponseWriter, r *http.Request, itemID, tail string) {
	if s.glimmer == nil {
		writeError(w, http.StatusNotFound, listenNotSetUp)
		return
	}
	switch {
	case tail == "":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.startListen(w, r, itemID)
	case tail == "audio":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.listenAudio(w, r, itemID)
	case strings.Contains(tail, "/"):
		writeError(w, http.StatusNotFound, "not found")
	default:
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.pollListen(w, r, itemID, tail)
	}
}

// listenable loads an item that has reader text to narrate.
func (s *Server) listenable(w http.ResponseWriter, r *http.Request, itemID string) (model.Item, extract.Reader, bool) {
	item, ok := s.highlightItem(w, r, itemID)
	if !ok {
		return model.Item{}, extract.Reader{}, false
	}
	if !readable(item) {
		writeError(w, http.StatusConflict, listenNoText)
		return model.Item{}, extract.Reader{}, false
	}
	render := extract.RenderReader(item.ContentMD)
	if strings.TrimSpace(render.Text) == "" {
		writeError(w, http.StatusConflict, listenNoText)
		return model.Item{}, extract.Reader{}, false
	}
	return item, render, true
}

// startListen ensures the Glimmer document exists for this item's reader text
// and either returns the ready timeline or queues narration and returns the
// job to poll.
func (s *Server) startListen(w http.ResponseWriter, r *http.Request, itemID string) {
	item, render, ok := s.listenable(w, r, itemID)
	if !ok {
		return
	}
	ctx := r.Context()

	// Glimmer is idempotent on the text: the same reader text returns the same
	// document. Sending it every time keeps the link self-healing if Glimmer's
	// database was restored or rebuilt.
	doc, err := s.glimmer.EnsureDocument(ctx, render.Text, item.Title)
	if err != nil {
		s.log.Error("glimmer: saving the reader text", "error", err, "item", itemID)
		writeError(w, http.StatusBadGateway, listenUpstream)
		return
	}
	if doc.Text != render.Text {
		// Word offsets in a different string would paint on the wrong words.
		s.log.Error("glimmer: the canonical text differs from the reader text",
			"item", itemID, "doc", doc.ID, "reader_text_bytes", len(render.Text), "glimmer_text_bytes", len(doc.Text))
		writeError(w, http.StatusBadGateway, listenMismatch)
		return
	}
	if err := s.library.SaveGlimmerLink(ctx, item.ID, doc.ID, render.Hash, s.now()); err != nil {
		s.log.Error("saving the Glimmer link", "error", err, "item", itemID)
		writeError(w, http.StatusInternalServerError, "could not remember the narration for this article")
		return
	}

	tl, err := s.glimmer.Timeline(ctx, doc.ID)
	if err != nil {
		s.log.Error("glimmer: reading the timeline", "error", err, "item", itemID, "doc", doc.ID)
		writeError(w, http.StatusBadGateway, listenUpstream)
		return
	}
	if tl.Chunks == 0 {
		writeError(w, http.StatusConflict, listenNothing)
		return
	}
	if tl.Ready {
		ready, ok := s.listenReady(w, itemID, render.Text, tl)
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, ready)
		return
	}

	job, err := s.glimmer.Narrate(ctx, doc.ID)
	if err != nil {
		s.log.Error("glimmer: asking for narration", "error", err, "item", itemID, "doc", doc.ID)
		writeError(w, http.StatusBadGateway, listenUpstream)
		return
	}
	s.log.Info("narration queued", "item", itemID, "doc", doc.ID, "job", job.ID, "done", job.Done, "total", job.Total)
	writeJSON(w, http.StatusAccepted, listenWaitingDTO{State: "waiting", Job: job.ID, Done: job.Done, Total: job.Total})
}

// pollListen reports a narration job's progress; when it is done it answers
// with the ready timeline, and when it failed with a sentence instead.
func (s *Server) pollListen(w http.ResponseWriter, r *http.Request, itemID, jobID string) {
	item, render, ok := s.listenable(w, r, itemID)
	if !ok {
		return
	}
	ctx := r.Context()
	link, err := s.library.GlimmerLinkForItem(ctx, item.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, listenFirst)
		return
	}
	if err != nil {
		s.log.Error("reading the Glimmer link", "error", err, "item", itemID)
		writeError(w, http.StatusInternalServerError, "could not read the narration for this article")
		return
	}

	job, err := s.glimmer.Job(ctx, jobID)
	if err != nil {
		s.log.Error("glimmer: reading the narration job", "error", err, "item", itemID, "job", jobID)
		writeError(w, http.StatusBadGateway, listenUpstream)
		return
	}
	if job.Document != link.DocID {
		writeError(w, http.StatusNotFound, listenNoJob)
		return
	}

	switch job.State {
	case "done":
		tl, err := s.glimmer.Timeline(ctx, link.DocID)
		if err != nil {
			s.log.Error("glimmer: reading the timeline", "error", err, "item", itemID, "doc", link.DocID)
			writeError(w, http.StatusBadGateway, listenUpstream)
			return
		}
		if !tl.Ready {
			writeJSON(w, http.StatusOK, listenWaitingDTO{State: "waiting", Job: job.ID, Done: job.Done, Total: job.Total})
			return
		}
		ready, ok := s.listenReady(w, itemID, render.Text, tl)
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, ready)
	case "failed", "cancelled":
		if job.LastError != "" {
			s.log.Warn("narration did not finish", "item", itemID, "job", job.ID, "state", job.State, "last_error", job.LastError)
		}
		writeJSON(w, http.StatusOK, listenFailedDTO{State: "failed", Message: listenFailed})
	default:
		writeJSON(w, http.StatusOK, listenWaitingDTO{State: "waiting", Job: job.ID, Done: job.Done, Total: job.Total})
	}
}

// listenReady converts a ready Glimmer timeline into Harbor's own shape: word
// offsets in code points of the reader text and audio URLs on Harbor's proxy.
func (s *Server) listenReady(w http.ResponseWriter, itemID, text string, tl glimmer.Timeline) (listenReadyDTO, bool) {
	words, err := wordOffsetsInRunes(text, tl.Words)
	if err != nil {
		s.log.Error("glimmer: timeline offsets do not fit the reader text", "error", err, "item", itemID)
		writeError(w, http.StatusBadGateway, listenMismatch)
		return listenReadyDTO{}, false
	}
	if tl.Audio == "" {
		s.log.Error("glimmer: a ready timeline with no audio", "item", itemID)
		writeError(w, http.StatusBadGateway, listenUpstream)
		return listenReadyDTO{}, false
	}

	parts := make([]listenPartDTO, 0, max(1, len(tl.Parts)))
	if len(tl.Parts) == 0 {
		parts = append(parts, listenPartDTO{
			Audio:      listenAudioURL(itemID, tl.Audio),
			DurationMS: tl.DurationMS,
		})
	} else {
		for _, part := range tl.Parts {
			parts = append(parts, listenPartDTO{
				Audio:      listenAudioURL(itemID, part.Audio),
				DurationMS: part.DurationMS,
			})
		}
	}
	return listenReadyDTO{
		State:      "ready",
		DurationMS: tl.DurationMS,
		Parts:      parts,
		Words:      words,
	}, true
}

// listenAudioURL puts an audio path behind Harbor's proxy so the browser never
// sees Glimmer's address or token. The path is content-addressed and immutable,
// so it is safe in a URL.
func listenAudioURL(itemID, audioPath string) string {
	return "/api/items/" + url.PathEscape(itemID) + "/listen/audio?src=" + url.QueryEscape(audioPath)
}

// listenAudio proxies one audio file from Glimmer, forwarding the browser's
// Range header so a seek is a byte offset, and copying only the response
// headers a player needs.
func (s *Server) listenAudio(w http.ResponseWriter, r *http.Request, itemID string) {
	item, render, ok := s.listenable(w, r, itemID)
	if !ok {
		return
	}
	link, err := s.library.GlimmerLinkForItem(r.Context(), item.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, listenFirst)
			return
		}
		s.log.Error("reading the Glimmer link", "error", err, "item", itemID)
		writeError(w, http.StatusInternalServerError, "could not read the narration for this article")
		return
	}
	if link.TextHash != render.Hash {
		// The article was read again since the link was made; the old audio
		// belongs to text the reader no longer shows.
		writeError(w, http.StatusNotFound, listenFirst)
		return
	}

	src := r.URL.Query().Get("src")
	resp, err := s.glimmer.OpenAudio(r.Context(), src, r.Header.Get("Range"))
	if err != nil {
		s.log.Error("glimmer: fetching audio", "error", err, "item", itemID)
		writeError(w, http.StatusBadGateway, listenUnreadable)
		return
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent, http.StatusRequestedRangeNotSatisfiable:
	default:
		s.log.Error("glimmer: audio answered with an unexpected status", "status", resp.StatusCode, "item", itemID)
		writeError(w, http.StatusBadGateway, listenUnreadable)
		return
	}
	for _, header := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Cache-Control", "ETag", "Last-Modified"} {
		if value := resp.Header.Get(header); value != "" {
			w.Header().Set(header, value)
		}
	}
	// The server's WriteTimeout is an absolute deadline for the whole response,
	// which is right for JSON and wrong for a streamed file: a long chapter on a
	// slow phone can take longer than that. Clear this response's deadline
	// before the first byte goes out; the middleware chain unwraps, so the
	// controller reaches the real writer.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		s.log.Debug("clearing the write deadline for audio", "error", err, "item", itemID)
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := io.Copy(w, resp.Body); err != nil && r.Context().Err() == nil {
		// A client that stops the audio is normal; a broken Glimmer stream is
		// worth a line, and the response has already started so there is
		// nothing left to answer with.
		s.log.Debug("glimmer: audio stream ended early", "error", err, "item", itemID)
	}
}

// wordOffsetsInRunes converts Glimmer's word arrays from UTF-8 byte offsets in
// the reader text to code-point offsets, keeping start and end milliseconds.
// Each entry is [start, end, startMs, endMs]. Bytes that do not land on a rune
// boundary mean the two sides do not hold the same string, which is an error
// rather than a highlight on a guessed word.
func wordOffsetsInRunes(text string, words [][6]int) ([][4]int, error) {
	ordered := make([][6]int, len(words))
	copy(ordered, words)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i][0] != ordered[j][0] {
			return ordered[i][0] < ordered[j][0]
		}
		return ordered[i][1] < ordered[j][1]
	})

	out := make([][4]int, 0, len(ordered))
	bytePos, runePos := 0, 0
	advance := func(target int) (int, error) {
		if target < bytePos || target > len(text) {
			return 0, errors.New("word offset is outside the reader text or out of order")
		}
		if target != len(text) && !utf8.RuneStart(text[target]) {
			return 0, errors.New("word offset is not on a character boundary")
		}
		runePos += utf8.RuneCountInString(text[bytePos:target])
		bytePos = target
		return runePos, nil
	}
	for _, word := range ordered {
		startByte, endByte := word[0], word[1]
		if startByte < 0 || endByte <= startByte {
			return nil, errors.New("word offset is invalid")
		}
		startRune, err := advance(startByte)
		if err != nil {
			return nil, err
		}
		endRune, err := advance(endByte)
		if err != nil {
			return nil, err
		}
		out = append(out, [4]int{startRune, endRune, word[2], word[3]})
	}
	return out, nil
}
