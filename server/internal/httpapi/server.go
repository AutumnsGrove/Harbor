// Package httpapi is Harbor's whole HTTP surface: the JSON API the SvelteKit
// frontend calls, the liveness endpoint Docker and Meridian probe, the update
// signal endpoints the settings page writes, and the embedded frontend itself.
//
// Two rules shape everything here (design.md §3):
//
//   - The update endpoints write signal files with constant names. The app never
//     names an image and never lets a request choose a path.
//   - Identity is the Tailscale-User-Login header, not the peer address. Inside
//     Docker the peer is always the bridge gateway, so "is it loopback" cannot
//     tell the tailnet from the host (spike S10).
package httpapi

import (
	"context"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/build"
	"github.com/AutumnsGrove/Harbor/server/internal/cover"
	"github.com/AutumnsGrove/Harbor/server/internal/glimmer"
	"github.com/AutumnsGrove/Harbor/server/internal/media"
	"github.com/AutumnsGrove/Harbor/server/internal/purge"
	"github.com/AutumnsGrove/Harbor/server/internal/search"
	"github.com/AutumnsGrove/Harbor/server/internal/spaces"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
	"github.com/AutumnsGrove/Harbor/server/internal/workerclient"
)

const (
	// identityHeader is set and overwritten by `tailscale serve`. A tailnet
	// client cannot forge it (spike S10).
	identityHeader = "Tailscale-User-Login"

	// requestIDHeader is echoed for log correlation. Inbound values are only
	// trusted if they look like ours.
	requestIDHeader = "X-Request-ID"

	// Signal file names in HARBOR_UPDATE_DIR. They are constants, joined to the
	// directory and nothing else: no request value reaches a path.
	updateCheckFile     = "check"
	updateRequestFile   = "requested"
	updateAvailableFile = "available.json"
	updateStatusFile    = "status.json"

	// latestImage is the literal the watcher expects in `requested`. The app
	// must never write an image name or a digest: the watcher owns the
	// repository (design.md §3).
	latestImage = "latest"
)

func init() {
	// Go's table has no .webmanifest and the image has no /etc/mime.types, so the
	// manifest would be sniffed as text/plain and browsers would ignore it: no
	// install prompt, no icons, no share target.
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

// Server holds everything a handler needs. It deliberately holds no database:
// phase 0's endpoints must answer with the store absent, closed or corrupt,
// which is the same condition a broken restore creates.
type Server struct {
	cfg    build.Config
	log    *slog.Logger
	assets fs.FS
	files  http.Handler

	// scriptHashes are the CSP hashes of the frontend's inline bootstrap
	// scripts, read from the build's csp.json. Empty in tests and in a binary
	// built without a frontend.
	scriptHashes []string

	started time.Time
	now     func() time.Time

	// library is nil in phase-0 tests and in a binary built without a database.
	// /api/status answers either way; a count it cannot read is a log line, not
	// a failed request (design.md §3).
	library *store.Store

	// pending is nil when no Worker is configured. /api/pending then answers an
	// empty list, which is true: there is no queue to show.
	pending PendingSource

	// doors is nil when no Worker is configured: there are no public doors to
	// manage, and Settings says so.
	doors DoorSource

	// imports owns the one import the process is running (Settings → Import).
	imports *importManager

	// covers serves the stored page image. Nil answers 404 for every cover,
	// which is the same thing a failed fetch does (issue #49).
	covers *cover.Store

	// mediaStore holds uploaded/gallery images (phase 17). Nil answers 404.
	mediaStore *media.Store

	// similarity resolves similar_to_item; nil falls back to a scan over the
	// library's embeddings with the default threshold.
	similarity spaces.Similarity

	// objects is the Worker's DELETE /objects for a purge. Nil when no Worker
	// is configured: local media still goes, R2 keys are left for the sweep.
	objects purge.ObjectDeleter

	// searchCache is the in-memory embedding cache; embedder turns a typed
	// query into a vector. Either being nil degrades search to FTS only.
	searchCache *search.Cache
	embedder    QueryEmbedder

	// glimmer is the narration service for the reader's Listen control. Nil
	// means the control is not offered and the reader is unchanged.
	glimmer *glimmer.Client

	// archiveClient presigns archive R2 keys and renders an on-demand PDF. Nil
	// means the viewer says archives are not configured.
	archiveClient ArchiveClient

	// pollStatus reports the Worker poll loop's health for Settings → Status;
	// nil means no Worker is configured.
	pollStatus func() PollStatus
}

// PollStatus is what the Status page shows about the poll loop. Configured is
// false when no Worker is set, so the page can say that instead of "never".
type PollStatus struct {
	Configured bool
	LastPollAt time.Time
	LastOKAt   time.Time
	NextPollAt time.Time
	LastError  string
}

// PendingSource is the Worker's read-only pending list (design.md §5). It is an
// interface so the handler cannot claim, read a job's content or reach R2.
type PendingSource interface {
	Pending(ctx context.Context) ([]workerclient.Job, error)
}

// Option adds a dependency to a Server. It is a functional option so the
// phase-0 tests and the update endpoints keep their three-argument New.
type Option func(*Server)

// WithStore lets /api/status report the library's counts. Passing nil is the
// same as not calling it.
func WithStore(library *store.Store) Option {
	return func(s *Server) { s.library = library }
}

// WithCovers lets /api/items/{id}/cover serve the page image. Without it every
// card keeps its placeholder.
func WithCovers(covers *cover.Store) Option {
	return func(s *Server) { s.covers = covers }
}

// WithMedia lets uploads and item galleries use the content-addressed media
// store. Without it the media routes answer 404/503.
func WithMedia(store *media.Store) Option {
	return func(s *Server) { s.mediaStore = store }
}

// WithPending lets /api/pending show the saves that are still at the Worker.
func WithPending(source PendingSource) Option {
	return func(s *Server) { s.pending = source }
}

// WithSimilarity lets Spaces resolve similar_to_item through the configured
// implementation and threshold.
func WithSimilarity(sim spaces.Similarity) Option {
	return func(s *Server) { s.similarity = sim }
}

// WithPollStatus gives /api/status the Worker poll loop's last poll and error.
func WithPollStatus(status func() PollStatus) Option {
	return func(s *Server) { s.pollStatus = status }
}

// WithObjects lets a purge ask the Worker to delete R2 keys.
func WithObjects(objects purge.ObjectDeleter) Option {
	return func(s *Server) { s.objects = objects }
}

// WithSearch gives search its embedding cache and query embedder.
func WithSearch(cache *search.Cache, embedder QueryEmbedder) Option {
	return func(s *Server) {
		s.searchCache = cache
		s.embedder = embedder
	}
}

// WithGlimmer turns on the reader's Listen control. Passing nil is the same as
// not calling it: no Listen button, no listen routes, the reader unchanged.
func WithGlimmer(client *glimmer.Client) Option {
	return func(s *Server) { s.glimmer = client }
}

// WithArchiveClient lets the archive/viewer routes presign R2 keys and render
// an on-demand PDF. Passing nil leaves them answering 503.
func WithArchiveClient(client ArchiveClient) Option {
	return func(s *Server) { s.archiveClient = client }
}

// New builds a Server around an embedded frontend. assets is web.Assets() in the
// binary and an in-memory fs in tests.
func New(cfg build.Config, log *slog.Logger, assets fs.FS, opts ...Option) *Server {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s := &Server{
		cfg:          cfg,
		log:          log,
		assets:       assets,
		files:        http.FileServerFS(assets),
		scriptHashes: loadScriptHashes(assets),
		started:      time.Now(),
		now:          time.Now,
	}
	s.imports = newImportManager(s.log)
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Handler returns the whole middleware chain. Order matters and mirrors
// design.md §3: recover → request id → structured log → security headers →
// compress → Host check → identity lock → handler. Compression sits inside the
// log so its byte count is what crossed the wire, and inside the headers so the
// CSP and Cache-Control are already set when the body is wrapped.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.only(http.MethodGet, s.healthz))
	mux.HandleFunc("/api/version", s.only(http.MethodGet, s.version))
	mux.HandleFunc("/api/busy", s.only(http.MethodGet, s.busy))
	mux.HandleFunc("/api/status", s.only(http.MethodGet, s.status))
	mux.HandleFunc("/api/usage", s.only(http.MethodGet, s.usage))
	mux.HandleFunc("/api/items", s.items)
	mux.HandleFunc("/api/items/lookup", s.only(http.MethodGet, s.lookupItem))
	mux.HandleFunc("/api/items/upload", s.only(http.MethodPost, s.uploadItem))
	mux.HandleFunc("/api/items/", s.itemByPath)
	mux.HandleFunc("/api/media/", s.mediaByPath)
	mux.HandleFunc("/api/spaces", s.spacesCollection)
	mux.HandleFunc("/api/spaces/preview", s.only(http.MethodPost, s.spacePreview))
	mux.HandleFunc("/api/spaces/", s.spaceByPath)
	mux.HandleFunc("/api/space-groups", s.spaceGroupsCollection)
	mux.HandleFunc("/api/space-groups/", s.spaceGroupByPath)
	mux.HandleFunc("/api/doors", s.only(http.MethodGet, s.listDoors))
	mux.HandleFunc("/api/doors/", s.doorByPath)
	mux.HandleFunc("/api/pending", s.only(http.MethodGet, s.pendingJobs))
	mux.HandleFunc("/api/attention", s.only(http.MethodGet, s.attention))
	mux.HandleFunc("/api/attention/dismiss-all", s.only(http.MethodPost, s.dismissAllAttention))
	mux.HandleFunc("/api/attention/retry-all", s.only(http.MethodPost, s.retryAllAttention))
	mux.HandleFunc("/api/search", s.searchHandler)
	mux.HandleFunc("/api/suggestions", s.suggestionsCollection)
	mux.HandleFunc("/api/suggestions/", s.suggestionByPath)
	mux.HandleFunc("/api/bulk", s.only(http.MethodPost, s.bulk))
	mux.HandleFunc("/api/import", s.only(http.MethodPost, s.importStart))
	mux.HandleFunc("/api/import/status", s.only(http.MethodGet, s.importStatus))
	mux.HandleFunc("/api/import/cancel", s.only(http.MethodPost, s.importCancel))
	mux.HandleFunc("/api/tags", s.tagsCollection)
	mux.HandleFunc("/api/tags/", s.tagByPath)
	mux.HandleFunc("/api/highlights/", s.highlightByPath)
	mux.HandleFunc("/api/notes/preview", s.only(http.MethodPost, s.notePreview))
	mux.HandleFunc("/api/update/check", s.only(http.MethodPost, s.updateCheck))
	mux.HandleFunc("/api/update/available", s.only(http.MethodGet, s.updateAvailable))
	mux.HandleFunc("/api/update/start", s.only(http.MethodPost, s.updateStart))
	mux.HandleFunc("/api/update/status", s.only(http.MethodGet, s.updateStatus))
	mux.HandleFunc("/", s.static)

	return s.chain(mux)
}

// chain is the middleware order itself, in one place. Handler hands it the mux;
// tests hand it a handler they need to drive through the real stack (a panic,
// say) without rebuilding the order and letting the copy drift.
func (s *Server) chain(next http.Handler) http.Handler {
	return s.recover(s.requestID(s.logging(s.securityHeaders(s.compress(s.hostCheck(s.identityLock(s.sameSite(next))))))))
}

// only enforces the method itself instead of letting ServeMux answer 405 in
// plain text, so a client never has to parse two error formats.
func (s *Server) only(method string, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			w.Header().Set("Allow", method)
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		handler(w, r)
	}
}
