// Hybrid search over the library: FTS5 keyword hits fused with in-memory cosine
// from the embedding cache by reciprocal rank fusion. A missing embedder or an
// empty cache degrades to keyword-only results rather than failing.
package httpapi

import (
	"context"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/search"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

const (
	defaultSearchLimit = 30
	maxSearchLimit     = 100
	searchCandidateCap = 400
)

// QueryEmbedder embeds the search text; Nova's embed surface in production.
type QueryEmbedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
}

type searchItemDTO struct {
	itemDTO
	Snippet string `json:"snippet,omitempty"`
}

type searchResponse struct {
	Items    []searchItemDTO `json:"items"`
	Next     *string         `json:"next"`
	HasMore  bool            `json:"hasMore"`
	Degraded bool            `json:"degraded,omitempty"`
}

type relatedResponse struct {
	Items []itemDTO `json:"items"`
}

func encodeOffset(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte("o:" + strconv.Itoa(offset)))
}

func decodeOffset(raw string) (int, bool) {
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return 0, false
	}
	s := string(data)
	if !strings.HasPrefix(s, "o:") {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(s, "o:"))
	return n, err == nil && n >= 0
}

func parseSearchFilter(r *http.Request) (store.SearchFilter, error) {
	q := r.URL.Query()
	var f store.SearchFilter
	list := func(key string) []string {
		var out []string
		for _, raw := range strings.Split(q.Get(key), ",") {
			if v := strings.TrimSpace(raw); v != "" {
				out = append(out, v)
			}
		}
		return out
	}
	for _, raw := range list("kinds") {
		k := model.Kind(raw)
		if !k.Valid() {
			return f, errBadFilter("kinds", raw)
		}
		f.Kinds = append(f.Kinds, k)
	}
	for _, raw := range list("sources") {
		src := model.Source(raw)
		if !src.Valid() {
			return f, errBadFilter("sources", raw)
		}
		f.Sources = append(f.Sources, src)
	}
	f.Tags = list("tags")
	for _, bound := range []struct {
		key string
		dst *string
	}{{"after", &f.After}, {"before", &f.Before}} {
		raw := strings.TrimSpace(q.Get(bound.key))
		if raw == "" {
			continue
		}
		if _, err := time.Parse("2006-01-02", raw); err != nil {
			return f, errBadFilter(bound.key, raw)
		}
		*bound.dst = raw
	}
	return f, nil
}

type badFilterError struct{ key, value string }

func (e badFilterError) Error() string {
	return e.key + " is not valid: " + e.value
}
func errBadFilter(key, value string) error { return badFilterError{key: key, value: value} }

func (s *Server) searchHandler(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(q)) < 2 {
		writeError(w, http.StatusBadRequest, "type at least two characters")
		return
	}
	match, err := search.Query(q)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	filter, err := parseSearchFilter(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	limit := defaultSearchLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxSearchLimit {
			writeError(w, http.StatusBadRequest, "limit is out of range")
			return
		}
		limit = n
	}
	offset := 0
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		n, ok := decodeOffset(raw)
		if !ok {
			writeError(w, http.StatusBadRequest, "cursor is not one this server issued")
			return
		}
		offset = n
	}
	// A fixed candidate window, independent of the page offset: every page
	// fuses the same ranked pool, so paging can never shift items across a
	// boundary (a window growing with the offset re-ranks earlier results).
	candidates := searchCandidateCap

	ctx := r.Context()
	ftsHits, err := s.library.SearchFTS(ctx, match, filter, candidates)
	if err != nil {
		s.log.Error("keyword search", "error", err)
		writeError(w, http.StatusInternalServerError, "could not search")
		return
	}
	ftsIDs := make([]string, 0, len(ftsHits))
	snippets := make(map[string]string, len(ftsHits))
	for _, hit := range ftsHits {
		ftsIDs = append(ftsIDs, hit.ID)
		snippets[hit.ID] = hit.Snippet
	}

	var vecIDs []string
	degraded := false
	if s.searchCache == nil || s.embedder == nil || s.searchCache.Len() == 0 {
		degraded = true
	} else {
		vec, embedErr := s.embedder.Embed(ctx, q)
		if embedErr != nil {
			s.log.Warn("query embedding failed; keyword results only", "error", embedErr)
			degraded = true
		} else {
			hits, topErr := s.searchCache.TopK(vec, candidates)
			if topErr != nil {
				s.log.Warn("vector search failed; keyword results only", "error", topErr)
				degraded = true
			} else {
				raw := make([]string, 0, len(hits))
				for _, h := range hits {
					if h.Score < search.VectorMinScore {
						break // TopK is ordered by score, so the rest are weaker
					}
					raw = append(raw, h.ItemID)
				}
				filtered, filterErr := s.library.FilterSearchIDs(ctx, raw, filter)
				if filterErr != nil {
					s.log.Warn("filtering vector hits failed", "error", filterErr)
					degraded = true
				} else {
					vecIDs = filtered
				}
			}
		}
	}

	fused := search.Fuse(ftsIDs, vecIDs, search.Weights{FTS: search.DefaultFTSWeight, Vec: search.DefaultVecWeight}, search.DefaultK)
	response := searchResponse{Degraded: degraded, Items: make([]searchItemDTO, 0)}
	if offset < len(fused) {
		end := offset + limit
		if end > len(fused) {
			end = len(fused)
		}
		page := fused[offset:end]
		items, err := s.library.ItemsByIDs(ctx, page)
		if err != nil {
			s.log.Error("hydrating search results", "error", err)
			writeError(w, http.StatusInternalServerError, "could not read the results")
			return
		}
		for _, id := range page {
			item, ok := items[id]
			if !ok {
				continue // soft-deleted or purged between rank and read
			}
			response.Items = append(response.Items, searchItemDTO{itemDTO: toDTO(item), Snippet: snippets[id]})
		}
		if end < len(fused) {
			next := encodeOffset(end)
			response.Next = &next
			response.HasMore = true
		}
	}
	writeJSON(w, http.StatusOK, response)
}

// relatedItems is the item page's quiet "similar items" row: top-N cached
// neighbours above the threshold, never the item itself.
func (s *Server) relatedItems(w http.ResponseWriter, r *http.Request, id string) {
	if s.searchCache == nil || s.searchCache.Len() == 0 {
		writeJSON(w, http.StatusOK, relatedResponse{Items: []itemDTO{}})
		return
	}
	hits, err := s.searchCache.Related(id, search.RelatedThreshold, search.RelatedLimit)
	if err != nil {
		s.log.Error("related items", "error", err, "id", id)
		writeError(w, http.StatusInternalServerError, "could not read related items")
		return
	}
	ids := make([]string, 0, len(hits))
	for _, h := range hits {
		ids = append(ids, h.ItemID)
	}
	items, err := s.library.ItemsByIDs(r.Context(), ids)
	if err != nil {
		s.log.Error("hydrating related items", "error", err)
		writeError(w, http.StatusInternalServerError, "could not read related items")
		return
	}
	response := relatedResponse{Items: make([]itemDTO, 0, len(ids))}
	for _, rid := range ids {
		if item, ok := items[rid]; ok {
			response.Items = append(response.Items, toDTO(item))
		}
	}
	writeJSON(w, http.StatusOK, response)
}
