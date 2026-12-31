// The items API: the composer's write, the home grid's read, the item page's
// edit, and the Recently deleted view. It is the in-app save path from
// design.md §5 — it writes the local database and enters the same enrichment
// queue as a remote save, without a round trip through the Worker.
package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/AutumnsGrove/Harbor/server/internal/canon"
	"github.com/AutumnsGrove/Harbor/server/internal/cover"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

const (
	// maxItemBodyBytes caps an item request. A save is a URL, a title and a
	// note; a megabyte is generous and still finite (invariant 7).
	maxItemBodyBytes = 1 << 20

	defaultItemsLimit = 50
	maxItemsLimit     = 200
)

// itemDTO is the wire shape. It is not model.Item: the row has enrichment
// columns the UI does not read yet, and the JSON names are camelCase for the
// SvelteKit client. Adding a field here is a frontend contract change too.
type itemDTO struct {
	ID          string           `json:"id"`
	URL         *string          `json:"url"`
	URLOriginal string           `json:"urlOriginal"`
	Title       string           `json:"title"`
	Note        string           `json:"note"`
	Summary     string           `json:"summary"`
	Kind        model.Kind       `json:"kind"`
	KindSource  model.KindSource `json:"kindSource"`
	Source      model.Source     `json:"source"`
	State       model.State      `json:"state"`
	Attempts    int              `json:"attempts,omitempty"`
	LastError   string           `json:"lastError,omitempty"`

	// Cover is the version hash when the page carried an image (phase 2), or
	// when the item has an uploaded/rendered one. CoverFeel is the eight-feel
	// pick for a save with no picture (phase 15); absent = the seeded fallback.
	Cover     string `json:"cover,omitempty"`
	CoverFeel string `json:"coverFeel,omitempty"`
	// CoverSource says whose picture the card wears: page, custom or none. Empty
	// means the page's own (the default). Edited lists the fields the person has
	// changed by hand, which enrichment and a re-save leave alone.
	CoverSource string   `json:"coverSource,omitempty"`
	Edited      []string `json:"edited,omitempty"`

	// Filled for one item, left empty in a list so the grid is one query.
	Tags []string `json:"tags,omitempty"`
	// Uploaded pictures attached to this item; one item only, like Tags.
	Media []mediaDTO `json:"media,omitempty"`
	// LocalImage marks an image item filed ready by an upload (image.v1): it
	// has no page or text to re-read, so the text-pipeline actions stay hidden.
	LocalImage bool `json:"localImage,omitempty"`
	// TagSources says who attached each tag (ai|manual) so the editor knows
	// which ones it may remove. One item only, like Tags.
	TagSources map[string]string `json:"tagSources,omitempty"`
	ReadLater  bool              `json:"readLater,omitempty"`

	// Details is details_json parsed: the schema.org fields the per-kind layout
	// renders (recipe ingredients, product offers, place address…). One item
	// only; a list stays lean, and an unenriched row has nothing to send.
	Details map[string]any `json:"details,omitempty"`

	// Readable marks an article whose extraction wrote text: the item page
	// offers Read, which opens it in the reader. One item only; absent otherwise.
	Readable bool `json:"readable,omitempty"`

	// TranscriptState/TranscriptLang are a video's caption outcome (phase 7):
	// ok, unavailable, error or too_large. One item only; the text itself comes
	// from /api/items/{id}/transcript when the panel opens.
	TranscriptState string `json:"transcriptState,omitempty"`
	TranscriptLang  string `json:"transcriptLang,omitempty"`

	// Filed without its page, which is not a failure (design §6, issue #76).
	// Walled is a site that refused this client; LinkStatus says "dead" when the
	// page is gone. Each is an amber badge on the card, and neither appears in
	// Needs attention.
	Walled     bool   `json:"walled,omitempty"`
	LinkStatus string `json:"linkStatus,omitempty"`
	// Paywalled is the classifier's paywall teaser flag: an amber badge like
	// dead links, never an error (design §11).
	Paywalled bool `json:"paywalled,omitempty"`
	// NoText is a document that was read and had nothing to read in it: a scan
	// with no text layer, or a file that would not open (issue #74). Like Walled
	// it is an amber badge and never a row in Needs attention.
	NoText bool `json:"noText,omitempty"`
	// TooLarge is a body past its cap — 40 MB for a document, 5 MB for a page.
	// Deterministic, so it is filed with the numbers rather than retried.
	TooLarge bool `json:"tooLarge,omitempty"`

	// Badges and archive availability (phase 11): the item page's archive links
	// and viewer summary. One item only.
	Archive *archiveSummaryDTO `json:"archive,omitempty"`
	// HasScreenshot says the item has an archive screenshot the card may use as
	// its cover after og:image (and before the painted cover). Filled for list
	// and item responses so a card with no usable image still shows the page.
	HasScreenshot bool `json:"hasScreenshot,omitempty"`

	CreatedAt time.Time  `json:"createdAt"`
	SavedAt   time.Time  `json:"savedAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	DeletedAt *time.Time `json:"deletedAt,omitempty"`
}

type itemListResponse struct {
	Items []itemDTO `json:"items"`
	Next  *string   `json:"next"`
}

type itemResponse struct {
	Item itemDTO `json:"item"`
	// Adjusted names the dates that moved along with an edit the person made to
	// the other one (the original date cannot be after the saved date).
	Adjusted []string `json:"adjusted,omitempty"`
}

type saveResponse struct {
	Item   itemDTO `json:"item"`
	Merged bool    `json:"merged"`
}

type lookupResponse struct {
	Exists bool     `json:"exists"`
	Item   *itemDTO `json:"item,omitempty"`
}

func toDTO(item model.Item) itemDTO {
	return itemDTO{
		ID:          item.ID,
		URL:         item.URL,
		URLOriginal: item.URLOriginal,
		Title:       item.Title,
		Note:        item.Note,
		Summary:     item.Summary,
		Kind:        item.Kind,
		KindSource:  item.KindSource,
		Source:      item.Source,
		State:       item.State,
		Attempts:    item.Attempts,
		LastError:   item.LastError,
		Cover:       coverVersion(item),
		CoverFeel:   string(item.CoverFeel),
		CoverSource: item.CoverSource,
		LocalImage:  item.Kind == model.KindImage && item.PromptVersion == model.ImageVersion,
		Edited:      store.EditedList(item.EditedFields),
		Walled:      item.Walled(),
		LinkStatus:  linkStatusOf(item),
		Paywalled:   item.Paywalled,
		NoText:      item.NoText(),
		TooLarge:    item.TooLarge(),
		CreatedAt:   item.CreatedAt,
		SavedAt:     item.SavedAt,
		UpdatedAt:   item.UpdatedAt,
		DeletedAt:   item.DeletedAt,
	}
}

// linkStatusOf sends the verdict only when it is news: "ok" is every row's
// default and would be noise on every card (design §7, issue #76).
func linkStatusOf(item model.Item) string {
	if item.LinkStatus == model.LinkOK {
		return ""
	}
	return item.LinkStatus
}

// requireLibrary answers 503 rather than panicking when the binary was built
// without a database (the phase-0 tests) or the library is closed.
func (s *Server) requireLibrary(w http.ResponseWriter) bool {
	if s.library == nil {
		writeError(w, http.StatusServiceUnavailable, "the library is not open")
		return false
	}
	return true
}

// --- /api/items ------------------------------------------------------------

func (s *Server) items(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.listItems(w, r)
	case http.MethodPost:
		s.createItem(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// createItem is the in-app save: canonicalise, merge if the URL exists, and
// hand the row to the enrichment queue (which is the state column, not a call).
// saveRequest is one save as the three in-app doors express it: the composer
// and quick-save page as JSON, the Android share target as a form.
type saveRequest struct {
	URL       *string      `json:"url"`
	Note      string       `json:"note"`
	Title     string       `json:"title"`
	ReadLater bool         `json:"readLater"`
	Source    model.Source `json:"source"`
}

func (s *Server) createItem(w http.ResponseWriter, r *http.Request) {
	if isFormPost(r) {
		s.shareTarget(w, r)
		return
	}
	var req saveRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	response, ok := s.persist(w, r, req)
	if ok {
		writeJSON(w, http.StatusCreated, response)
	}
}

// persist canonicalises, merges if the URL exists and hands the row to the
// enrichment queue. It writes the error response itself and reports ok=false.
func (s *Server) persist(w http.ResponseWriter, r *http.Request, req saveRequest) (saveResponse, bool) {

	source := req.Source
	if source == "" {
		source = model.SourceApp
	}
	switch source {
	case model.SourceApp, model.SourceQuick, model.SourceShare:
	default:
		// Telegram, shortcut and import saves come through their own paths and
		// must not be claimable by a request from the app.
		writeError(w, http.StatusBadRequest, fmt.Sprintf("source %q cannot save through this route", source))
		return saveResponse{}, false
	}

	in := store.ItemInput{
		ID:        uuid.NewString(),
		Title:     strings.TrimSpace(req.Title),
		Note:      req.Note,
		ReadLater: req.ReadLater,
		Source:    source,
		Priority:  0,
	}

	if req.URL != nil && strings.TrimSpace(*req.URL) != "" {
		raw := strings.TrimSpace(*req.URL)
		canonical, err := canon.CanonicalURL(raw)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return saveResponse{}, false
		}
		in.URL = &canonical
		in.URLOriginal = raw
		in.Kind = model.KindArticle
		if in.Title == "" {
			in.Title = canonical
		}
	} else if strings.TrimSpace(req.Note) == "" {
		writeError(w, http.StatusBadRequest, "a save needs a url or a note")
		return saveResponse{}, false
	} else {
		in.Kind = model.KindNote
	}

	item, merged, err := s.library.MergeItem(r.Context(), in)
	if err != nil {
		s.log.Error("saving an item", "error", err)
		writeError(w, http.StatusInternalServerError, "could not save the item")
		return saveResponse{}, false
	}
	return saveResponse{Item: s.detail(r, item), Merged: merged}, true
}

func (s *Server) listItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, err := parseItemsLimit(q.Get("limit"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	opts := store.ListOptions{Limit: limit, OnlyDeleted: q.Get("deleted") == "true"}
	if raw := q.Get("cursor"); raw != "" {
		cursor, err := decodeCursor(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "cursor is not one this server issued")
			return
		}
		opts.After = &cursor
	}

	items, err := s.library.ListItems(r.Context(), opts)
	if err != nil {
		s.log.Error("listing items", "error", err)
		writeError(w, http.StatusInternalServerError, "could not read the library")
		return
	}

	response := itemListResponse{Items: make([]itemDTO, 0, len(items))}
	for _, item := range items {
		response.Items = append(response.Items, toDTO(item))
	}
	s.withListScreenshots(r.Context(), response.Items)
	if len(items) == limit {
		last := items[len(items)-1]
		next := encodeCursor(store.Cursor{SavedAt: last.SavedAt, Seq: last.Seq})
		response.Next = &next
	}
	writeJSON(w, http.StatusOK, response)
}

// withListScreenshots fills HasScreenshot for one page of list DTOs with a
// single archives query. Both list endpoints (/api/items and a Space's items)
// feed the same home Card grid, so both call this.
func (s *Server) withListScreenshots(ctx context.Context, items []itemDTO) {
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	shots, err := s.library.ItemsWithArchiveScreenshot(ctx, ids)
	if err != nil {
		s.log.Warn("archive screenshots for the list are unavailable", "error", err)
		return
	}
	for i := range items {
		items[i].HasScreenshot = shots[items[i].ID]
	}
}

// --- /api/items/lookup -----------------------------------------------------

// lookupItem answers the composer's merge warning. The rule lives on the
// server, never in the UI (plans/02 risks: merge drift).
func (s *Server) lookupItem(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	raw := strings.TrimSpace(r.URL.Query().Get("url"))
	if raw == "" {
		writeError(w, http.StatusBadRequest, "url is required")
		return
	}
	canonical, err := canon.CanonicalURL(raw)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	item, err := s.library.GetItemByURL(r.Context(), canonical)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusOK, lookupResponse{Exists: false})
	case err != nil:
		s.log.Error("looking up an item", "error", err)
		writeError(w, http.StatusInternalServerError, "could not look up the item")
	default:
		dto := s.detail(r, item)
		writeJSON(w, http.StatusOK, lookupResponse{Exists: true, Item: &dto})
	}
}

// --- /api/items/{id} -------------------------------------------------------

func (s *Server) itemByPath(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/items/")
	id, after, _ := strings.Cut(rest, "/")
	action, tail, _ := strings.Cut(after, "/")
	if id == "" || strings.Contains(id, "/") {
		writeError(w, http.StatusNotFound, "not found")
		return
	}

	switch action {
	case "":
		switch r.Method {
		case http.MethodGet:
			s.getItem(w, r, id)
		case http.MethodPatch:
			s.updateItem(w, r, id)
		case http.MethodDelete:
			s.deleteItem(w, r, id)
		default:
			w.Header().Set("Allow", "GET, PATCH, DELETE")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	case "cover":
		switch r.Method {
		case http.MethodGet:
			s.coverImage(w, r, id)
		case http.MethodPut:
			s.replaceCover(w, r, id)
		case http.MethodDelete:
			s.removeCover(w, r, id)
		default:
			w.Header().Set("Allow", "GET, PUT, DELETE")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	case "highlights":
		s.itemHighlights(w, r, id)
	case "reader":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.reader(w, r, id)
	case "media":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.attachMedia(w, r, id)
	case "listen":
		s.itemListen(w, r, id, tail)
	case "transcript":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.itemTranscript(w, r, id)
	case "archive":
		s.itemArchive(w, r, id, tail)
	case "related":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.relatedItems(w, r, id)
	case "attention":
		if tail != "dismiss" {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.dismissAttention(w, r, id)
	case "restore", "retry":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if action == "restore" {
			s.restoreItem(w, r, id)
			return
		}
		s.retryItem(w, r, id)
	case "fetch", "summarize":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if action == "fetch" {
			s.forceFetch(w, r, id)
			return
		}
		s.forceSummarize(w, r, id)
	default:
		writeError(w, http.StatusNotFound, "not found")
	}
}

func (s *Server) getItem(w http.ResponseWriter, r *http.Request, id string) {
	item, err := s.library.GetItem(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such item")
		return
	}
	if err != nil {
		s.log.Error("reading an item", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return
	}
	writeJSON(w, http.StatusOK, itemResponse{Item: s.detail(r, item)})
}

func (s *Server) updateItem(w http.ResponseWriter, r *http.Request, id string) {
	var req struct {
		Title       *string     `json:"title"`
		Note        *string     `json:"note"`
		Summary     *string     `json:"summary"`
		Kind        *model.Kind `json:"kind"`
		ReadLater   *bool       `json:"readLater"`
		Tags        *[]string   `json:"tags"`
		CoverFeel   *string     `json:"coverFeel"`
		URL         *string     `json:"url"`
		CreatedAt   *string     `json:"createdAt"`
		SavedAt     *string     `json:"savedAt"`
		CoverSource *string     `json:"coverSource"`
		Reset       []string    `json:"reset"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	patch := store.ItemPatch{Title: req.Title, Note: req.Note, Summary: req.Summary, Kind: req.Kind, ReadLater: req.ReadLater, Tags: req.Tags, Reset: req.Reset}
	if req.CoverFeel != nil {
		feel := model.Feel(*req.CoverFeel)
		if feel != "" && !feel.Valid() {
			writeError(w, http.StatusBadRequest, "coverFeel must be one of ember, tide, moss, dusk, paper, lamp, storm, clay, or empty")
			return
		}
		patch.CoverFeel = &feel
	}
	if req.CoverSource != nil {
		switch *req.CoverSource {
		case store.CoverPage, store.CoverNone:
			patch.CoverSource = req.CoverSource
		default:
			writeError(w, http.StatusBadRequest, "coverSource must be page or none here; upload a picture to use your own")
			return
		}
	}
	for _, d := range []struct {
		name string
		raw  *string
		dst  **time.Time
	}{{"createdAt", req.CreatedAt, &patch.CreatedAt}, {"savedAt", req.SavedAt, &patch.SavedAt}} {
		if d.raw == nil {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(*d.raw))
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, d.name+" must be a date and time like 2025-03-01T09:30:00Z")
			return
		}
		*d.dst = &t
	}
	if req.URL != nil {
		raw := strings.TrimSpace(*req.URL)
		canonical, err := canon.CanonicalURL(raw)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		patch.URL, patch.URLOriginal = &canonical, raw
	}
	if patch.Empty() {
		writeError(w, http.StatusBadRequest, "nothing to change")
		return
	}

	before, err := s.library.GetItem(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such item")
		return
	}
	if err != nil {
		s.log.Error("reading an item to edit", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return
	}

	item, err := s.library.UpdateItem(r.Context(), id, patch)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such item")
	case errors.Is(err, store.ErrDuplicateURL):
		writeError(w, http.StatusConflict, "another item already has that link")
	case errors.Is(err, store.ErrInvalidEdit):
		writeError(w, http.StatusUnprocessableEntity, strings.TrimPrefix(err.Error(), store.ErrInvalidEdit.Error()+": "))
	case err != nil:
		s.log.Error("editing an item", "error", err, "id", id)
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		if patch.CoverSource != nil {
			s.dropReplacedCover(r.Context(), before, item.CoverKey)
		}
		writeJSON(w, http.StatusOK, itemResponse{Item: s.detail(r, item), Adjusted: adjustedDates(before, item, patch)})
	}
}

// adjustedDates names the clock that moved although the person did not set it.
func adjustedDates(before, after model.Item, patch store.ItemPatch) []string {
	var out []string
	if patch.CreatedAt == nil && !after.CreatedAt.Equal(before.CreatedAt) {
		out = append(out, "createdAt")
	}
	if patch.SavedAt == nil && !after.SavedAt.Equal(before.SavedAt) {
		out = append(out, "savedAt")
	}
	return out
}

func (s *Server) deleteItem(w http.ResponseWriter, r *http.Request, id string) {
	err := s.library.SoftDeleteItem(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such item")
	case err != nil:
		s.log.Error("deleting an item", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not delete the item")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) restoreItem(w http.ResponseWriter, r *http.Request, id string) {
	err := s.library.RestoreItem(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such item")
	case err != nil:
		s.log.Error("restoring an item", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not restore the item")
	default:
		item, err := s.library.GetItem(r.Context(), id)
		if err != nil {
			s.log.Error("reading a restored item", "error", err, "id", id)
			writeError(w, http.StatusInternalServerError, "the item was restored but could not be read")
			return
		}
		writeJSON(w, http.StatusOK, itemResponse{Item: s.detail(r, item)})
	}
}

// detail adds the fields only one item needs. Tags arrive with phase 9; the
// read-later flag is already real because the composer sets it.
func (s *Server) detail(r *http.Request, item model.Item) itemDTO {
	dto := toDTO(item)
	dto.Readable = readable(item)
	dto.TranscriptState = item.TranscriptState
	dto.TranscriptLang = item.TranscriptLang
	dto.ReadLater = s.library.InReadLater(r.Context(), item.ID)
	dto.Archive = s.archiveSummary(item.ID)
	if dto.Archive != nil {
		dto.HasScreenshot = dto.Archive.Screenshot
	}
	if sources, err := s.library.TagsForItemWithSource(r.Context(), item.ID); err == nil {
		dto.TagSources = make(map[string]string, len(sources))
		for name, source := range sources {
			dto.Tags = append(dto.Tags, name)
			dto.TagSources[name] = string(source)
		}
		sort.Strings(dto.Tags)
	} else {
		s.log.Warn("tags for an item are unavailable", "error", err, "id", item.ID)
	}
	if details, err := parseDetails(item.DetailsJSON); err != nil {
		// The layout is a bonus on top of a real row; a broken column is a log
		// line, not a 500 that hides the item.
		s.log.Warn("details for an item are unreadable", "error", err, "id", item.ID)
	} else {
		dto.Details = details
	}
	if rows, err := s.library.MediaByItem(r.Context(), item.ID); err != nil {
		s.log.Warn("media for an item are unavailable", "error", err, "id", item.ID)
	} else if len(rows) > 0 {
		dto.Media = make([]mediaDTO, 0, len(rows))
		for _, row := range rows {
			dto.Media = append(dto.Media, toMediaDTO(row))
		}
	}
	return dto
}

// parseDetails turns details_json into the object the item page renders. The
// column is written by enrichment and defaults to "{}"; anything that is not
// a JSON object (including the empty default) means "no details", not an error.
func parseDetails(raw string) (map[string]any, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return nil, nil
	}
	var details map[string]any
	if err := json.Unmarshal([]byte(trimmed), &details); err != nil {
		return nil, fmt.Errorf("details_json: %w", err)
	}
	if len(details) == 0 {
		return nil, nil
	}
	return details, nil
}

// --- /api/attention --------------------------------------------------------

type attentionResponse struct {
	Items []itemDTO `json:"items"`
	Total int       `json:"total"`
}

// attention lists undismissed enrichment failures from the item rows, not from
// the log, so the list survives a restart (design.md §6, plans/14-quiet-chrome.md).
// Total counts every waiting failure; Items is capped by ?limit= (default 100,
// max 200) so the hazard badge never depends on the page length.
func (s *Server) attention(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	limit := store.AttentionPageDefault
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			writeError(w, http.StatusBadRequest, "limit must be a positive number")
			return
		}
		limit = n
		if limit > store.AttentionPageMax {
			limit = store.AttentionPageMax
		}
	}
	items, err := s.library.FailedItems(r.Context(), limit)
	if err != nil {
		s.log.Error("listing failed items", "error", err)
		writeError(w, http.StatusInternalServerError, "could not read the attention list")
		return
	}
	total, err := s.library.UndismissedFailedCount(r.Context())
	if err != nil {
		s.log.Error("counting failed items", "error", err)
		writeError(w, http.StatusInternalServerError, "could not read the attention list")
		return
	}
	response := attentionResponse{Items: make([]itemDTO, 0, len(items)), Total: total}
	for _, item := range items {
		response.Items = append(response.Items, toDTO(item))
	}
	writeJSON(w, http.StatusOK, response)
}

// dismissAttention is POST /api/items/{id}/attention/dismiss: the row stays
// failed, it just leaves the list and the count.
func (s *Server) dismissAttention(w http.ResponseWriter, r *http.Request, id string) {
	err := s.library.DismissAttention(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such item")
	case err != nil:
		s.log.Error("dismissing a failed item", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not dismiss the item")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// dismissAllAttention is POST /api/attention/dismiss-all.
func (s *Server) dismissAllAttention(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	n, err := s.library.DismissAllAttention(r.Context())
	if err != nil {
		s.log.Error("dismissing failed items", "error", err)
		writeError(w, http.StatusInternalServerError, "could not dismiss the failures")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"dismissed": n})
}

// retryAllAttention is POST /api/attention/retry-all: re-queues up to
// store.AttentionRetryCap failures and says how many are left waiting.
func (s *Server) retryAllAttention(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	retried, remaining, err := s.library.RetryFailed(r.Context(), store.AttentionRetryCap)
	if err != nil {
		s.log.Error("retrying failed items", "error", err)
		writeError(w, http.StatusInternalServerError, "could not retry the failures")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"retried": retried, "remaining": remaining})
}

// retryItem puts a failed item back in the queue. It is the one-tap retry in
// the attention strip; the enrichment loop picks it up on its next pass.
func (s *Server) retryItem(w http.ResponseWriter, r *http.Request, id string) {
	err := s.library.RetryItem(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such item")
	case err != nil:
		s.log.Error("retrying an item", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not retry the item")
	default:
		item, err := s.library.GetItem(r.Context(), id)
		if err != nil {
			s.log.Error("reading a retried item", "error", err, "id", id)
			writeError(w, http.StatusInternalServerError, "the item was retried but could not be read")
			return
		}
		writeJSON(w, http.StatusOK, itemResponse{Item: s.detail(r, item)})
	}
}

// --- helpers ---------------------------------------------------------------

// decodeJSON enforces one bounded JSON object with no unknown fields. A typo in
// a field name must fail loudly instead of being silently saved as nothing.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxItemBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		message := "body is not the expected JSON"
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			message = "body is too large"
		}
		writeError(w, http.StatusBadRequest, message)
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "body must be one JSON object")
		return false
	}
	return true
}

func parseItemsLimit(raw string) (int, error) {
	if strings.TrimSpace(raw) == "" {
		return defaultItemsLimit, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxItemsLimit {
		return 0, fmt.Errorf("limit must be between 1 and %d", maxItemsLimit)
	}
	return n, nil
}

// encodeCursor is opaque on purpose: the client stores it and hands it back,
// and cannot ask for an arbitrary (saved_at, seq) pair.
func encodeCursor(c store.Cursor) string {
	raw := c.SavedAt.UTC().Format(time.RFC3339Nano) + "|" + strconv.FormatInt(c.Seq, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeCursor(raw string) (store.Cursor, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return store.Cursor{}, err
	}
	timestamp, seqRaw, ok := strings.Cut(string(decoded), "|")
	if !ok {
		return store.Cursor{}, errors.New("cursor has no separator")
	}
	savedAt, err := time.Parse(time.RFC3339Nano, timestamp)
	if err != nil {
		return store.Cursor{}, err
	}
	seq, err := strconv.ParseInt(seqRaw, 10, 64)
	if err != nil || seq <= 0 {
		return store.Cursor{}, errors.New("cursor has no seq")
	}
	return store.Cursor{SavedAt: savedAt.UTC(), Seq: seq}, nil
}

// imageURL reads the page image out of og_json. Two writers fill this field and
// they never overlap: the Raindrop importer writes `cover`, enrichment writes
// `image` (issue #49 measured 471 and 737 rows, zero with both).
func imageURL(ogJSON, pageURL string) string {
	if strings.TrimSpace(ogJSON) == "" {
		return ""
	}
	var og map[string]string
	if err := json.Unmarshal([]byte(ogJSON), &og); err != nil {
		return ""
	}

	var raw string
	for _, key := range []string{"image", "cover"} {
		if value := strings.TrimSpace(og[key]); value != "" {
			raw = value
			break
		}
	}
	return resolveImageURL(raw, pageURL)
}

// stillURL reads the video's still out of details_json, where the oEmbed pass
// stored it when the page could not be read (issue #177). An app-saved video
// has no og_json at all, so without this fallback it wears a painted cover
// while its real thumbnail sits unused on the row.
func stillURL(detailsJSON, pageURL string) string {
	if strings.TrimSpace(detailsJSON) == "" {
		return ""
	}
	var details map[string]any
	if err := json.Unmarshal([]byte(detailsJSON), &details); err != nil {
		return ""
	}

	for _, key := range []string{"image", "thumbnailUrl"} {
		if value, ok := details[key].(string); ok && strings.TrimSpace(value) != "" {
			return resolveImageURL(strings.TrimSpace(value), pageURL)
		}
	}
	return ""
}

// resolveImageURL turns a page image into something fetch can ask for.
func resolveImageURL(raw, pageURL string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}

	// `og:image` is allowed to be relative or protocol-relative, and fetch only
	// takes absolute http(s). Resolve against the page it came from, which is
	// what the extractor already does for its own CoverURL (issue #49).
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if parsed.IsAbs() {
		return raw
	}
	if strings.TrimSpace(pageURL) == "" {
		return ""
	}
	base, err := url.Parse(pageURL)
	if err != nil || !base.IsAbs() {
		return ""
	}
	return base.ResolveReference(parsed).String()
}

// coverRef is the cover-store ref the card wears: the person's own picture, the
// page's image, the video's still, or "" when the painted cover shows.
func coverRef(item model.Item) string {
	switch item.CoverSource {
	case store.CoverNone:
		return ""
	case store.CoverCustom:
		return item.CoverKey
	}
	page := ""
	if item.URL != nil {
		page = *item.URL
	}
	if pageImage := imageURL(item.OGJSON, page); pageImage != "" {
		return pageImage
	}
	return stillURL(item.DetailsJSON, page)
}

// coverVersion is the short content-address the card asks for, or "" when the
// item has no page image to fetch.
func coverVersion(item model.Item) string {
	saved := coverRef(item)
	if saved == "" {
		return ""
	}
	return cover.Key(saved)[:16]
}

// coverImage serves the stored page image through this origin. A card whose
// cover is missing, blocked, not an image or too large answers 404 and keeps
// its placeholder: one debug line, no retry loop (issue #49).
func (s *Server) coverImage(w http.ResponseWriter, r *http.Request, id string) {
	if s.covers == nil && s.mediaStore == nil {
		writeError(w, http.StatusNotFound, "no cover")
		return
	}

	item, err := s.library.GetCard(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such item")
		return
	}
	if err != nil {
		s.log.Error("reading an item for its cover", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return
	}

	saved := coverRef(item)
	if saved == "" {
		writeError(w, http.StatusNotFound, "no cover")
		return
	}
	if sha, ok := mediaRefSHA(saved); ok {
		s.serveMediaBlob(w, r, sha, true)
		return
	}
	if s.covers == nil {
		writeError(w, http.StatusNotFound, "no cover")
		return
	}

	// A card asks for its own size; the item page shows the picture itself.
	get, etag := s.covers.Get, cover.Key(saved)
	if r.URL.Query().Get("size") == "card" {
		get, etag = s.covers.GetCard, etag+"-card"
	}
	stored, err := get(r.Context(), saved)
	if err != nil {
		s.log.Debug("cover unavailable", "id", id, "error", err)
		writeError(w, http.StatusNotFound, "no cover")
		return
	}

	file, err := os.Open(stored.Path)
	if err != nil {
		s.log.Warn("stored cover is unreadable", "id", id, "error", err)
		writeError(w, http.StatusNotFound, "no cover")
		return
	}
	defer func() { _ = file.Close() }()

	// The URL carries the hash of the image it was built from, so the bytes
	// behind this exact URL cannot change: a re-enrichment produces a new src
	// instead of silently reusing a stale one. `private` because the image is
	// owner-only, behind the identity lock; the ETag lets a client revalidate
	// if it ever needs to.
	w.Header().Set("Content-Type", stored.ContentType)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("ETag", `"`+etag+`"`)
	http.ServeContent(w, r, "", time.Time{}, file)
}

// transcriptResponse is a video's caption track for the item page's panel.
// Text is sent only when the stored outcome is ok; an unavailable, error or
// too_large outcome is just the state, so the panel can say what is missing in
// one line.
type transcriptResponse struct {
	State string `json:"state"`
	Lang  string `json:"lang,omitempty"`
	Text  string `json:"text,omitempty"`
}

func (s *Server) itemTranscript(w http.ResponseWriter, r *http.Request, id string) {
	item, err := s.library.GetItem(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such item")
		return
	}
	if err != nil {
		s.log.Error("reading an item's transcript", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not read the item")
		return
	}
	resp := transcriptResponse{State: item.TranscriptState, Lang: item.TranscriptLang}
	if item.TranscriptState == store.TranscriptOK {
		resp.Text = item.TranscriptText
	}
	writeJSON(w, http.StatusOK, resp)
}
