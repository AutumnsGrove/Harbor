// Hybrid search core (phase 10, design.md §8): FTS5 query building, an
// in-memory cache of normalised embeddings, brute-force cosine top-K and
// reciprocal rank fusion. SQL stays in internal/store; this package holds the
// pure evaluation and the cache lifecycle.
package search

import (
	"container/heap"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
)

const (
	DefaultK         = 60
	DefaultFTSWeight = 1.0
	DefaultVecWeight = 0.8
	MaxTerms         = 16
	RelatedThreshold = 0.6
	RelatedLimit     = 6
	// VectorMinScore is the lowest cosine a vector hit may have to join the
	// fused ranking; without it every item would appear in every search.
	VectorMinScore = 0.3
)

var (
	ErrEmptyQuery    = errors.New("search: nothing to search for")
	ErrDimsMismatch  = errors.New("search: vector dimensions do not match the cache")
	ErrModelMismatch = errors.New("search: vector models do not match the cache")
)

// Query turns a person's words into an FTS5 MATCH expression: each bare term
// is quoted and prefixed (archi → "archi"*), a quoted phrase stays a phrase,
// and nothing typed can become FTS5 syntax.
func Query(input string) (string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", ErrEmptyQuery
	}
	var terms []string
	runes := []rune(input)
	for i := 0; i < len(runes); {
		if unicode.IsSpace(runes[i]) {
			i++
			continue
		}
		quoted := false
		if runes[i] == '"' {
			quoted = true
			i++
		}
		start := i
		for i < len(runes) && !(quoted && runes[i] == '"') && (quoted || !unicode.IsSpace(runes[i])) {
			i++
		}
		word := string(runes[start:i])
		if quoted && i < len(runes) && runes[i] == '"' {
			i++
		}
		if !hasLetterOrDigit(word) {
			continue
		}
		// A trailing * typed by the user asks for the prefix we already give
		// every bare term; keeping it would make the quoted term end in *.
		word = strings.TrimRight(word, "*")
		escaped := strings.ReplaceAll(word, `"`, `""`)
		if quoted || strings.ContainsRune(word, ' ') {
			terms = append(terms, `"`+escaped+`"`)
		} else {
			terms = append(terms, `"`+escaped+`"*`)
		}
		if len(terms) == MaxTerms {
			break
		}
	}
	if len(terms) == 0 {
		return "", ErrEmptyQuery
	}
	return strings.Join(terms, " "), nil
}

func hasLetterOrDigit(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return true
		}
	}
	return false
}

// Embedding is one stored vector to load into the cache.
type Embedding struct {
	ItemID string
	Model  string
	Vec    []float32
}

// Cache holds one normalised copy of every live item's embedding. Reads are
// lock-free on an immutable snapshot; writes build a new snapshot and swap it,
// so a rebuild during a query never exposes a half-built list.
//
// S3 measurements (Apple M2, 2026-12-17; re-check on the potato before trusting
// them at scale): reading/decoding 10k 1024-dim BLOBs from SQLite takes 46.5 ms,
// normalising them into this cache 19.3 ms (41.8 MB: 40.96 MB of float32 + ~0.85
// MB overhead), and a top-50 cosine query 11.4 ms single-threaded (34 ms at 30k,
// 57 ms at 50k). Keep the brute-force slice; revisit at 50k, never by vibes.
type Cache struct {
	mu   sync.Mutex
	snap atomic.Pointer[snapshot]
}

type snapshot struct {
	dims  int
	model string
	ids   []string
	vecs  [][]float32
	index map[string]int
}

func NewCache() *Cache { return &Cache{} }

func normalize(vec []float32) ([]float32, error) {
	var sum float64
	for _, v := range vec {
		sum += float64(v) * float64(v)
	}
	if sum == 0 || math.IsNaN(sum) || math.IsInf(sum, 0) {
		return nil, errors.New("search: a zero or non-finite vector cannot be normalised")
	}
	n := float32(1 / math.Sqrt(sum))
	out := make([]float32, len(vec))
	for i, v := range vec {
		out[i] = v * n
	}
	return out, nil
}

// Load replaces the whole cache (boot, rebuild). Mixed models or dimensions
// are refused rather than silently compared.
func (c *Cache) Load(rows []Embedding) error {
	ids := make([]string, 0, len(rows))
	vecs := make([][]float32, 0, len(rows))
	index := make(map[string]int, len(rows))
	var dims int
	var model string
	for _, row := range rows {
		if row.ItemID == "" {
			continue
		}
		if dims == 0 {
			dims, model = len(row.Vec), row.Model
		}
		if len(row.Vec) != dims {
			return ErrDimsMismatch
		}
		if row.Model != model {
			return ErrModelMismatch
		}
		vec, err := normalize(row.Vec)
		if err != nil {
			continue // an unusable vector is skipped, not fatal to the whole cache
		}
		index[row.ItemID] = len(ids)
		ids = append(ids, row.ItemID)
		vecs = append(vecs, vec)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(ids) == 0 {
		c.snap.Store(nil)
		return nil
	}
	c.snap.Store(&snapshot{dims: dims, model: model, ids: ids, vecs: vecs, index: index})
	return nil
}

// Len, Dims and Model read the current snapshot.
func (c *Cache) Len() int {
	if s := c.snap.Load(); s != nil {
		return len(s.ids)
	}
	return 0
}

func (c *Cache) Dims() int {
	if s := c.snap.Load(); s != nil {
		return s.dims
	}
	return 0
}

func (c *Cache) Model() string {
	if s := c.snap.Load(); s != nil {
		return s.model
	}
	return ""
}

// Upsert adds or replaces one item's vector, normalising on write.
func (c *Cache) Upsert(itemID, model string, vec []float32) error {
	if itemID == "" {
		return errors.New("search: an embedding needs an item id")
	}
	v, err := normalize(vec)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	old := c.snap.Load()
	if old != nil {
		if old.model != model {
			return ErrModelMismatch
		}
		if old.dims != len(vec) {
			return ErrDimsMismatch
		}
	}
	if old == nil {
		c.snap.Store(&snapshot{dims: len(vec), model: model, ids: []string{itemID},
			vecs: [][]float32{v}, index: map[string]int{itemID: 0}})
		return nil
	}
	next := &snapshot{dims: old.dims, model: old.model, ids: append([]string{}, old.ids...),
		vecs: append([][]float32{}, old.vecs...), index: make(map[string]int, len(old.index)+1)}
	for k, v := range old.index {
		next.index[k] = v
	}
	if at, ok := old.index[itemID]; ok {
		next.vecs[at] = v
	} else {
		next.index[itemID] = len(next.ids)
		next.ids = append(next.ids, itemID)
		next.vecs = append(next.vecs, v)
	}
	c.snap.Store(next)
	return nil
}

// Delete removes one item from the cache; deleting an absent id is a no-op.
func (c *Cache) Delete(itemID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	old := c.snap.Load()
	if old == nil {
		return
	}
	at, ok := old.index[itemID]
	if !ok {
		return
	}
	next := &snapshot{dims: old.dims, model: old.model, index: make(map[string]int, len(old.index)-1),
		ids: make([]string, 0, len(old.ids)-1), vecs: make([][]float32, 0, len(old.vecs)-1)}
	for i, id := range old.ids {
		if i == at {
			continue
		}
		next.index[id] = len(next.ids)
		next.ids = append(next.ids, id)
		next.vecs = append(next.vecs, old.vecs[i])
	}
	if len(next.ids) == 0 {
		c.snap.Store(nil)
		return
	}
	c.snap.Store(next)
}

// Hit is one ranked item. Score is the cosine (both sides are normalised).
type Hit struct {
	ItemID string
	Score  float32
}

type minHeap []Hit

func (h minHeap) Len() int { return len(h) }

// worse orders the weaker hit first: lower score, and the larger id on a tie,
// so the heap pops the weakest and TopK keeps the stronger id at the edge.
func worse(a, b Hit) bool {
	if a.Score != b.Score {
		return a.Score < b.Score
	}
	return a.ItemID > b.ItemID
}
func (h minHeap) Less(i, j int) bool { return worse(h[i], h[j]) }
func (h minHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *minHeap) Push(x any)        { *h = append(*h, x.(Hit)) }
func (h *minHeap) Pop() any          { old := *h; n := len(old); x := old[n-1]; *h = old[:n-1]; return x }

// TopK returns the k most similar cached items to query, scores descending and
// ties by id ascending. A dims mismatch is an error; an empty cache returns
// nothing rather than failing (degraded search).
func (c *Cache) TopK(query []float32, k int) ([]Hit, error) {
	s := c.snap.Load()
	if s == nil {
		return nil, nil
	}
	if len(query) != s.dims {
		return nil, ErrDimsMismatch
	}
	if k <= 0 {
		return nil, nil
	}
	q, err := normalize(query)
	if err != nil {
		return nil, err
	}
	h := &minHeap{}
	heap.Init(h)
	for i, vec := range s.vecs {
		var dot float32
		for j, v := range vec {
			dot += v * q[j]
		}
		hit := Hit{ItemID: s.ids[i], Score: dot}
		if h.Len() < k {
			heap.Push(h, hit)
		} else if worse((*h)[0], hit) {
			(*h)[0] = hit
			heap.Fix(h, 0)
		}
	}
	out := []Hit(*h)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].ItemID < out[j].ItemID
	})
	return out, nil
}

// Related returns up to limit items similar to itemID at or above threshold,
// never the item itself.
func (c *Cache) Related(itemID string, threshold float64, limit int) ([]Hit, error) {
	s := c.snap.Load()
	if s == nil {
		return nil, nil
	}
	at, ok := s.index[itemID]
	if !ok {
		return nil, nil
	}
	q := s.vecs[at]
	var hits []Hit
	for i, vec := range s.vecs {
		if i == at {
			continue
		}
		var dot float32
		for j, v := range vec {
			dot += v * q[j]
		}
		if float64(dot) >= threshold {
			hits = append(hits, Hit{ItemID: s.ids[i], Score: dot})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].ItemID < hits[j].ItemID
	})
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// Weights are the fusion weights; both are config, tuned once against real
// queries (design.md §8).
type Weights struct {
	FTS float64
	Vec float64
}

// Fuse combines a keyword ranking and a vector ranking with reciprocal rank
// fusion: score = wFTS/(k+rankFTS) + wVec/(k+rankVEC), ranks 1-based. Output is
// ordered by descending score then id ascending, so it is deterministic.
func Fuse(fts, vec []string, w Weights, k int) []string {
	if k <= 0 {
		k = DefaultK
	}
	scores := map[string]float64{}
	for i, id := range fts {
		scores[id] += w.FTS / float64(k+i+1)
	}
	for i, id := range vec {
		scores[id] += w.Vec / float64(k+i+1)
	}
	out := make([]string, 0, len(scores))
	for id := range scores {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool {
		if scores[out[i]] != scores[out[j]] {
			return scores[out[i]] > scores[out[j]]
		}
		return out[i] < out[j]
	})
	return out
}
