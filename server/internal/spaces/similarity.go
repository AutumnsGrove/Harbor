// The phase 9 implementation of Similarity: a scan over item_embeddings with
// cosine in Go. Phase 10's vector cache replaces it behind the same interface.
package spaces

import (
	"context"
	"math"
	"sort"

	"github.com/AutumnsGrove/Harbor/server/internal/search"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

// SimilarityThreshold is the cosine a candidate must reach to be "similar".
// Config, not a UI slider, so a Space keeps its meaning: the value is a
// judgement made once, recorded in design.md §13.
const SimilarityThreshold = 0.75

// ScanSimilarity reads every live vector and compares it to the named item's.
type ScanSimilarity struct {
	Store     *store.Store
	Threshold float64
}

func (s ScanSimilarity) threshold() float64 {
	if s.Threshold > 0 {
		return s.Threshold
	}
	return SimilarityThreshold
}

// Neighbours returns candidates at or above the threshold, nearest first,
// excluding the item itself: a Space about an item is "more like this", not a
// Space that always contains its own seed. An unknown or unembedded item has no
// neighbours, which is a fact rather than an error.
func (s ScanSimilarity) Neighbours(ctx context.Context, itemID string) ([]string, error) {
	rows, err := s.Store.AllEmbeddings(ctx)
	if err != nil {
		return nil, err
	}
	var (
		source      []float32
		sourceModel string
	)
	for _, row := range rows {
		if row.ItemID == itemID {
			source = row.Vec
			sourceModel = row.Model
			break
		}
	}
	if len(source) == 0 {
		return nil, nil
	}

	type hit struct {
		id    string
		score float32
	}
	var hits []hit
	for _, row := range rows {
		if row.ItemID == itemID || row.Model != sourceModel || len(row.Vec) != len(source) {
			continue // a vector from another embedding model is not comparable
		}
		if score := cosine(source, row.Vec); score >= float32(s.threshold()) {
			hits = append(hits, hit{id: row.ItemID, score: score})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].id < hits[j].id
	})
	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = h.id
	}
	return ids, nil
}

// CacheSimilarity is phase 10's implementation of the same interface over the
// search vector cache (normalised, loaded at boot and kept fresh by the store
// hook). The rule code does not change: it still asks Neighbours and binds the
// ids as parameters.
type CacheSimilarity struct {
	Cache     *search.Cache
	Threshold float64
}

func (s CacheSimilarity) Neighbours(ctx context.Context, itemID string) ([]string, error) {
	if s.Cache == nil || s.Cache.Len() == 0 {
		return nil, nil
	}
	threshold := s.Threshold
	if threshold <= 0 {
		threshold = SimilarityThreshold
	}
	hits, err := s.Cache.Related(itemID, threshold, 0)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(hits))
	for i, hit := range hits {
		ids[i] = hit.ItemID
	}
	return ids, nil
}

// cosine is the angle between two unnormalised vectors.
func cosine(a, b []float32) float32 {
	var dot, na, nb float64
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		dot += x * y
		na += x * x
		nb += y * y
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return float32(dot / (math.Sqrt(na) * math.Sqrt(nb)))
}
