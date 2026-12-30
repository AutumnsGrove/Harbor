// Command harbor is the whole product: one process serving the API, the
// embedded SvelteKit build and the CLI subcommands the image and the update
// watcher call (design.md §3).
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/archive"
	"github.com/AutumnsGrove/Harbor/server/internal/build"
	"github.com/AutumnsGrove/Harbor/server/internal/cover"
	"github.com/AutumnsGrove/Harbor/server/internal/datalock"
	"github.com/AutumnsGrove/Harbor/server/internal/enrich"
	enrichnova "github.com/AutumnsGrove/Harbor/server/internal/enrich/nova"
	"github.com/AutumnsGrove/Harbor/server/internal/extract"
	"github.com/AutumnsGrove/Harbor/server/internal/fetch"
	"github.com/AutumnsGrove/Harbor/server/internal/glimmer"
	"github.com/AutumnsGrove/Harbor/server/internal/httpapi"
	"github.com/AutumnsGrove/Harbor/server/internal/linkcheck"
	"github.com/AutumnsGrove/Harbor/server/internal/logsafe"
	"github.com/AutumnsGrove/Harbor/server/internal/media"
	"github.com/AutumnsGrove/Harbor/server/internal/purge"
	"github.com/AutumnsGrove/Harbor/server/internal/queue"
	"github.com/AutumnsGrove/Harbor/server/internal/search"
	"github.com/AutumnsGrove/Harbor/server/internal/spaces"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
	"github.com/AutumnsGrove/Harbor/server/internal/transcripts"
	"github.com/AutumnsGrove/Harbor/server/internal/workerclient"
	"github.com/AutumnsGrove/Harbor/server/internal/youtube"
	"github.com/AutumnsGrove/Harbor/web"
)

const usage = `harbor — one binary, one process.

Usage: harbor <command>

Commands:
  serve         run the HTTP server (the container's process)
  healthcheck   exit 0 when http://127.0.0.1:$HARBOR_PORT/healthz answers 200
  snapshot      write data/backups/pre-update.db (use --pre-update)
  export        write the library out as files (--out DIR [--format ...] [--include-media]);
                --format notebook writes the notebook's shared shape and --push sends it
  backup        snapshot, compress and keep the database (--list, --verify)
  restore       replace the database from a backup (--dry-run, --yes)
  replay        re-ingest the Worker's done jobs (--since 1h|<unix>|<RFC3339>)
  import        move a Raindrop CSV or bookmarks.html in (--dry-run, --no-enrich)
  enrich        queue what a bulk import left unread by the model (--limit, --dry-run)
  feel          give saves without a picture one of the eight painted covers (--dry-run, --limit)
  version       print the build stamp
  help          print this text
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "harbor:", err)
		os.Exit(1)
	}
}

// run is main without the process, so every command is testable.
func run(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("no command given\n\n%s", usage)
	}
	switch args[0] {
	case "serve":
		return serve(ctx, getenv, stdout)
	case "healthcheck":
		return healthcheck(getenv)
	case "snapshot":
		return snapshotCommand(ctx, getenv, args[1:], stdout)
	case "export":
		return exportCommand(ctx, getenv, args[1:], stdout)
	case "backup":
		return backupCommand(ctx, getenv, args[1:], stdout)
	case "restore":
		return restoreCommand(ctx, getenv, args[1:], stdout)
	case "replay":
		return replayCommand(ctx, getenv, args[1:], stdout)
	case "import":
		return importCommand(ctx, getenv, args[1:], stdout)
	case "enrich":
		return enrichCommand(ctx, getenv, args[1:], stdout)
	case "feel":
		return feelCommand(ctx, getenv, args[1:], stdout)
	case "version":
		fmt.Fprintln(stdout, build.Version())
		return nil
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return nil
	default:
		return fmt.Errorf("unknown command %q\n\n%s", args[0], usage)
	}
}

// searchHook keeps the in-process search cache in step with commits.
type searchHook struct {
	cache *search.Cache
	log   *slog.Logger
}

func (h *searchHook) EmbeddingChanged(itemID, modelName string, vec []float32) {
	if err := h.cache.Upsert(itemID, modelName, vec); err != nil {
		// A model or dimension change invalidates the cache; the next boot
		// rebuilds it. Dropping the item is safer than comparing its stale
		// vector against new-model queries.
		h.cache.Delete(itemID)
		h.log.Warn("search cache upsert failed; item left out until restart", "error", err, "item", itemID)
	}
}

func (h *searchHook) EmbeddingsRemoved(ids []string) {
	for _, id := range ids {
		h.cache.Delete(id)
	}
}

// enrichmentProcessor builds the enrichment stage. With a Nova key it is the
// real pipeline, and its prompt version and embedding model come from the
// adapter's constants so the row records what was actually called; without a
// key it returns nil, which is the phase-2 shell, so a missing key never stops
// a save (design.md §6).
func enrichmentProcessor(cfg build.Config, library *store.Store, log *slog.Logger) queue.Processor {
	if cfg.OpenRouterAPIKey == "" {
		log.Warn("OPENROUTER_API_KEY is not set; enrichment will only mark items ready", "env", build.EnvOpenRouterAPIKey)
		return nil
	}
	// The same place that logs a `nova call` records its cost against the item,
	// so the Settings panel and the log line reconcile (issue #52).
	novaClient := enrichnova.New(enrichnova.Config{APIKey: cfg.OpenRouterAPIKey, Log: log, Usage: library})
	// The fetcher presents a browser User-Agent (design §6, open-questions P1):
	// the build's own name is what 40 of the library's saves were being refused
	// for, and a page that then serves no readable text files as a wall.
	// Documents get their own body cap: 5 MB is right for a page and wrong for
	// a paper, and the PDF reader is the only reason to hold a bigger one
	// (design §6, issue #74).
	pipeline := enrich.New(
		enrich.HTTPFetcher{Client: fetch.New(fetch.WithDocumentCap(extract.IsDocumentBody))},
		novaClient, novaClient, novaClient, library, log,
	)
	pipeline.PromptVersion = enrichnova.PromptVersion
	pipeline.EmbeddingModel = enrichnova.EmbedModel
	// The feel question rides its own decide call (phase 15); a failure is
	// logged and swallowed by the pipeline, never a failed save.
	pipeline.Feeler = novaClient
	// A video's page is the one a datacenter IP cannot read (spike S8: Google's
	// /sorry/), so the public metadata endpoint is the way such a save is still
	// filed with a title, a channel and a still. No key: the endpoint is public.
	pipeline.Videos = youtube.New(youtube.Config{
		UserAgent: "Harbor/" + build.Version() + " (+https://github.com/AutumnsGrove/Harbor)",
	})
	// Captions come from Tavily's Extract API (phase 7, design §6). A missing
	// key is an error outcome on the row, never a failed save, and the fetcher
	// serialises its calls behind one gate. Podcast transcripts fetch the
	// episode page, its feed and the published transcript through the guarded
	// fetcher.
	podcastClient := fetch.New()
	transcriptLang := ""
	if len(cfg.TranscriptLang) > 0 {
		transcriptLang = cfg.TranscriptLang[0]
	}
	pipeline.Transcripts = transcripts.New(transcripts.Config{
		TavilyAPIKey: cfg.TavilyAPIKey,
		Lang:         transcriptLang,
		Log:          log,
		Get: func(ctx context.Context, rawURL string) ([]byte, string, error) {
			page, err := podcastClient.Get(ctx, rawURL)
			if err != nil {
				if errors.Is(err, fetch.ErrTooLarge) {
					return nil, "", transcripts.ErrTooLarge
				}
				return nil, "", err
			}
			defer page.Close()
			body, err := io.ReadAll(io.LimitReader(page.Body, int64(transcripts.MaxPayloadBytes)+1))
			if err != nil {
				return nil, "", err
			}
			return body, page.ContentType, nil
		},
	})
	return pipeline
}

// newLogger is the one logger Harbor runs on: JSON to w, with saved content
// and configured secrets kept out of every line. serve calls it and the
// seeded-content test calls it too, so dropping the redaction from production
// fails that test rather than leaving it green against its own logger.
func newLogger(w io.Writer, cfg build.Config) *slog.Logger {
	return logsafe.New(w, slog.LevelInfo, cfg.Secrets()...)
}

// embeddingSource is the part of the library the boot cache load reads: the
// vectors themselves and the count they should add up to.
type embeddingSource interface {
	AllEmbeddings(ctx context.Context) ([]store.EmbeddingRow, error)
	CountEmbeddings(ctx context.Context) (int, error)
}

// loadSearchCache fills the vector cache from item_embeddings at boot. If the
// loaded count disagrees with the live table (a write racing the read, or a
// vector the cache skipped as unusable), it rebuilds once and logs that one
// line; a cache that cannot load leaves search keyword-only, not broken.
//
// plans/10 test 8: the cache lifecycle includes this rebuild, and Load swaps
// snapshots atomically so a query never sees a half-built list.
func loadSearchCache(ctx context.Context, source embeddingSource, cache *search.Cache, log *slog.Logger) {
	if err := fillSearchCache(ctx, source, cache); err != nil {
		log.Warn("search cache not loaded; search will be keyword-only", "error", err)
		return
	}
	table, err := source.CountEmbeddings(ctx)
	if err != nil {
		log.Warn("search cache count unavailable", "error", err)
		return
	}
	before := cache.Len()
	if before == table {
		return
	}
	if err := fillSearchCache(ctx, source, cache); err != nil {
		log.Warn("search cache not loaded; search will be keyword-only", "error", err)
		return
	}
	// One rebuild, one line: a mismatch is either a write that raced the read
	// (the rebuild picks it up) or a vector the cache cannot normalise (the
	// rebuild skips it again). Retrying again would not change the answer.
	log.Warn("search cache count mismatch; rebuilt once",
		"before", before, "after", cache.Len(), "table", table)
}

func fillSearchCache(ctx context.Context, source embeddingSource, cache *search.Cache) error {
	rows, err := source.AllEmbeddings(ctx)
	if err != nil {
		return err
	}
	embeddings := make([]search.Embedding, 0, len(rows))
	for _, row := range rows {
		embeddings = append(embeddings, search.Embedding{ItemID: row.ItemID, Model: row.Model, Vec: row.Vec})
	}
	return cache.Load(embeddings)
}

// serve is the container's whole life: load the environment contract, build the
// handler, listen, and stop cleanly when the orchestrator asks.
func serve(ctx context.Context, getenv func(string) string, stdout io.Writer) error {
	cfg, err := build.Load(getenv)
	if err != nil {
		return fmt.Errorf("configuration is not usable:\n%w", err)
	}

	log := newLogger(stdout, cfg)

	// One owner per data directory. serve holds this for its whole life, so a
	// restore can tell "the database is in use" without guessing from a pidfile
	// (plans/12a).
	held, err := datalock.Acquire(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("another Harbor is already using %s: %w", cfg.DataDir, err)
	}
	defer func() {
		if err := held.Release(); err != nil {
			log.Error("releasing the data lock", "error", err)
		}
	}()

	// The library opens before the listener: a database that cannot be opened is
	// a failed update, and the watcher should roll it back rather than serve an
	// empty library. The healthcheck still answers, because it touches nothing.
	library, err := store.OpenWith(cfg.DataDir, log)
	if err != nil {
		return fmt.Errorf("the library at %s is not usable: %w", cfg.DataDir, err)
	}
	defer func() {
		if err := library.Close(); err != nil {
			log.Error("closing the library", "error", err)
		}
	}()

	// Hybrid search: the embedding cache is loaded once at boot and kept in step
	// by the store's hook after every committing write. A cache whose count
	// disagrees with the table is rebuilt once and logged (plans/10); one that
	// cannot load (mixed models, a broken table) degrades search to FTS only.
	searchCache := search.NewCache()
	loadSearchCache(context.Background(), library, searchCache, log)
	library.SetEmbeddingHook(&searchHook{cache: searchCache, log: log})

	// Two goroutines, two queues (design.md §5): ingest pulls the Worker, and
	// enrichment works the item rows. Enrichment runs even with no Worker,
	// because an in-app save enters the same queue.
	workCtx, stopWork := context.WithCancel(context.Background())
	defer stopWork()

	go queue.NewEnricher(library, enrichmentProcessor(cfg, library, log), log).Run(workCtx)

	// Covers are fetched lazily: a card nobody scrolls to costs nothing, and the
	// page fetch has already spent its time (issue #49). A directory that cannot
	// be created is a startup failure, not a silent placeholder for every card.
	covers, err := cover.Open(filepath.Join(cfg.DataDir, "covers"),
		cover.HTTP{Client: fetch.New()}, log)
	if err != nil {
		return err
	}

	// Uploaded images live beside the covers in the content-addressed media
	// store; a directory that cannot be created fails startup like covers do.
	mediaStore, err := media.New(filepath.Join(cfg.DataDir, "media"))
	if err != nil {
		return err
	}

	// pending is what /api/pending shows: the saves still at the Worker. Nil is
	// a valid state and answers an empty list.
	var pending httpapi.PendingSource
	var doors httpapi.DoorSource
	var objects purge.ObjectDeleter
	var archiveClient httpapi.ArchiveClient
	var pollLoop *queue.Loop
	switch {
	case cfg.WorkerURL == "" && cfg.WorkerToken == "":
		log.Warn("no Worker configured; remote saves will not be pulled", "env", build.EnvWorkerURL)
	case cfg.WorkerURL == "" || cfg.WorkerToken == "":
		return fmt.Errorf("%s and %s must be set together", build.EnvWorkerURL, build.EnvWorkerToken)
	default:
		client, err := workerclient.New(cfg.WorkerURL, cfg.WorkerToken, build.Version())
		if err != nil {
			return err
		}
		pending = client
		doors = client
		objects = client
		archiveClient = client
		pollLoop = queue.NewLoop(queue.NewIngestor(client, library, log))
		go pollLoop.Run(workCtx)
		go (&archive.Loop{Store: library, Renderer: client, Log: log}).Run(workCtx)
	}

	go (&purge.Loop{Store: library, DataDir: cfg.DataDir, Objects: objects, Log: log}).Run(workCtx)
	go (&spaces.Loop{Store: library, Log: log}).Run(workCtx)
	go (&linkcheck.Checker{
		Store:   library,
		Fetcher: linkcheck.HTTPFetcher{Client: fetch.New(fetch.WithDocumentCap(extract.IsDocumentBody))},
		Log:     log,
	}).Run(workCtx)

	var embedder httpapi.QueryEmbedder
	if cfg.OpenRouterAPIKey != "" {
		embedder = enrichnova.New(enrichnova.Config{APIKey: cfg.OpenRouterAPIKey, Log: log})
	}

	// The reader's Listen control: on only when both the address and the
	// bearer token are configured. The token is never logged.
	var glimmerOpt httpapi.Option
	if cfg.GlimmerURL != "" {
		client, err := glimmer.New(glimmer.Config{BaseURL: cfg.GlimmerURL, Token: cfg.GlimmerToken})
		if err != nil {
			return fmt.Errorf("Glimmer listen setup: %w", err)
		}
		glimmerOpt = httpapi.WithGlimmer(client)
		// The address is not a secret but it is still a URL: the log says the
		// control is on rather than where Glimmer lives (logsafe redacts URLs).
		log.Info("glimmer listen is on", "env", build.EnvGlimmerURL)
	} else {
		log.Info("glimmer listen is off; the reader has no Listen control", "env", build.EnvGlimmerURL)
		glimmerOpt = httpapi.WithGlimmer(nil)
	}

	server := &http.Server{
		Addr: fmt.Sprintf(":%d", cfg.Port),
		Handler: httpapi.New(cfg, log, web.Assets(),
			httpapi.WithStore(library), httpapi.WithMedia(mediaStore), httpapi.WithPending(pending),
			httpapi.WithDoors(doors), httpapi.WithCovers(covers), httpapi.WithObjects(objects),
			httpapi.WithArchiveClient(archiveClient),
			httpapi.WithSimilarity(spaces.CacheSimilarity{Cache: searchCache, Threshold: cfg.SimilarityThreshold}),
			httpapi.WithSearch(searchCache, embedder),
			httpapi.WithPollStatus(func() httpapi.PollStatus {
				if pollLoop == nil {
					return httpapi.PollStatus{}
				}
				st := pollLoop.Status()
				return httpapi.PollStatus{
					Configured: true, LastPollAt: st.LastPollAt, LastOKAt: st.LastOKAt,
					NextPollAt: st.NextPollAt, LastError: st.LastError,
				}
			}),
			glimmerOpt,
		).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelError),
	}

	listening := make(chan error, 1)
	go func() {
		log.Info("harbor listening",
			"addr", server.Addr,
			"version", build.Version(),
			"deployment", cfg.Deployment,
			"data", cfg.DataDir,
			"update_dir", cfg.UpdateDir,
		)
		listening <- server.ListenAndServe()
	}()

	select {
	case err := <-listening:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		log.Info("shutdown requested")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown: %w", err)
		}
		return nil
	}
}
