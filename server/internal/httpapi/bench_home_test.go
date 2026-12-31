package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/build"
	"github.com/AutumnsGrove/Harbor/server/internal/cover"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

// noFetch keeps the benchmark off the network: a cover is on disk or it is a 404.
type noFetch struct{}

func (noFetch) Fetch(context.Context, string) ([]byte, string, error) {
	return nil, "", errors.New("offline")
}

// BenchmarkHomeLoad replays what opening Home asks for, over real HTTP, against
// a copy of a library. HARBOR_BENCH_DATA names a directory holding harbor.db
// and optionally covers/; it is migrated in place, so never point it at a live
// one. HARBOR_BENCH_COLD empties the
// page cache before every load (Linux). feed-ms is when the cards can paint, load-ms when the covers are in.
func BenchmarkHomeLoad(b *testing.B) {
	dir := os.Getenv("HARBOR_BENCH_DATA")
	if dir == "" {
		b.Skip("set HARBOR_BENCH_DATA to a copy of a library")
	}
	log := slog.New(slog.DiscardHandler)
	library, err := store.OpenWith(dir, log)
	if err != nil {
		b.Fatal(err)
	}
	defer library.Close()
	covers, err := cover.Open(filepath.Join(dir, "covers"), noFetch{}, log)
	if err != nil {
		b.Fatal(err)
	}
	cfg := build.Config{DataDir: dir, DevNoAuth: true, AllowedHosts: []string{"127.0.0.1"}}
	server := httptest.NewServer(New(cfg, log, fstest.MapFS{}, WithStore(library), WithCovers(covers)).Handler())
	defer server.Close()
	client := &http.Client{Transport: &http.Transport{MaxConnsPerHost: 6, MaxIdleConnsPerHost: 6}}

	var mu sync.Mutex
	took := map[string][]float64{}
	var bytes int64
	get := func(name, path string) []byte {
		start := time.Now()
		res, err := client.Get(server.URL + path)
		if err != nil {
			b.Error(err)
			return nil
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		mu.Lock()
		defer mu.Unlock()
		took[name] = append(took[name], float64(time.Since(start).Microseconds())/1000)
		bytes += int64(len(body))
		return body
	}
	var feeds, loads []float64
	for b.Loop() {
		if os.Getenv("HARBOR_BENCH_COLD") != "" {
			// GNU dd's way to evict one file from the page cache: what a load
			// meets when the box has needed the memory for something else.
			evict := exec.Command("dd", "if="+library.Path(), "iflag=nocache", "count=0", "status=none")
			if err := evict.Run(); err != nil {
				b.Fatal(err)
			}
		}
		start := time.Now()
		var page itemListResponse
		var first, rest sync.WaitGroup
		for name, path := range map[string]string{
			"status": "/api/status", "attention": "/api/attention?limit=1",
			"spaces": "/api/spaces",
		} {
			target := &rest
			if name == "status" {
				target = &first // Home awaits it together with the items
			}
			target.Go(func() { get(name, path) })
		}
		first.Go(func() {
			if err := json.Unmarshal(get("items", "/api/items?limit=30"), &page); err != nil {
				b.Error(err)
			}
		})
		first.Wait()
		feeds = append(feeds, float64(time.Since(start).Microseconds())/1000)
		for i, item := range page.Items {
			if item.Cover != "" && i < 16 { // roughly the first screens
				rest.Go(func() { get("cover", "/api/items/"+item.ID+"/cover?size=card&v="+item.Cover) })
			}
		}
		rest.Wait()
		loads = append(loads, float64(time.Since(start).Microseconds())/1000)
	}
	median := func(v []float64) float64 { sort.Float64s(v); return v[len(v)/2] }
	b.Logf("first load: feed %.0f ms, all %.0f ms", feeds[0], loads[0])
	b.ReportMetric(median(feeds), "feed-ms")
	b.ReportMetric(median(loads), "load-ms")
	b.ReportMetric(float64(bytes)/float64(b.N)/1024, "KB/load")
	for name, v := range took {
		b.ReportMetric(median(v), name+"-ms")
	}
}
