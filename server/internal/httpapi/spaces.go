// Smart Spaces: the list with counts (the home chips), the editor's live rule
// preview, item listing and manual membership. Rules are validated and
// compiled by internal/spaces; the handler never builds SQL.
package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/spaces"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

type spaceDTO struct {
	ID      string          `json:"id"`
	Slug    string          `json:"slug,omitempty"`
	Name    string          `json:"name"`
	Kind    model.SpaceKind `json:"kind"`
	Rule    json.RawMessage `json:"rule"`
	Count   int             `json:"count"`
	Icon    string          `json:"icon,omitempty"`
	GroupID string          `json:"groupId,omitempty"`
}

type spaceGroupDTO struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Position int    `json:"position"`
}

type spaceListResponse struct {
	Spaces []spaceDTO      `json:"spaces"`
	Groups []spaceGroupDTO `json:"groups"`
}

type spaceGroupsResponse struct {
	Groups []spaceGroupDTO `json:"groups"`
}

type spaceGroupResponse struct {
	Group spaceGroupDTO `json:"group"`
}

type spaceResponse struct {
	Space spaceDTO `json:"space"`
}

type spacePreviewResponse struct {
	Count int `json:"count"`
}

func (s *Server) spaceResolver() spaces.Resolver {
	sim := s.similarity
	if sim == nil && s.library != nil {
		sim = spaces.ScanSimilarity{Store: s.library}
	}
	return spaces.Resolver{Store: s.library, Sim: sim, Now: s.now}
}

func toSpaceDTO(space model.Space, count int) spaceDTO {
	rule := json.RawMessage(space.RuleJSON)
	if !json.Valid(rule) {
		rule = json.RawMessage("{}")
	}
	dto := spaceDTO{
		ID:    space.ID,
		Name:  space.Name,
		Kind:  space.Kind,
		Rule:  rule,
		Count: count,
		Icon:  space.Icon,
	}
	if space.Slug != nil {
		dto.Slug = *space.Slug
	}
	if space.GroupID != nil {
		dto.GroupID = *space.GroupID
	}
	return dto
}

func toSpaceGroupDTO(group model.SpaceGroup) spaceGroupDTO {
	return spaceGroupDTO{ID: group.ID, Name: group.Name, Position: group.Position}
}

func toSpaceGroupDTOs(groups []model.SpaceGroup) []spaceGroupDTO {
	out := make([]spaceGroupDTO, 0, len(groups))
	for _, group := range groups {
		out = append(out, toSpaceGroupDTO(group))
	}
	return out
}

// spacesCollection is GET/POST /api/spaces.
func (s *Server) spacesCollection(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.listSpaces(w, r)
	case http.MethodPost:
		s.createSpace(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// listSpaces is the chip row's source: ordered by count, then name, so the
// most-used Space comes first and "All" is the client's own zero.
func (s *Server) listSpaces(w http.ResponseWriter, r *http.Request) {
	all, err := s.library.ListSpaces(r.Context())
	if err != nil {
		s.log.Error("listing spaces", "error", err)
		writeError(w, http.StatusInternalServerError, "could not read Spaces")
		return
	}
	counts, err := s.spaceResolver().Counts(r.Context(), all, func(space model.Space, err error) {
		s.log.Warn("counting a Space", "error", err, "space", space.ID)
	})
	if err != nil {
		s.log.Error("counting Spaces", "error", err)
		writeError(w, http.StatusInternalServerError, "could not read Spaces")
		return
	}
	out := make([]spaceDTO, 0, len(all))
	for _, space := range all {
		if count, ok := counts[space.ID]; ok {
			out = append(out, toSpaceDTO(space, count))
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		if !strings.EqualFold(out[i].Name, out[j].Name) {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		return out[i].ID < out[j].ID
	})
	groups, err := s.library.ListSpaceGroups(r.Context())
	if err != nil {
		s.log.Error("listing Space groups", "error", err)
		writeError(w, http.StatusInternalServerError, "could not read Space groups")
		return
	}
	writeJSON(w, http.StatusOK, spaceListResponse{Spaces: out, Groups: toSpaceGroupDTOs(groups)})
}

// normalisedRule validates a rule for a rule-driven Space and returns the
// storage form.
func normalisedRule(kind model.SpaceKind, raw json.RawMessage) (string, error) {
	if kind == model.SpaceManual {
		return "{}", nil
	}
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	rule, err := spaces.Parse(raw)
	if err != nil {
		return "", err
	}
	normalised, err := rule.Marshal()
	if err != nil {
		return "", err
	}
	return string(normalised), nil
}

func (s *Server) createSpace(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string          `json:"name"`
		Kind    model.SpaceKind `json:"kind"`
		Rule    json.RawMessage `json:"rule"`
		Icon    string          `json:"icon"`
		GroupID *string         `json:"groupId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "a Space needs a name")
		return
	}
	if req.Kind == "" {
		req.Kind = model.SpaceAuto
	}
	if !req.Kind.Valid() {
		writeError(w, http.StatusBadRequest, "kind must be auto, saved or manual")
		return
	}
	if req.GroupID != nil && strings.TrimSpace(*req.GroupID) == "" {
		req.GroupID = nil
	}
	ruleJSON, err := normalisedRule(req.Kind, req.Rule)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	space, err := s.library.CreateSpaceWith(r.Context(), req.Name, req.Kind, ruleJSON, strings.TrimSpace(req.Icon), req.GroupID)
	switch {
	case errors.Is(err, store.ErrSpaceGroupNotFound):
		writeError(w, http.StatusNotFound, "no such Space group")
		return
	case err != nil:
		s.log.Error("creating a Space", "error", err)
		writeError(w, http.StatusBadRequest, "could not create the Space: "+err.Error())
		return
	}
	count, err := s.spaceResolver().Count(r.Context(), space)
	if err != nil {
		s.log.Warn("counting a new Space", "error", err, "space", space.ID)
	}
	writeJSON(w, http.StatusCreated, spaceResponse{Space: toSpaceDTO(space, count)})
}

// spacePreview is POST /api/spaces/preview: the editor's live count runs the
// real evaluator, never a JavaScript copy.
func (s *Server) spacePreview(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	var req struct {
		Rule json.RawMessage `json:"rule"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	rule, err := spaces.Parse(req.Rule)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	clause, err := rule.Where(r.Context(), s.now(), s.spaceResolver().Sim)
	if err != nil {
		s.log.Warn("evaluating a rule preview", "error", err)
		writeError(w, http.StatusUnprocessableEntity, "could not evaluate the rule")
		return
	}
	count, err := s.library.CountMatching(r.Context(), clause.SQL, clause.Args)
	if err != nil {
		s.log.Error("counting a rule preview", "error", err)
		writeError(w, http.StatusInternalServerError, "could not count the rule")
		return
	}
	writeJSON(w, http.StatusOK, spacePreviewResponse{Count: count})
}

// spaceByPath is /api/spaces/{id}, /{id}/items and /{id}/items/{itemId}.
func (s *Server) spaceByPath(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/spaces/")
	parts := strings.Split(rest, "/")
	id := parts[0]
	if id == "" {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	switch {
	case len(parts) == 1:
		switch r.Method {
		case http.MethodGet:
			s.getSpace(w, r, id)
		case http.MethodPatch:
			s.updateSpace(w, r, id)
		case http.MethodDelete:
			s.deleteSpace(w, r, id)
		default:
			w.Header().Set("Allow", "GET, PATCH, DELETE")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	case len(parts) == 2 && parts[1] == "items":
		switch r.Method {
		case http.MethodGet:
			s.listSpaceItems(w, r, id)
		case http.MethodPost:
			s.addSpaceItem(w, r, id)
		default:
			w.Header().Set("Allow", "GET, POST")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	case len(parts) == 3 && parts[1] == "items" && parts[2] != "":
		if r.Method != http.MethodDelete {
			w.Header().Set("Allow", "DELETE")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.removeSpaceItem(w, r, id, parts[2])
	default:
		writeError(w, http.StatusNotFound, "not found")
	}
}

func (s *Server) spaceOr404(w http.ResponseWriter, r *http.Request, id string) (model.Space, bool) {
	space, err := s.library.GetSpace(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such Space")
		return model.Space{}, false
	case err != nil:
		s.log.Error("reading a Space", "error", err, "space", id)
		writeError(w, http.StatusInternalServerError, "could not read the Space")
		return model.Space{}, false
	}
	return space, true
}

func (s *Server) getSpace(w http.ResponseWriter, r *http.Request, id string) {
	space, ok := s.spaceOr404(w, r, id)
	if !ok {
		return
	}
	count, err := s.spaceResolver().Count(r.Context(), space)
	if err != nil {
		s.log.Error("counting a Space", "error", err, "space", id)
		writeError(w, http.StatusInternalServerError, "could not count the Space")
		return
	}
	writeJSON(w, http.StatusOK, spaceResponse{Space: toSpaceDTO(space, count)})
}

func (s *Server) updateSpace(w http.ResponseWriter, r *http.Request, id string) {
	space, ok := s.spaceOr404(w, r, id)
	if !ok {
		return
	}
	var req struct {
		Name    *string          `json:"name"`
		Kind    *model.SpaceKind `json:"kind"`
		Rule    json.RawMessage  `json:"rule"`
		Icon    *string          `json:"icon"`
		GroupID json.RawMessage  `json:"groupId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	patch := store.SpacePatch{Name: req.Name, Kind: req.Kind, Icon: req.Icon}
	if len(req.GroupID) > 0 {
		patch.SetGroup = true
		trimmed := strings.TrimSpace(string(req.GroupID))
		switch {
		case trimmed == "null" || trimmed == `""`:
			patch.GroupID = nil
		default:
			var groupID string
			if err := json.Unmarshal(req.GroupID, &groupID); err != nil {
				writeError(w, http.StatusBadRequest, "groupId must be a group id or null")
				return
			}
			patch.GroupID = &groupID
		}
	}
	newKind := space.Kind
	if req.Kind != nil {
		if !req.Kind.Valid() {
			writeError(w, http.StatusBadRequest, "kind must be auto, saved or manual")
			return
		}
		newKind = *req.Kind
	}
	if len(req.Rule) > 0 || newKind != space.Kind {
		raw := req.Rule
		if len(raw) == 0 {
			raw = json.RawMessage(space.RuleJSON)
		}
		ruleJSON, err := normalisedRule(newKind, raw)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		patch.RuleJSON = &ruleJSON
	}
	updated, err := s.library.UpdateSpace(r.Context(), id, patch)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such Space")
		return
	case errors.Is(err, store.ErrSpaceGroupNotFound):
		writeError(w, http.StatusNotFound, "no such Space group")
		return
	case errors.Is(err, store.ErrSystemSpace):
		writeError(w, http.StatusBadRequest, "a system Space cannot be renamed or re-kinded")
		return
	case err != nil:
		s.log.Error("updating a Space", "error", err, "space", id)
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	count, err := s.spaceResolver().Count(r.Context(), updated)
	if err != nil {
		s.log.Warn("counting an updated Space", "error", err, "space", id)
	}
	writeJSON(w, http.StatusOK, spaceResponse{Space: toSpaceDTO(updated, count)})
}

func (s *Server) deleteSpace(w http.ResponseWriter, r *http.Request, id string) {
	err := s.library.DeleteSpace(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such Space")
	case errors.Is(err, store.ErrSystemSpace):
		writeError(w, http.StatusBadRequest, "a system Space cannot be deleted")
	case err != nil:
		s.log.Error("deleting a Space", "error", err, "space", id)
		writeError(w, http.StatusInternalServerError, "could not delete the Space")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) listSpaceItems(w http.ResponseWriter, r *http.Request, id string) {
	space, ok := s.spaceOr404(w, r, id)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit, err := parseItemsLimit(q.Get("limit"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	opts := store.ListOptions{Limit: limit}
	if raw := q.Get("cursor"); raw != "" {
		cursor, err := decodeCursor(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "cursor is not one this server issued")
			return
		}
		opts.After = &cursor
	}
	items, err := s.spaceResolver().Items(r.Context(), space, opts)
	if err != nil {
		s.log.Error("listing a Space's items", "error", err, "space", id)
		writeError(w, http.StatusInternalServerError, "could not read the Space")
		return
	}
	response := itemListResponse{Items: make([]itemDTO, 0, len(items))}
	for _, item := range items {
		response.Items = append(response.Items, toDTO(item))
	}
	s.withListScreenshots(r.Context(), response.Items)
	if len(items) == limit && len(items) > 0 {
		last := items[len(items)-1]
		next := encodeCursor(store.Cursor{SavedAt: last.SavedAt, Seq: last.Seq})
		response.Next = &next
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) addSpaceItem(w http.ResponseWriter, r *http.Request, spaceID string) {
	var req struct {
		ItemID string `json:"itemId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.ItemID) == "" {
		writeError(w, http.StatusBadRequest, "itemId is required")
		return
	}
	err := s.library.AddSpaceMember(r.Context(), spaceID, req.ItemID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such Space or item")
	case errors.Is(err, store.ErrNotManual):
		writeError(w, http.StatusBadRequest, "only manual Spaces take membership by hand")
	case err != nil:
		s.log.Error("adding an item to a Space", "error", err, "space", spaceID)
		writeError(w, http.StatusInternalServerError, "could not add the item")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) removeSpaceItem(w http.ResponseWriter, r *http.Request, spaceID, itemID string) {
	err := s.library.RemoveSpaceMember(r.Context(), spaceID, itemID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such Space")
	case errors.Is(err, store.ErrNotManual):
		writeError(w, http.StatusBadRequest, "only manual Spaces take membership by hand")
	case err != nil:
		s.log.Error("removing an item from a Space", "error", err, "space", spaceID)
		writeError(w, http.StatusInternalServerError, "could not remove the item")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
