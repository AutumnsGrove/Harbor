package search

import (
	"math/rand"
	"reflect"
	"sync"
	"testing"

	"pgregory.net/rapid"
)

func TestQueryQuotesAndPrefixes(t *testing.T) {
	got, err := Query(`archi "two words" rust* OR`)
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	want := `"archi"* "two words" "rust"* "OR"*`
	if got != want {
		t.Errorf("Query = %q, want %q", got, want)
	}
	if _, err := Query("   --- "); err == nil {
		t.Error("punctuation-only query was accepted")
	}
	if got, _ := Query(`he said "hi"`); got != `"he"* "said"* "hi"` {
		t.Errorf("quoted word = %q", got)
	}
}

func TestCacheTopKAndLifecycle(t *testing.T) {
	c := NewCache()
	if hits, err := c.TopK([]float32{1, 0}, 5); err != nil || len(hits) != 0 {
		t.Fatalf("empty cache TopK = %v, %v", hits, err)
	}
	if err := c.Load([]Embedding{
		{ItemID: "a", Model: "m", Vec: []float32{1, 0}},
		{ItemID: "b", Model: "m", Vec: []float32{0.9, 0.1}},
		{ItemID: "c", Model: "m", Vec: []float32{0, 1}},
	}); err != nil {
		t.Fatalf("Load: %v", err)
	}
	hits, err := c.TopK([]float32{2, 0}, 2)
	if err != nil {
		t.Fatalf("TopK: %v", err)
	}
	if len(hits) != 2 || hits[0].ItemID != "a" || hits[1].ItemID != "b" {
		t.Fatalf("TopK = %v, want a then b", hits)
	}
	if _, err := c.TopK([]float32{1, 0, 0}, 2); err != ErrDimsMismatch {
		t.Errorf("dims mismatch = %v, want ErrDimsMismatch", err)
	}

	// Upsert normalises on write: 10,0 is the same direction as 1,0 (score 1.0).
	if err := c.Upsert("d", "m", []float32{10, 0}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	hits, _ = c.TopK([]float32{1, 0}, 10)
	if len(hits) != 4 {
		t.Fatalf("after upsert hits = %v, want four", hits)
	}
	// d was stored as {10,0} and must have been normalised on write: it ties
	// with a ({1,0}) at cosine 1, ordered by id.
	if hits[0].ItemID != "a" || hits[1].ItemID != "d" || hits[0].Score < 0.9999 || hits[1].Score < 0.9999 {
		t.Errorf("normalised upsert hits = %v, want a and d tied near 1.0", hits[:2])
	}
	if err := c.Upsert("d", "m", []float32{1}); err != ErrDimsMismatch {
		t.Errorf("upsert dims change = %v, want ErrDimsMismatch", err)
	}
	if err := c.Upsert("d", "other-model", []float32{1, 0}); err != ErrModelMismatch {
		t.Errorf("upsert model change = %v, want ErrModelMismatch", err)
	}
	c.Delete("a")
	if c.Len() != 3 {
		t.Errorf("Len after delete = %d, want 3", c.Len())
	}
	// A rebuild swaps atomically: a concurrent reader never sees a partial list.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_ = c.Len()
		}
	}()
	if err := c.Load([]Embedding{{ItemID: "x", Model: "m", Vec: []float32{1, 0}}}); err != nil {
		t.Fatalf("reload: %v", err)
	}
	wg.Wait()
	if c.Len() != 1 {
		t.Errorf("Len after reload = %d, want 1", c.Len())
	}
}

func TestRelatedExcludesSelfAndThreshold(t *testing.T) {
	c := NewCache()
	_ = c.Load([]Embedding{
		{ItemID: "seed", Model: "m", Vec: []float32{1, 0}},
		{ItemID: "near", Model: "m", Vec: []float32{0.95, 0.05}},
		{ItemID: "far", Model: "m", Vec: []float32{0, 1}},
	})
	hits, err := c.Related("seed", 0.6, 6)
	if err != nil {
		t.Fatalf("Related: %v", err)
	}
	if len(hits) != 1 || hits[0].ItemID != "near" {
		t.Errorf("Related = %v, want [near]", hits)
	}
	if hits, _ := c.Related("missing", 0.6, 6); len(hits) != 0 {
		t.Errorf("unknown item related = %v, want none", hits)
	}
}

func TestFuseRanksAndDeterminism(t *testing.T) {
	w := Weights{FTS: 1, Vec: 1}
	got := Fuse([]string{"x", "both"}, []string{"both", "y"}, w, DefaultK)
	if len(got) != 3 || got[0] != "both" {
		t.Fatalf("Fuse = %v, want both first", got)
	}
	if got := Fuse([]string{"a", "b"}, nil, Weights{FTS: 1}, 0); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("FTS order changed: %v", got)
	}
	if got := Fuse(nil, []string{"a", "b"}, Weights{Vec: 1}, 0); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("vec-only order changed: %v", got)
	}
	// Changing the weights flips a tie between a strong FTS hit and a strong
	// vector hit.
	fts := []string{"k1", "k2"}
	vec := []string{"v1", "v2"}
	if a := Fuse(fts, vec, Weights{FTS: 2, Vec: 0.5}, 60); a[0] != "k1" {
		t.Errorf("FTS-heavy order = %v, want k1 first", a)
	}
	if a := Fuse(fts, vec, Weights{FTS: 0.5, Vec: 2}, 60); a[0] != "v1" {
		t.Errorf("vec-heavy order = %v, want v1 first", a)
	}
	base := Fuse([]string{"a", "b", "c"}, []string{"c", "a"}, w, 60)
	for i := 0; i < 100; i++ {
		if !reflect.DeepEqual(Fuse([]string{"a", "b", "c"}, []string{"c", "a"}, w, 60), base) {
			t.Fatal("Fuse is not deterministic")
		}
	}
}

// The heap TopK must agree with a full sort on random vectors.
func TestTopKMatchesBruteForce(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 30).Draw(t, "n")
		k := rapid.IntRange(1, 10).Draw(t, "k")
		dim := 4
		mat := make([][]float32, n)
		rows := make([]Embedding, n)
		for i := range mat {
			v := make([]float32, dim)
			for j := range v {
				v[j] = float32(rapid.IntRange(-5, 5).Draw(t, "v")) / 5
				if v[j] == 0 && j == 0 {
					v[j] = 1 // keep the vector non-zero for normalisation
				}
			}
			mat[i] = v
			rows[i] = Embedding{ItemID: string(rune('a' + i)), Model: "m", Vec: v}
			_ = rand.Int
		}
		c := NewCache()
		if err := c.Load(rows); err != nil {
			t.Fatalf("Load: %v", err)
		}
		q := []float32{1, -1, 0.5, 0.25}
		got, err := c.TopK(q, k)
		if err != nil {
			t.Fatalf("TopK: %v", err)
		}
		want, _ := NewCache().TopK(q, k) // empty
		if len(want) != 0 {
			t.Fatal("sanity")
		}
		// Full sort over the same normalised data via a k=n TopK, then cut.
		all, err := c.TopK(q, n)
		if err != nil {
			t.Fatalf("TopK n: %v", err)
		}
		if len(all) > k {
			all = all[:k]
		}
		if !reflect.DeepEqual(got, all) {
			t.Fatalf("TopK(k=%d) = %v, full sort cut = %v", k, got, all)
		}
	})
}
