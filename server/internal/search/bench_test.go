package search

import (
	"math/rand"
	"testing"
)

const benchDims = 1024

// synthVectors is deterministic so two runs compare.
func synthVectors(n int) []Embedding {
	rng := rand.New(rand.NewSource(1))
	rows := make([]Embedding, n)
	for i := range rows {
		v := make([]float32, benchDims)
		for j := range v {
			v[j] = rng.Float32()*2 - 1
		}
		rows[i] = Embedding{ItemID: itemID(i), Model: "bench", Vec: v}
	}
	return rows
}

func itemID(i int) string {
	return "item-" + string(rune('a'+i%26)) + "-" + itoa(i)
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [12]byte
	p := len(b)
	for i > 0 {
		p--
		b[p] = byte('0' + i%10)
		i /= 10
	}
	return string(b[p:])
}

func benchCache(n int) *Cache {
	c := NewCache()
	if err := c.Load(synthVectors(n)); err != nil {
		panic(err)
	}
	return c
}

// BenchmarkCacheLoad10k is S3's startup load: reading 10k BLOBs and building
// the normalised cache.
func BenchmarkCacheLoad10k(b *testing.B) {
	rows := synthVectors(10000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c := NewCache()
		if err := c.Load(rows); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkTopK10k is S3's query cost: brute-force cosine over 10k normalised
// vectors and a heap of 50, single-threaded.
func BenchmarkTopK10k(b *testing.B) {
	c := benchCache(10000)
	q := make([]float32, benchDims)
	q[0] = 1
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.TopK(q, 50); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTopK30k(b *testing.B) {
	c := benchCache(30000)
	q := make([]float32, benchDims)
	q[0] = 1
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.TopK(q, 50); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTopK50k(b *testing.B) {
	c := benchCache(50000)
	q := make([]float32, benchDims)
	q[0] = 1
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.TopK(q, 50); err != nil {
			b.Fatal(err)
		}
	}
}
