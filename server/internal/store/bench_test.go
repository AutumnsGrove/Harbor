package store

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"testing"
	"time"
)

// BenchmarkAllEmbeddings10k is S3's startup read: 10k 1024-dim BLOBs out of
// SQLite and decoded to []float32 (search.Cache.Load then normalises them).
func BenchmarkAllEmbeddings10k(b *testing.B) {
	s, err := Open(b.TempDir())
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		b.Fatalf("BeginTx: %v", err)
	}
	rng := rand.New(rand.NewSource(1))
	blob := make([]byte, 1024*4)
	for i := 0; i < 10000; i++ {
		id := fmt.Sprintf("item-%05d", i)
		if _, err := tx.Exec(`INSERT INTO items (id, title) VALUES (?, ?)`, id, id); err != nil {
			b.Fatalf("insert item: %v", err)
		}
		for j := 0; j < 1024; j++ {
			binary.LittleEndian.PutUint32(blob[j*4:], math.Float32bits(rng.Float32()))
		}
		if _, err := tx.Exec(`INSERT INTO item_embeddings (item_id, model, dims, content_hash, vec, created_at)
			VALUES (?, 'bench', 1024, 'h', ?, ?)`, id, blob, Stamp(time.Now().UTC())); err != nil {
			b.Fatalf("insert embedding: %v", err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatalf("Commit: %v", err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows, err := s.AllEmbeddings(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(rows) != 10000 {
			b.Fatalf("got %d rows, want 10000", len(rows))
		}
	}
}
