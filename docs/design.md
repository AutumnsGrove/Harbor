# Harbor — design

Distilled from [the research thread](research-thread.md), 2026-11-03. This is the *current best
shape*, not a spec. Anything marked **OPEN** is genuinely undecided — see
[open-questions.md](open-questions.md).

---

## 1. The concept

One inbox for links, notes, images, quotes — saved in one motion, never filed by hand. AI figures
out what each item is and organizes it. Search is associative, not folder-shaped.

The product is **the save gesture**, not the library UI. Raindrop is easy; mymind is easier. The
library only has to be good enough to trust and search.

**Non-goals for v1:** browser extension, native mobile app, sharing/collaboration, multi-user,
public profiles. (See §11 for why each is deferred.)

### v1 scope (settled 2026-11-03)

- **Save:** links, notes, **and images**. Images take two paths: in-app saves write to the
  potato's disk first; remote saves (Telegram, Shortcut) are uploaded to R2 by the Worker at
  ingestion, then pulled down to the potato. Either way the potato keeps a local copy and R2 keeps
  a durable copy.
- **Organize:** AI `kind` (12 kinds) + AI tags + **optional manual tags** + **Smart Spaces**,
  with a global tag manager and multi-select bulk actions.
- **Read:** reader view, **highlights, and annotations on highlights**.
- **Front doors:** in-app save composer, Telegram bot, iOS Shortcut (these two are public, via the
  Worker), and two tailnet-only pages — the quick-save page and the Android PWA share target.
- **Import:** Raindrop CSV and Netscape HTML, so the switch from the paid service is real.
- **Read later:** an optional hand-curated collection, not a read/unread state. The library stays
  a library; a queue product is a later version if it's ever wanted.
- **Editing:** Markdown notes. Every field is editable after saving: title, note, summary, tags, kind, link, the original and saved dates, the picture and Read later (phase 16, #149). A field edited by hand is never overwritten by a later read of the page or a re-save.
- **Delete:** Recently deleted for 30 days, then purge.
- **Not:** browser extension, native app, public sharing, collaboration, multi-user. Sharing is a
  deliberately separate, much later project (§10); nothing in v1 is shaped around it.

This is bigger than the original "weekend MVP". The build order phases it so save + search is
usable before images, highlights, and spaces land; nothing in this list is cut.

---

## 2. Hard constraints

| Constraint | Consequence |
|---|---|
| The potato is RAM-starved (already runs her-go, SearXNG, AdGuard, Unbound, Polaris) | No headless Chromium, no local embedding model, no Postgres/Meilisearch stack on it. |
| The potato is tailnet-only | It cannot receive inbound calls from the public internet. |
| Saves must work from anywhere, instantly | A tailnet-only save endpoint is disqualified — Tailscale-on-iOS Shortcuts fail silently when the VPN isn't up. |
| One user, low volume (~20–100 saves/month) | No need for a search cluster, job framework, or auth system. |
| Must be cheap | Free tiers: Workers, D1, R2, Browser Rendering; OpenRouter cents. |
| Must be ownable/portable | SQLite file on disk; export must be trivial. Data ownership was the whole point. |
| Same stack as the rest of the homelab | Go + embedded SvelteKit in one binary; Docker on the potato; GHCR + digest-pinned updater. |

---

## 3. Stack and deployment (settled 2026-11-03)

Follows the established shape from Warbler, Polaris, and bwmon — a Go binary with the SvelteKit
build embedded, shipped as a small Docker image, built and published by GitHub Actions, and updated
by a host-side watcher. The potato never builds Harbor and never holds a host-installed binary; it
pulls one digest-pinned image like every other service in the homelab.

### The build

- **Backend:** Go, module `github.com/AutumnsGrove/Harbor`, server under `server/`, entry point
  `server/cmd/harbor`. Static binary, `CGO_ENABLED=0`, distroless final image, non-root. Go 1.27 is
  the target toolchain, matching the sibling services.
- **Frontend:** SvelteKit in `web/`, built to static `web/build`, embedded with
  `//go:embed all:build` (see Warbler's `web/embed.go`). No Node at runtime; one artifact to ship.
  **`web/build/` is never committed** — only a `.gitkeep` placeholder is tracked. `make build`,
  CI and the Docker frontend stage all build it fresh, so source and output cannot drift.
- **SQLite:** [`modernc.org/sqlite`](https://pkg.go.dev/modernc.org/sqlite) — pure Go, no cgo, so
  cross-compiles stay trivial. Same as Polaris and Ivy.
- **AI:** all AI goes through **Nova** (`github.com/AutumnsGrove/nova`), the in-house Go agent
  harness, with one OpenRouter key. Three surfaces:
  - `decide` + `typesafe/jev-1.16` for **classification** (typed choice questions, probabilities,
    no generated text).
  - `provider/openrouter` + `deepseek/deepseek-v4.1-flash-1214` for **tags, summary, title**, and
    the same model (it accepts image input) for **OCR / image description / image tags**.
  - `embed` + `perplexity/pplx-embed-v1-0.6b` (1024 dims) for **vectors**. Nova's embed primitive
    has landed (`embed`, `embed/openrouter`; issue
    [#49](https://github.com/AutumnsGrove/nova/issues/49) is still open for bookkeeping). Harbor
    is its first consumer and can use `embed.NewRoles` with an `index` role pinned to 1024 dims.
  Enrichment is a pipeline of one-shot calls, not an agent loop. `message.Parts` carries images to
  the vision-capable chat model. Nova is pinned to a commit or tag in `go.mod`. S11 (2026-11-18)
  confirmed the repository is **public**, so no `GOPRIVATE` or build secret is needed; the tested
  commit is `ef460da` (`v0.5.1-0.20261116000603-ef460da11cfc`), which carries `embed`,
  `embed/openrouter` and `embed.NewRoles`.
- **Version string:** `r<commit count>.<short sha>`, stamped with `-ldflags -X`, shown in Settings
  and in `/healthz`.
- **Makefile** with the usual targets: `dev`, `web`, `build`, `test`, `docker`, `docker-run`,
  `deploy`, `clean`. `build` depends on `web`; `clean` removes `web/build/*` and restores the
  `.gitkeep`.

### Why embed the frontend

One process to run, one binary to ship, no reverse proxy for static assets, no Node on a box with
almost no RAM. The SvelteKit app is served by the Go server, so auth, host checks, and the identity
lock apply to the UI and the API identically — there is no separate static origin to misconfigure.

### Packaging and publishing (settled 2026-11-18)

Harbor is one more container in the homelab sequence, not a binary deployed by hand. The pattern is
copied from Warbler, Ivy and Polaris:

- **Nothing built is committed.** `web/build/` is git-ignored except a `.gitkeep`; `bin/` is
  ignored; the Go binary exists only inside the image. `.dockerignore` excludes `.git`, `data/`,
  `update-signal/`, `node_modules`, `web/build` and the local caches, so the image context is
  source only.
- **The Dockerfile builds both halves.** A `node:22-bookworm` frontend stage runs
  `pnpm install --frozen-lockfile` and `pnpm build`, pinned to `--platform=$BUILDPLATFORM` so it
  runs once natively rather than under QEMU. A `golang:1.27-alpine` stage is pinned the same way and
  cross-compiles with `CGO_ENABLED=0`; only the tiny distroless runtime stage is assembled per
  target arch. The runtime carries the CA certificates it needs for outbound HTTPS, runs as uid
  1000 on a read-only rootfs, and labels the image with
  `org.opencontainers.image.source=https://github.com/AutumnsGrove/Harbor` so GHCR links it to the
  repository.
- **GitHub Actions publishes one image per commit.** On a push to `main` that passes every test
  job, the publish job in `ci.yml` builds `linux/amd64` + `linux/arm64`, tags
  `ghcr.io/autumnsgrove/harbor:latest` and the short SHA, stamps
  `r<commit count>.<short sha>`, and uses the GitHub Actions layer cache. Pull requests never push.
  A manual `workflow_dispatch` can publish a deliberately broken tag for the phase-0 rollback
  drill without touching `latest`.
- **The potato never builds.** Compose pulls the image; the host watcher resolves and pins the
  digest in `.env`. If the pull fails, the GHCR package is probably private: make it public (or log
  the potato in to GHCR) once, at first publish.

The division is the same one used everywhere else in the homelab: GitHub owns the build, the
registry owns the artifact, the potato owns the data.

### Container

```yaml
# docker-compose.yml at the repo root, like Warbler's, so Meridian's compose actions find it
services:
  harbor:
    # No `build:` on the potato. The image comes from GHCR; only a developer
    # running `docker compose up --build` builds locally from the same Dockerfile.
    image: ${HARBOR_IMAGE:-ghcr.io/autumnsgrove/harbor:latest}
    restart: unless-stopped
    env_file: [.env]                    # digest pin + secrets; see below
    user: "${HARBOR_UID:-1000}:${HARBOR_GID:-1000}"
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    tmpfs: ["/tmp"]
    healthcheck:                        # distroless has no curl; the binary checks itself
      test: ["CMD", "/app/harbor", "healthcheck"]
      interval: 30s
      timeout: 3s
      retries: 3
    ports:
      - "127.0.0.1:${HARBOR_HOST_PORT:-8897}:8080"
    volumes:
      - ./data:/data
      - ./update-signal:/update-signal
```

- **Port 8897** (loopback only; `tailscale serve` is the only way in). S7 on 2026-11-18 found
  **8895 already held by Pixelsort** (`pixelsort-pixelsort-1` publishes `127.0.0.1:8895`, and
  `tailscale serve` already proxies `:8895`). 8893 is Sepia, 8894 is reserved for Coffer, 8896 is
  Outpost; 8897 was free on both loopback and the tailnet. Re-check with `ss -ltn` anyway, because a
  new service can appear before deploy day.
- **Data:** `~/Harbor/data/` — `harbor.db` (+ WAL), `archives/` if anything is ever stored
  locally, `backups/` for the pre-update snapshot.
- **Deployment mode:** `HARBOR_DEPLOYMENT=docker`, surfaced in Settings.
- **`.env`** (mode 600, never committed) carries: `HARBOR_IMAGE` (the digest pin the watcher
  rewrites — it must preserve every other line), `HARBOR_UID/GID/HOST_PORT/DEPLOYMENT`,
  `HARBOR_DATA_DIR=/data`, `HARBOR_UPDATE_DIR=/update-signal`, `HARBOR_ALLOWED_LOGIN` (the one
  Tailscale login), `HARBOR_ALLOWED_HOSTS`, `HARBOR_WORKER_URL`, `HARBOR_WORKER_TOKEN` (the
  `potato` credential), and `OPENROUTER_API_KEY`.
- **`HARBOR_HOST_PORT` is the published port; `HARBOR_PORT` is the port the process listens on.**
  Two names on purpose: `.env` flows into the container, so a single variable could not mean
  "8897 on the host, 8080 inside" without the app binding the wrong one. The binary defaults to
  8080 and `HARBOR_PORT` is never set in `.env`; compose publishes `${HARBOR_HOST_PORT:-8897}` at
  `127.0.0.1` and maps it to the container's 8080.
- **One binary, several subcommands** (`harbor serve|healthcheck|snapshot|import|export|backup|
  restore|replay`). The image is distroless, so CLI work runs as
  `docker compose run --rm harbor <subcommand>` (container stopped) or
  `docker compose exec harbor /app/harbor <subcommand>` (running).

### The update path (inherited, not reinvented)

This is the Warbler pattern, copied deliberately so there is one thing to understand across the
homelab:

```
Settings ──[Check]──► update-signal/check
                            │  harbor-update.path sees the file
                            ▼
                    harbor-update.service (oneshot)
                            │  resolve :latest -> digest
                            ▼
                    update-signal/available.json
Settings ──[Update]─► update-signal/requested (contents: "latest")
Meridian tap ───────► systemctl start harbor-update.service  (no file)
                            │
                            ▼
                    1. pin the new digest in .env
                    2. `harbor snapshot --pre-update` (VACUUM INTO + integrity check)
                    3. pull + recreate
                    4. poll /healthz for up to 120s
                    5. healthy -> result "ok"; otherwise restore snapshot,
                       re-pin the old digest, recreate, result "failed"
```

- The app **never names an image**. It writes `requested` with the literal `latest`; the watcher
  owns the allowed repository and accepts only `<repo>@sha256:<64 hex>`.
- A **bare start is an update**. Meridian's Update action starts `harbor-update.service` with no
  signal file, so the watcher treats that as "resolve `latest`, pin, snapshot, pull, recreate,
  health-check, roll back on failure". Settings and the timer use the same script.
- A `harbor-tick.timer` every 10 minutes refreshes a heartbeat and catches missed signals. It
  never updates on its own.
- `docs/update.md` is the operator page (a phase-0 deliverable, modeled on Warbler's): signal files,
  digest-only rule, health window, snapshot restore, GHCR visibility, and what to do when an update
  fails.
- Endpoints: `GET /healthz` (public to Docker/Meridian, two fields), `GET /api/version`,
  `POST /api/update/check`, `GET /api/update/available`, `POST /api/update/start`,
  `GET /api/update/status`, `GET /api/busy`.
- Meridian target: `kind: compose`, `dir: /home/autumn/Harbor`, `service: harbor`,
  `update: { kind: unit, unit: harbor-update.service }`. Ready-to-copy tile/target/observe snippets
  live in `deploy/meridian/` (phase 0), mirroring Warbler's.
- Full tile, vital, allowlist, observed-unit, and homelab-repo checklist:
  [docs/meridian.md](meridian.md). Do not wire any of it before `/healthz` exists on the box.
- The watcher never updates `docker-compose.yml`, the units, or the script themselves — those come
  from the checkout on the potato (`cd ~/Harbor && git pull && deploy/install.sh`).
- Rollback matters more here than for Warbler: SQLite migrations only go forward, so the snapshot
  restore is not optional.
- A rollback (like any restore) drops items created since the snapshot. Remote saves in that gap are
  recovered by `harbor replay --since <snapshot time>`, which re-opens recent *done* Worker jobs
  (§4 job lifecycle, §11). In-app saves made inside the rollback window are the accepted loss.

### Access control

Same four layers as Warbler: tailnet → `Host` check → Tailscale identity lock
(`Tailscale-User-Login`) → app (no CORS, strict CSP, bundled assets, non-root, read-only rootfs).

**How the lock really works.** `tailscale serve` proxies from 127.0.0.1 and *adds* the identity
header, and inside Docker a published port makes the peer address the bridge gateway, so "is the
peer loopback" cannot tell the tailnet from the host. The rule is therefore header-based: every
request needs `Tailscale-User-Login` equal to `HARBOR_ALLOWED_LOGIN`, with exactly two exemptions —
`GET /healthz` and `GET /api/status`, which are exempt only on a path match **and** only when the
header is absent (host-local callers: Docker, Meridian). Counts only; neither exposes content.

S10 measured this on the potato on 2026-11-18: a real tailnet request carried
`Tailscale-User-Login`, `Tailscale-User-Name`, `X-Forwarded-For` and `X-Forwarded-Proto: https`; a
forged `Tailscale-User-Login` sent from the tailnet was **overwritten** with the real login; the peer
inside the container was always `172.17.0.1` (the Docker bridge gateway); and a host-local `curl`
carried no identity header. `X-Forwarded-For` is diagnostic only — never use it as identity, and
never accept the peer address as proof of loopback.

**Egress (a deliberate difference from Warbler).** Harbor must reach `openrouter.ai`, the Worker,
and — because fetching saved pages is its job — arbitrary public sites. A hostname allowlist is
therefore impossible. The controls are (1) the in-app SSRF guard, enforced at dial time, which
refuses loopback, RFC1918, link-local, the Tailscale CGNAT range `100.64.0.0/10`, the Tailscale
ULA `fd7a:115c:a1e0::/48`, `*.ts.net`, `0.0.0.0` and non-80/443 ports; and (2) a host firewall rule
(`DOCKER-USER`) denying the container those same ranges, so a bug in (1) cannot reach the tailnet.

### What CI does

On every push: `gofmt`, `go vet`, `go test -race`, pnpm check/test/build, the no-outside-addresses
frontend check, the packaging checks (`git ls-files web/build` is only `.gitkeep`, `.dockerignore`
excludes build output), and the functional Playwright smoke (no screenshot or visual-regression
comparison; see [plans/testing.md](plans/testing.md)). On a push to `main` that passes every job, the
publish job builds `linux/amd64` + `linux/arm64` and publishes `ghcr.io/autumnsgrove/harbor` tagged
`latest` and the short SHA. The potato only ever pulls; it never builds. A pull request never pushes,
and a failing test never produces an image.

## 4. Architecture

### The split: write path vs read path

```
 public internet                          tailnet
┌──────────────────────────┐          ┌──────────────────────────────┐
│ Cloudflare Worker        │          │ the potato                   │
│                          │          │                              │
│ POST /save + /upload     │          │ web UI (read-write)          │
│ D1: jobs queue           │◄─────────│ poll loop (outbound only)    │
│ Browser Rendering        │  GET     │ SQLite + FTS5 + vectors      │
│ done jobs kept (replay)  │  /jobs   │ image files (local copy)     │
│ R2: intake + mirror      │          │ HTML parsing                 │
│                          │          │ OpenRouter enrichment        │
│                          │          │ (Polaris tool deferred)      │
└──────────────────────────┘          └──────────────────────────────┘
        ▲                             ▲
        │ HTTPS                       │ Tailscale
   in-app / Telegram / Shortcut / quick-save page
```

**Blob split (revised 2026-11-03):** the Worker is the ingestion point for every remote save, so
it uploads remote blobs to R2 *immediately* — streaming the request body straight to R2, then
writing the D1 job row with the key and SHA-256. The potato pulls the blob down on its next poll,
verifies the hash, and keeps the local copy that the UI serves from. In-app saves invert it: write
locally, mirror up to R2 afterwards. R2 is therefore both the durable intake buffer and the
off-box copy; the potato's local copy is what makes the app fast and independent of R2.

Worker-rendered archives (screenshot/PDF/HTML) follow the same intake rule: the Worker writes them
straight to R2 because it has no route to the potato.

**Why this and not the obvious direction:** a Worker has no route into a tailnet — not slow, not
insecure, *no route*. So the potato is the HTTP **client**. It dials out to Cloudflare and pulls
work. That also means: no tunnel, no exposed port, no public IP, nothing to firewall, and the
potato can be asleep or rebooting while saves still land.

### Division of responsibility

| | Cloudflare Worker (public) | potato (tailnet) |
|---|---|---|
| Role | Always-on front door + renderer | Enrichment worker + database |
| Owns | `POST /save` + `/upload`, D1 queue (done jobs retained), R2 intake/mirror, Browser Rendering | SQLite + FTS5 + in-process vectors, local image files, HTML parsing, OpenRouter calls, embeddings, UI |
| Can read library | **never** | yes |
| Reachable from | public internet | outbound only |
| Fails when | almost never | fan dies, reboot, power cut |
| At risk | queue entries + unclaimed R2 blobs | the library itself — database **and** local images |
| Cost | $0 on free tier | $0 |

**Security property:** a public **door** token can only append. A leaked `shortcut` token means
someone can add junk — not read, not claim, not presign, not delete, not enumerate. That holds
because tokens carry a **scope** (below): door tokens can call `/save` and `/upload` and nothing
else, and the claim/read/delete surface answers only to the separate `potato` token, which never
leaves the potato. Scope is enforced in the Worker and tested for every route.

**The asymmetry to respect:** the library's meaning lives on the potato — the database is the one
thing that cannot be rebuilt. R2 holds durable copies of blobs (and the intake copy of every remote
save), but a bucket full of orphaned images is not a library. Back up the database and the media
mirror; don't over-engineer the Worker.

### Worker API and token scopes (settled 2026-11-04)

One table, so no phase has to discover a route on its own. Scope `door` = `telegram`, `shortcut`
(public); scope `potato` = the one credential held by the potato. A door token on a `potato`
route is a 403 with no side effects.

| Route | Scope | Phase | Purpose |
|---|---|---|---|
| `POST /save` | door | 1 | enqueue a link/note job |
| `POST /upload` | door | 1 | stream one file to R2, enqueue its job |
| `POST /telegram/webhook` | Telegram secret header **and** owner id | 4 | Telegram updates → jobs |
| `GET /healthz` | none | 1 | `{status, version}`, no D1 read |
| `POST /jobs/claim?limit=N&kinds=` | potato | 1 | atomically claim up to N oldest claimable jobs; `kinds` (link,note,upload) lets the potato claim only what it can process yet |
| `GET /jobs/pending` | potato | 1 | queued + claimed jobs, **read-only** — feeds the pending cards |
| `POST /jobs/:id/done` / `/failed` | potato | 1 | close a job (idempotent) |
| `GET /jobs/replay?since=` | potato | 1 | recent *done* jobs, to re-ingest after a rollback/restore |
| `GET /presign?key=` | potato | 1 | short-lived S3-style GET URL for one known key |
| `PUT /mirror/<key>` | potato | 6 | upload an in-app blob (`media/…`) — the potato holds no R2 credentials |
| `DELETE /objects` | potato | 9 | purge: delete R2 keys for hard-deleted items |
| `POST /render` | potato | 11 | render HTML / screenshot / PDF for a URL into R2 |
| `PUT /backups/<name>` (+ list, delete) | potato | 12 | nightly snapshot upload, retention |
| `GET/POST /admin/tokens…` | potato | 4 | list (no secrets), rotate, revoke door tokens; last-seen per door. Rotating `telegram` also re-points the webhook at the new secret |

Cron triggers (Worker): lease reclaim every 5 min, daily orphan sweep. Public read surface: none.

---

## 5. Save path

Two ingestion routes on the Worker:

- `POST /save { link?, note?, title? }` → writes a `queued` row in D1 and returns `200` in ~50 ms.
- `POST /upload` (raw body only — no multipart parsing in the Worker — one file per request, so one
  file is one job and one item) → **streams the body straight into R2**
  (`env.BUCKET.put(key, request.body)` — never buffered in the Worker), then writes the D1 job row
  with `r2_key`, `content_type`, and `bytes`. Metadata travels in headers/query
  (`Content-Type`, `X-Harbor-Filename`, optional `?link=`/`?note=`/`?title=`, size-capped).
  The Worker never buffers the body, but the edge does de-chunk and buffer it before the isolate
  runs, which is why a `Content-Length` is always present — even for a chunked request (S1). The
  25 MB cap is therefore a **guarantee**, checked before `put`, not best effort; a request without
  one is treated as having no body. A client that lies about the length cannot exceed the cap (the
  runtime reads exactly that many bytes and discards the rest), but what it declares is what lands
  in R2, so a mislabelled upload becomes a silently truncated blob — the potato verifies size and
  SHA-256 when it pulls the blob down, and hashes it there because hashing a 25 MB stream in a
  Worker would mean buffering it. Only
  Telegram groups several files into one item (below).

Both are token-gated and rate-limited, with a content-type allowlist and a hard size cap. A remote
save is "accepted" the moment its blobs are in R2 and the job row exists — the potato catching up
is enrichment, not acceptance.

Front doors (settled):

1. **In-app save composer** — paste a URL, write a note, upload images. The UI already runs on the
   potato, so this writes to the local database and enters the same enrichment queue directly; it
   does not round-trip through the Worker.
2. **Telegram bot** — a **dedicated bot** (own token, Worker webhook, isolated from Mira). Accepts
   links, text notes, photos, documents, and albums; albums group by `(chat_id, media_group_id)`.
   The best mobile gesture, and the only door that handles "save this thought" as naturally as
   "save this URL." Only the owner is served: the Worker checks the sender against
   `TELEGRAM_OWNER_ID` before any D1 write, and drops everyone else with a 200 (a bot username is
   public). Bot API downloads cap at 20 MB, so that — not 25 MB — is Telegram's effective file limit
   and the rejection reply says so.
3. **iOS Shortcut** — the share sheet → `POST /save` on the Worker with a `shortcut` bearer token.
   The only share-sheet door that works when the potato is asleep or the VPN is off.
4. **Tailnet pages** — the **quick-save page** (one input box on the phone's home screen) and the
   **Android PWA `share_target`**. Both post to the potato's own `POST /api/items`, so both need
   the VPN, carry no token, and work with the Worker unreachable. A web manifest `share_target` is a
   plain form POST that cannot attach a bearer header, and the PWA is served from the tailnet
   origin, so it can never be a public door; iOS has no `share_target` at all, which is exactly why
   the Shortcut exists. Saves are attributed `quick` and `share` respectively.

Considered and dropped: floccus (it targets WebDAV/Nextcloud, not arbitrary JSON), the browser
bookmarklet, email-to-save, a Mac launcher/Raycast hotkey, and a browser extension (Manifest V3 +
store review + breaking on Chrome updates is the single biggest reason not to build this
yourself).

### Re-saving is a merge, not a duplicate

One canonical item per canonical URL. Saving an existing URL:

- appends the new note (separated, timestamped), unions tags, keeps Read later state,
- refreshes metadata, archive, and screenshot,
- bumps `saved_at` (the last-saved time, which the home grid sorts on) so the item resurfaces,
  unless the person set `saved_at` by hand, in which case their date stays; `created_at` keeps the
  original date and `updated_at` tracks edits;
- leaves a hand-edited title or summary alone (`items.edited_fields`, §7).

Canonicalisation lowercases the host, strips the fragment and common tracking parameters
(`utm_*`, `fbclid`), and keeps the rest of the query. A manual **Refresh** action on an item runs
the same path without adding a note. `items.url` carries a partial unique index that deliberately
includes soft-deleted rows, so re-saving a URL that sits in Recently deleted **restores that item
and merges** into it instead of creating a second one. The pre-canonicalisation URL is kept in
`items.url_original`, so a later fix to the canonicalisation rules can recompute keys.

### Import

`Settings → Import` (and a CLI for big files) accepts **Raindrop CSV** and **Netscape HTML**:

- CSV: title, note, excerpt, URL, tags, created date, cover, and highlights are preserved
  (Raindrop's own `id` becomes `import_ref`); Raindrop collections become **manual
  Spaces**, and a `favorite` row joins a seeded manual Space named **Favourites**. The exact column
  set is confirmed against a real export in spike S9: `id,title,note,excerpt,url,folder,tags,created,
  cover,highlights,favorite`, one flat folder per row. `highlights` is **prose**, not structured
  rows — a cell is one or more `Highlight:`-prefixed blocks separated by a blank line, with no
  colour and no separate annotation — so each block becomes one `highlights` row whose quote is the
  block text, anchored as `imported`, and rejoining an item's rows reproduces the cell. Imported
  items get `saved_at = created_at`, so they sit at their historical position instead of flooding
  "recent".
- HTML: URL, title, and folder; folders become manual Spaces.
- Import is idempotent by canonical URL and merges like a re-save, so running it twice is safe.
- Imported items enter the normal enrichment queue — no special pipeline.
- **No mymind importer in v1.** Their export is `cards.csv` plus files and desktop-only; Raindrop
  and Netscape HTML cover the real library. Revisit only if an actual mymind export lands on disk.

### The pending window

Remote doors have a gap between "save accepted" and "item in the library" (poll interval, or
longer if the potato was asleep). The blob is already safe in R2 during that gap, so the pending
card can even show it from a short-lived signed URL. In-app saves skip the gap by writing locally. For the rest, this must
be visible, or the tool loses trust:

- Settled: the potato calls the Worker's read-only `GET /jobs/pending` (queued + claimed, no side
  effects) and the UI renders those as greyed-out cards at the top. Opening the UI triggers an
  immediate refresh; otherwise it follows the 30 s loop. Claiming is a separate call
  (`POST /jobs/claim?limit=N`) and the loop **drains** — it keeps claiming until the queue is empty —
  so ten Telegram saves are ten items in seconds, not five minutes.

Do not skip this. "I saved it and it vanished" is the failure that kills adoption.

### Job lifecycle (settled 2026-11-04)

Two queues exist and they must not be confused: the **Worker's job queue** (delivery) and the
**potato's enrichment queue** (`items.state`).

1. **Ingest** (fast, never touches a model): claim → pull blobs from R2 (hash while streaming) →
   canonicalise → insert or merge the item, record blobs, set `state='queued'`, and **only then**
   `POST /jobs/:id/done`. The job is done when the save is durable on the potato — not when
   enrichment finishes. (Marking done after enrichment would let the 10-minute lease expire during
   the hour-long retry window and double-process the job.)
2. **Enrich** (slow): driven entirely by the item row — `state`, `attempts`, `next_attempt_at`,
   `last_error`, and `priority` (interactive saves outrank an import backlog). Ingest and enrichment
   run as separate stages so a slow model call never delays the pending→item transition.
3. **The Worker keeps done jobs** (and their `incoming/` blobs) — never hard-deleted by the Worker.
   After a rollback or restore, `harbor replay --since <time>` re-ingests them; ingest is
   idempotent by canonical URL and sha256, so replay is always safe.
4. **Failure is two different things.** A job the potato cannot ingest (bad envelope, missing blob)
   is reported `failed` with `attempts` incremented, and after 4 attempts is parked and surfaced.
   An item whose *enrichment* fails keeps its job done and retries 3× over ~an hour on the item.

---

## 6. Enrichment pipeline

Enrichment is one-at-a-time, with a `sleep`, on purpose: concurrency is what turns a 60 MB spike
into a 300 MB OOM on this box. It is a *separate stage* from ingest (§5 job lifecycle), ordered by
`priority` then `next_attempt_at`, so a freshly saved link is never stuck behind an import backlog.

Per job:

1. **Fetch** the URL through the SSRF guard (§3 access control) with a `Content-Length` cap
   and a timeout, both chosen by what answered: **5 MB** for a page, **40 MB** for a document,
   decided from the `Content-Type` header before a byte of the body is read (issue #74 — arxiv alone
   will never fit under the page cap, and the ten rows that failed on it declared up to 38.7 MB).
   Stream to a temp file, so the cap bounds disk and time rather than RSS.
2. **Parse from disk** with `go-readability` + `goquery` so peak RSS stays flat. A PDF is parsed the
   same way, from the same temp file, by `ledongthuc/pdf` addressed by offset (S6: ~50 ms/page, flat
   ~20 MB): its text layer becomes `content_text`, and a document with no text layer is filed ready
   with a badge instead of failing (issue #74; OCR is #99). A 4 MB HTML doc
   parsed into a DOM is 40–80 MB resident — the only real memory spike in the system. Store the
   readable text (`content_text`) and Markdown (`content_md`, what the reader renders), and parse
   JSON-LD/microdata (schema.org Recipe, Product, Book, Movie, Place, VideoObject,
   ScholarlyArticle) into `details_json` — the data behind the per-kind pages. An LLM extraction
   is a fallback only for a kind that proves it needs one.
3. **Ask the Worker to render** (asynchronously; the result is recorded when it arrives and never
   gates steps 4–7). The save's own transaction queues an `archive_jobs` row (migration 0009) and a
   separate archive loop calls `POST /render` — priority jobs for new saves first, then the
   scheduled backfill — so the enrichment pass never waits on a browser. Every save gets a
   single-file **HTML** archive and a **screenshot** (used as the card); **PDF is on demand**.
   Bytes go to R2 and the potato stores the R2 keys. Rendered archives are the one blob type that
   skips local storage.
4. **Classify** through Nova's `decide` with Jev (`typesafe/jev-1.16`): a `choice` question over
   the 12 kinds — **article, product, book, recipe, video, tweet, note, image, paper, podcast,
   place, movie** — plus optional `noul` checks (`is_paywalled`, `is_video`). `article` is the
   catch-all for written pages and unclassifiable links (including code repos); the model is never
   allowed to answer `unknown`. Typed answers with probabilities, no text to parse.
   **The cover's feel** is a second, small `decide` call (same Jev model, prompt `feel.v1.md`): one
   `choice` question asking which of the eight painted covers the page feels like (`ember`, `tide`,
   `moss`, `dusk`, `paper`, `lamp`, `storm`, `clay`, phase 15), from the page's text and never the
   site's palette. It is its own request on purpose: Nova's `decide` rejects a choice answer outside
   its criteria, so a missing or invented feel can only fail *this* call — the pipeline logs it, files
   the item with `cover_feel` blank and the seeded fallback draws. The answer is stored in
   `items.cover_feel` when empty and recorded in `usage_calls` under `feel`.
5. **Tag + summarize** with `deepseek/deepseek-v4.1-flash-1214`: 3–6 tags, a two-sentence summary,
   a cleaned title. Free-form text, strict JSON schema, prompt version stored.
6. **Embed** with Nova's `embed` surface and `perplexity/pplx-embed-v1-0.6b` (1024 dims). The
   vector is unnormalized, so compare with cosine; store it as a BLOB.
7. **Write** the row + FTS5 + vector, mark the D1 job done.

**A video whose page will not open is filed, not failed.** YouTube answers a plain fetch from a
datacenter IP with `/sorry/` — measured, spike S8, and it cost 371 of the potato's 421 video saves
their whole pass. The public oEmbed endpoint is keyless and unblocked, so a YouTube URL whose fetch,
extraction or text comes back empty is filed from it instead: the video's own title (only over a
placeholder), `kind=video`, the channel as `author` and the still in `details_json`, state `ready`,
and `prompt_version='oembed.v1'`. **No model call and no tags**: there is no text to read, and
inventing either would be a lie the UI cannot take back. Phase 7 finds those rows by that marker and
gives them a transcript and a real pass. Anything that is not a video URL keeps the normal failure
path. These rows wear the same amber walled badge and explanation as a refused page (`Walled()`
matches both markers), their cover falls back to the still in `details_json` when `og_json` has none,
and Try again requeues them — clearing the marker and making a non-ok transcript due again.

**A refusal is not an absence.** oEmbed answers 401 or 403 for a video whose owner disabled
embedding, or which is behind a sign-in — a video that plays perfectly well in a browser. Those are
filed `ready` too, from the page's own `og:title` when the page gave one and otherwise from the title
the save already carried, with `extract_error` saying what the item does not have rather than
returning it to Needs attention. Only a 404, or a refusal with no title to file it under, stays a
failure. Treating the two as one answer retired five real saves, and a retry could never have
changed it (issue #79).

**A wall is not a failure either.** 401, 403 and 451 mean the site will not serve *this client*, and
about 40 of the library's failed rows were one of those — a paywall, a bot wall, a sign-in. Nothing
about a retry could change the answer, and the save is hers: the title, the note and the source URL
are all still there. So the row is filed `ready` from what the save already carried, with
`prompt_version='wall.v1'` as the marker — the same idiom as `oembed.v1`, and it is not a prompt,
which is the point — and `extract_error` saying it is behind a wall. **No model call**: there is no text to read, and a summary invented from a title is a
lie in the library. The card shows the imported title and an amber **walled** badge, and it is not
in Needs attention. It is not retried on a schedule either — a wall that lifts is a wall we find out
about when she taps retry, which clears the marker and the reason.

**A dead link is not a failure either.** 404 and 410, and a host that no longer resolves at all
(NXDOMAIN), are the page being gone. The row is filed the same way — `ready`, from what the save
has, `prompt_version='dead.v1'` — and `link_status='dead'` with `last_checked_at` stamped is the
badge: the amber **link dead**. That column is phase 11's, and this is the same answer its checker
would reach, so the checker keeps it current (a link that comes back flips it to `ok`) instead of
disagreeing with it. The archive, when there is one, is still what opens.

**Being told to wait is a promise, not a fault.** A 429 says the page is there and this client is
asking too often; parking the row after a few minutes throws away a save that a slower retry would
have filed. A rate-limited answer therefore gets its own budget — 15 minutes, 45 minutes, 3 hours,
12 hours, then parked — and is the one cause that outlives the three-try budget below. 5xx, a
timeout and a broken answer stay the normal budget: the origin being down for an hour is not a
promise about later.

**The fetcher presents a browser's User-Agent.** This reverses the earlier honest-`Harbor/0`
decision, deliberately (open-questions P1). A browser UA is what makes uniqlo answer at all — 16 of
23 timeouts were that one shop, which answers 200 in under a second for a browser and never answers
`curl/8` — and it is what most of the 403s were punishing. The cost is real and it is accepted: once
we look like a browser, a page that serves us a JavaScript shell is our own doing. It is not called a
broken save, though — a body with no readable text still goes to the model with the title and Open
Graph tags it does carry, which is how The Strand's paywalled page was filed — and only a save with
nothing at all to file it under fails. The UA lives in the fetch client as one constant
(`BrowserUserAgent`), so the next reversal is one line and one paragraph here.

**Items with no URL** (typed notes) skip fetch, extract, render and classification: `kind` is
`note`, and they still get tags, a summary and an embedding. **Image items** take the image path
below, where the vision call supplies the kind.

**Image jobs** (Telegram photo, upload, pasted image) take a different path, and which direction
they travel depends on where they started:

1. **Get the bytes.** Remote images are already in R2 — the claimed job carries `r2_key`; the
   potato streams them down and hashes them in the same pass. In-app images are already on local
   disk.
2. **Store locally**, content-addressed at `data/media/<sha256>` (dedupe for free), and generate a
   thumbnail. The hash computed during the download becomes the `media.sha256` and the local
   filename.
3. **Look** with `deepseek/deepseek-v4.1-flash-1214` (image input): kind, tags, OCR text, a
   one-line description, dominant colours. Thumbnails (max 1600px) are generated on the potato
   with Go's `image` package, so the Worker stays tiny.
4. **Embed** OCR + description with the same `pplx-embed-v1-0.6b` model so images are searchable
   by their contents.
5. **Mirror up.** In-app images upload to R2 in the background and fill in `media.r2_key`; remote
   images are already there.
6. **Write** the row(s), mark the job done.

The same content-addressed layout means an image that arrives twice (once from Telegram, once
pasted into the app) is stored once, whichever door got there first.

**Document jobs** (PDFs, uploaded files, `application/pdf` URLs):

1. **Extract the text layer locally** with a pure-Go PDF library; that text feeds FTS5 and the
   embedding.
2. **Detect a scan:** if the text layer is empty or tiny relative to the page count, render the
   first ~10 pages and OCR them with `deepseek/deepseek-v4.1-flash-1214` (image input). Cap the
   pages per document so a 400-page scan cannot run up a bill.
3. **Store the file** content-addressed like any other blob; PDF archives stay on demand.
4. **Write** the media row plus the extracted text, mark the job done.

The cap and the text-vs-scan threshold are config values, not hard-coded guesses.

**Video and podcast jobs** (YouTube and similar, v1):

1. **Fetch the transcript through Tavily's Extract API** (`TAVILY_API_KEY`), not the Worker and not
   in a local child process. The potato's IP is walled by Google's `/sorry/` page and the caption
   endpoint answers 200 with 0 bytes without a browser PO token (spike S8, 2026-12-18), so the page
   is read on Tavily's side and Harbor keeps the stamped transcript lines from its answer. No
   cookies, no login, no browser stack. Extract the video id and post the watch URL. Record
   `transcript_lang` from the first `HARBOR_TRANSCRIPT_LANG` entry (default `en`); the text itself
   is whatever transcript Tavily's page read returns.
2. **Throttle the fetches.** One video fetch at a time process-wide, a 2 s minimum gap between
   fetches, 429 backoffs of 8 s and 20 s, and a 1 h cache of successes. Podcast fetches (the episode
   page, its feed and the published transcript) serialise and take a 2 s minimum gap per host. A
   failed answer or a page with no stamped transcript is `error` or `unavailable`, never a failed
   save.
3. **Store it** in `transcript_text` (trimmed at 500,000 runes and kept `ok`; an extracted page
   over 4 MB is `too_large`), `transcript_lang`, `transcript_state` and `transcript_fetched_at`,
   and feed it to FTS5 and the embedding alongside the title and description.
4. **If no captions exist**, mark the item `transcript_state = 'unavailable'` and keep it — a
   missing transcript must never fail the save or the enrichment.
5. **Podcasts** are best-effort the same way: follow the episode page to its feed and use a
   published `<podcast:transcript>` link (Podcasting 2.0) if one exists; otherwise leave the state
   `unavailable` rather than transcribing audio in v1. No audio or enclosure URL is ever fetched.
6. **Reuse and retry.** An `ok`, `unavailable` or `too_large` outcome is reused for 30 days; `error`
   is retried on the next pass. A refetch that does not come back `ok` never replaces a stored
   transcript, and a video with an `ok` transcript skips the page fetch.

The source is not a stable public API, so the implementation must degrade
quietly: the transcript is a stored column and a retryable fetch, never a reason a save fails. See
[plans/spikes.md](plans/spikes.md) S8 for the numbers.

Failures: retry **3× with backoff over ~an hour** — tracked on the item (`attempts`,
`next_attempt_at`, `last_error`), not on the Worker job — then park the item as `failed` with the
error kept. A rate-limited answer (429) gets a longer budget, 5 tries over ~16 hours, because being
asked to slow down is a promise that the page will still be there. The UI shows a dismissible
**"needs attention"** strip with one-tap retry; failures are never silent, and only a *broken* save
reaches it — a wall and a dead link are filed, badged and left alone. A bad URL must never wedge the
queue.

**Cost reality check (measured 2026-11-21):** four live saves — a six-ingredient recipe page, two
article pages of ~1,500–2,000 tokens, and one typed note — cost **$0.000788 in total, about
$0.0002/save**, at the models above. Per save it ranged from $0.00012 (recipe) to $0.00030 (a note
whose summary ran long). That is well under the **$0.001/save** this section budgeted, and under a
dollar a year at realistic volume. The expensive subscription tier wasn't paying for inference; it
was paying for the UI and the gesture.

**Re-measured 2026-11-22 on the scored set:** 41 live saves cost roughly **$0.0015 each** — write
calls of $0.0011–$0.0017, with 250–340 completion tokens and the same `MaxTokens: 800`. Token counts
are in line with the first run, so the difference is **price per token, not usage**, for the same
requested and served model. At personal volume either figure is dollars a year, so nothing here
changes a decision; but the **$0.001/save** budget above is no longer met, and if the higher figure
holds it should be revised to $0.002 rather than the cap or the model changed. Re-check at 100 real
saves (`make enrich-score` prints what a run cost).

---

## 7. Data model (sketch — **OPEN** in details)

```sql
-- Migration 0001 creates every table below (schema reconciled 2026-11-04). Later phases only ALTER
-- to add a column, and the phase plan says so. Run with PRAGMA foreign_keys=ON.
CREATE TABLE items (
  seq             INTEGER PRIMARY KEY AUTOINCREMENT, -- FTS5 rowid; AUTOINCREMENT = never reused
  id              TEXT NOT NULL UNIQUE,              -- the public id (uuid)
  url             TEXT,                              -- canonicalized; NULL for pure notes
  url_original    TEXT NOT NULL DEFAULT '',          -- exactly what was saved, pre-canonicalisation
  title           TEXT NOT NULL DEFAULT '',
  note            TEXT NOT NULL DEFAULT '',          -- the user's own words (Markdown)
  kind            TEXT NOT NULL DEFAULT 'article',   -- one of the 12 kinds; never 'unknown'
                                                     -- (URL-less notes are written as 'note')
  kind_source     TEXT NOT NULL DEFAULT 'default',   -- default|ai|manual; manual is never overwritten
  summary         TEXT NOT NULL DEFAULT '',
  content_text    TEXT NOT NULL DEFAULT '',          -- extracted plain text, feeds FTS5
  content_md      TEXT NOT NULL DEFAULT '',          -- extracted Markdown; the reader renders this
  details_json    TEXT NOT NULL DEFAULT '{}',        -- per-kind fields from JSON-LD (recipe, product, place…)
  og_json         TEXT NOT NULL DEFAULT '{}',        -- cover, description, site, author, published, excerpt
  tags_text       TEXT NOT NULL DEFAULT '',          -- denormalised tag names, for FTS5 only
  source          TEXT NOT NULL DEFAULT 'app',       -- app|telegram|shortcut|quick|share|import
  import_ref      TEXT NOT NULL DEFAULT '',          -- Raindrop id / bookmark path, for re-import
  -- enrichment queue (the potato's queue; the Worker's job is already done by now)
  state           TEXT NOT NULL DEFAULT 'queued',    -- queued|enriching|ready|failed
  priority        INTEGER NOT NULL DEFAULT 0,        -- 0 interactive save; -1 bulk/import backlog
  attempts        INTEGER NOT NULL DEFAULT 0,
  next_attempt_at DATETIME,
  last_error      TEXT NOT NULL DEFAULT '',
  prompt_version  TEXT NOT NULL DEFAULT '',          -- the prompt that wrote the row, or the marker
                                                     -- when no prompt did: wall.v1, dead.v1, oembed.v1
  extract_version TEXT NOT NULL DEFAULT '',          -- ties to highlights.anchor_json.text_hash
  extract_error   TEXT NOT NULL DEFAULT '',
  enriched_at     DATETIME,
  -- transcripts
  transcript_text  TEXT NOT NULL DEFAULT '',         -- captions/transcript, feeds FTS5
  transcript_state TEXT NOT NULL DEFAULT '',         -- ''|ok|unavailable|error|too_large
  transcript_lang  TEXT NOT NULL DEFAULT '',
  transcript_fetched_at DATETIME,
  -- link health
  link_status     TEXT NOT NULL DEFAULT 'ok',        -- ok|dead|error (scheduled checker; a 404 during
                                                     -- enrichment writes 'dead' too)
  last_checked_at DATETIME,
  deleted_at      DATETIME,                          -- NULL = live; purged after 30 days
  -- three clocks: when it was made, when it was last saved, when it was last edited
  created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, -- original date (import preserves it)
  saved_at        DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, -- last save; re-save bumps; home sorts on this
  updated_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP  -- last edit
  -- phase 16 (migration 0007), after the columns above: edited_fields TEXT NOT NULL DEFAULT '' (the
  -- sorted, comma-separated set of fields a person changed by hand; enrichment and re-save skip
  -- them), cover_source TEXT NOT NULL DEFAULT '' ('' or page = the page's og:image, custom =
  -- cover_key, none = the painted cover), cover_key TEXT NOT NULL DEFAULT '' (the cover-store ref
  -- of an uploaded image or pasted address)
  -- phase 17 (migration 0012), after the columns above: queue_mode TEXT NOT NULL DEFAULT ''
  -- (''|fetch|summarize; an explicit item-page force carries its mode to the enrichment loop)
);
-- Includes soft-deleted rows on purpose: re-saving a deleted URL restores + merges (§5).
CREATE UNIQUE INDEX items_by_url ON items(url) WHERE url IS NOT NULL AND url <> '';
CREATE INDEX items_by_saved ON items(saved_at DESC) WHERE deleted_at IS NULL;
CREATE INDEX items_queue ON items(state, priority DESC, next_attempt_at);

CREATE TABLE tags (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE);
-- A merge leaves the old spelling behind as an alias, so a re-import or a
-- future AI tag maps back to the canonical tag instead of recreating it.
CREATE TABLE tag_aliases (
  alias  TEXT PRIMARY KEY,
  tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE
);
CREATE TABLE item_tags (
  item_id TEXT    NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  tag_id  INTEGER NOT NULL REFERENCES tags(id)  ON DELETE CASCADE,
  source  TEXT    NOT NULL DEFAULT 'ai',  -- ai|manual
  PRIMARY KEY (item_id, tag_id)
);
CREATE INDEX item_tags_by_tag ON item_tags(tag_id);

-- Originals live on the potato; R2 is a mirror. One row per item attachment; the file is shared by sha256.
CREATE TABLE media (
  id            TEXT PRIMARY KEY,
  item_id       TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  kind          TEXT NOT NULL,              -- image|pdf|file (thumbnails are derived files, not rows)
  filename      TEXT NOT NULL DEFAULT '',
  content_type  TEXT NOT NULL DEFAULT '',
  bytes         INTEGER NOT NULL DEFAULT 0,
  sha256        TEXT NOT NULL,              -- content address + mirror integrity
  width         INTEGER,
  height        INTEGER,
  local_path    TEXT NOT NULL,              -- relative to data/media
  r2_key        TEXT NOT NULL DEFAULT '',   -- set once mirrored (or the incoming/ key for remote saves)
  pdf_text_state TEXT NOT NULL DEFAULT '',  -- ''|text|ocr|empty
  derived_at    DATETIME,                   -- thumbnail generation time, for the re-derive sweep
  created_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX media_by_item ON media(item_id);
CREATE INDEX media_by_sha ON media(sha256);   -- reference counting before any unlink or R2 delete

-- Reader highlights; anchor is a text-position selector, not a CSS path.
CREATE TABLE highlights (
  id          TEXT PRIMARY KEY,
  item_id     TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  quote       TEXT NOT NULL,
  note        TEXT NOT NULL DEFAULT '',    -- annotation on the highlight
  color       TEXT NOT NULL DEFAULT 'amber', -- amber|magenta|teal|blue
  anchor_json TEXT NOT NULL,               -- quote + prefix/suffix + ordinal + text_hash (+ source)
  detached    INTEGER NOT NULL DEFAULT 0,  -- 1 = could not be re-anchored; shown separately
  created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX highlights_by_item ON highlights(item_id);

-- Smart Spaces: 'auto' is rule-driven, 'saved' is an explicit query,
-- 'manual' is hand-curated (Read later, imported Raindrop collections).
CREATE TABLE spaces (
  id         TEXT PRIMARY KEY,
  slug       TEXT UNIQUE,                  -- non-NULL only for system spaces; 0001 seeds 'read-later'
  name       TEXT NOT NULL,
  kind       TEXT NOT NULL DEFAULT 'auto',
  rule_json  TEXT NOT NULL DEFAULT '{}',   -- see open-questions H3 for the exact vocabulary
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE space_items (
  space_id TEXT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
  item_id  TEXT NOT NULL REFERENCES items(id)  ON DELETE CASCADE,
  PRIMARY KEY (space_id, item_id)
);
CREATE INDEX space_items_by_item ON space_items(item_id);
-- AI suggestions: never become Spaces by themselves; dismissals are remembered by fingerprint.
CREATE TABLE space_suggestions (
  id          TEXT PRIMARY KEY,
  fingerprint TEXT NOT NULL UNIQUE,        -- hash of the suggested rule
  label       TEXT NOT NULL,
  rule_json   TEXT NOT NULL,
  state       TEXT NOT NULL DEFAULT 'pending', -- pending|accepted|dismissed
  created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Worker-rendered snapshots (never stored locally; referenced by key). Latest copy only.
CREATE TABLE archives (
  item_id        TEXT PRIMARY KEY REFERENCES items(id) ON DELETE CASCADE,
  html_key       TEXT NOT NULL DEFAULT '',
  screenshot_key TEXT NOT NULL DEFAULT '',
  pdf_key        TEXT NOT NULL DEFAULT '',   -- on demand
  bytes          INTEGER NOT NULL DEFAULT 0,
  content_hash   TEXT NOT NULL DEFAULT '',   -- detect a changed page on re-archive
  created_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Written explicitly in the same transaction as the item (no triggers). Because it is an external
-- content table, every update/delete must first issue the FTS 'delete' command with the OLD column
-- values, so the store reads the old row inside the transaction.
CREATE VIRTUAL TABLE items_fts USING fts5(
  title, summary, content_text, transcript_text, note, tags_text,
  content='items', content_rowid='seq'
);

CREATE TABLE item_embeddings (
  item_id      TEXT PRIMARY KEY REFERENCES items(id) ON DELETE CASCADE,
  model        TEXT NOT NULL,        -- e.g. perplexity/pplx-embed-v1-0.6b
  dims         INTEGER NOT NULL,     -- 1024 for pplx-embed-v1-0.6b; stored, never assumed
  content_hash TEXT NOT NULL,        -- skip re-embedding unchanged rows
  vec          BLOB NOT NULL,        -- float32 little-endian; no extension needed
  created_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Bookkeeping
CREATE TABLE processed_jobs (        -- Worker job ids already ingested: makes ingest/replay idempotent
  job_id  TEXT PRIMARY KEY,
  item_id TEXT,
  done_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE import_runs (           -- resumable imports; the canonical URL set is the idempotence key
  id TEXT PRIMARY KEY, file_sha256 TEXT NOT NULL, state TEXT NOT NULL,
  checkpoint INTEGER NOT NULL DEFAULT 0, counts_json TEXT NOT NULL DEFAULT '{}',
  started_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, finished_at DATETIME
);
CREATE TABLE task_runs (             -- the in-process scheduler's memory, so a reboot never skips a day
  name TEXT PRIMARY KEY, last_run_at DATETIME, last_ok_at DATETIME, last_error TEXT NOT NULL DEFAULT ''
);
CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at DATETIME NOT NULL);
```

Migration numbering is **strictly sequential in merge order** (`0001`, `0002`, …), named for the
phase that introduced them (`0003_transcripts.sql`). Phases 4–10 may be built in any order, so a
phase never claims a number in advance.

Later columns live in their phase's migration, never in the block above —
`TestMigration0001IsDesignSection7Verbatim` and `TestStructsMatchDesignDDL` hold that block to the
shipped `0001_init.sql` verbatim. So far: phase 14 adds `space_groups(id, name, position,
created_at)`, `spaces.icon`, `spaces.group_id` and `items.attention_dismissed_at`; phase 15 adds
`items.cover_feel`; phase 11 adds `items.last_text_hash` (the link checker's observed-text baseline)
and `items.paywalled` (the classifier's paywall flag for the amber badge).

Still undecided: multiple attachments per item (the table allows it; the UI picks).

Embedding dimension is deliberately not hard-coded: `model` plus `content_hash` per row makes a
model swap detectable and re-embeddable, and the brute-force cache reads whatever is stored.

---

## 8. Search

- **FTS5** for keyword search — built into SQLite, no extra process, good enough for one user.
  Columns: title, summary, content_text, transcript_text, note, and `tags_text` — a denormalised
  copy of the item's tag names on `items`, refreshed in the same transaction whenever a tag is
  added, removed, renamed or merged, so typing "rust" finds items tagged `rust`.
- **Exact brute-force cosine** over embeddings held in a process-local slice, loaded at startup and
  appended by the indexer — *not* `sqlite-vec`. Polaris already does exactly this (its
  `docs/plans/embeddings.md` sets the revisit point at ~50k vectors); at one user's library scale
  an ANN index is pure complexity, and `sqlite-vec` would force cgo into an otherwise pure-Go,
  static binary. `perplexity/pplx-embed-v1-0.6b` returns **unnormalized** 1024-dim vectors, so
  normalize on write (or divide during cosine) — never use inner product on them. Vectors live in
  `item_embeddings.vec` as a `BLOB`; SQLite stays the source of truth, the in-memory slice is a
  cache with a rebuild path.
- Combine keyword + semantic into one ranked list with reciprocal rank fusion. Ranking weights
  are tunable and are the one thing left to fit against real data. Defaults: `k=60`,
  `w_fts=1.0`, `w_vec=0.8`; vector hits join the fused list only at cosine ≥ 0.3, related items
  at ≥ 0.6 (max 6).
- **S3 measured (2026-12-17, Apple M2):** reading and decoding 10k 1024-dim BLOBs from SQLite takes
  46.5 ms (`store.BenchmarkAllEmbeddings10k`), normalising them into the cache takes 19.3 ms and
  41.8 MB (40.96 MB of float32 + ~0.85 MB overhead), and a top-50 cosine query is 11.4 ms
  single-threaded (34 ms at 30k, 57 ms at 50k). Boot load is ~66 ms plus the query's 11 ms. Peak RSS
  on the M2 is 102 MB for the SQLite read benchmark and 139 MB while the input rows and cache
  coexist during boot; the steady-state cache is 41.8 MB — the spike's original ~60 MB gate was
  revised to ~42 MB steady state and under ~200 MB transient boot peak at 10k. Never measured on
  the potato itself — re-check there before trusting the numbers at scale. The brute-force slice
  stands; **revisit at 50k** (latency and ~200 MB of vectors), never by vibes.
- **Instant search:** results update as you type (~200 ms debounce, minimum 2 characters), with
  filter chips for kind, tag, source, and date. There is no separate search page or submit step.
- Later, maybe: colour/brand/visual search (mymind's "Same Vibe" is cosine similarity over
  embeddings you're already generating).

---

## 9. UI (SvelteKit, embedded)

Five surfaces, no folders and no settings maze:

- **Home** — one bar and the grid. The phone's bar is `‹ Spaces`, the active Space's name, the hazard
  button (only while there are undismissed failures) and Select, with the floating bottom band
  (Talk to Harbor · search · plus); the desktop's bar is the sidebar toggle, the wordmark, the centred
  search pill, the hazard button and Settings, with the bottom band keeping the Talk to Harbor slot
  left and the save plus right. Pending cards first, then the recent grid (ordered by `saved_at`).
  **Masonry layout, explicitly** — variable-height cards (covers, screenshots, images, note text), not
  a uniform grid. Cards show media, kind, title, tags. The search pill carries the instant, hybrid
  search and its kind/tag/source/date filter chips. First run shows a two-path empty state:
  **Import Raindrop** or **Paste a first link**.
- **Multi-select** — long-press or the select button enters a bulk bar: Delete, Tag, Add to Space,
  Refresh. Built for cleaning up an import.
- **Save composer** — URL, Markdown note, up to 10 images, and a Read later switch; it warns when the link is already saved and will merge. Reachable from Home and from the quick-save page on
  the phone. Same endpoint shape as the remote doors, written locally. A save with only images is a
  ready `image` item; a save with a URL and images merges the link and attaches the pictures.
- **Item** — media, AI + manual tags, Markdown note (rendered with a preview toggle), summary,
  source, archive link, and a quiet **related items** row (3–6 similar items from the embedding
  index). Every field editable: a pencil on the title, **Edit details** for the link, summary and
  both dates, and **Change picture**, **Use the page's picture** and **Remove** for the cover.
  Renaming happens here only: cards carry no edit control. **Add images** attaches pictures to
  the item's **Pictures** gallery. **Fetch page again** and **Summarize again** force an explicit
  re-read or model rewrite while keeping hand edits (phase 17); **Delete** moves it to Recently
  deleted. **Refresh** re-runs metadata/archive.
- **Reader** — extracted article view with select-to-highlight and an annotation field. Highlights
  are also listed on the item. **Articles only in v1**; PDFs and archived pages are view-only.
- **Archive viewer** — the HTML archive opens in a **sandboxed viewer with scripts disabled**
  (an isolated R2 origin, no forms, no JS). Reader text is the default; the raw file is also
  downloadable. The app never renders archived HTML unsandboxed.
- **Settings** — version, update check/apply (Warbler pattern), import, tag manager (rename,
  merge, delete), Needs attention, export, and a **Status** page (last poll, queue depth, last backup,
  mirror lag, disk, last link check).

**Spaces are a shelf, not a chip cloud.** A Space is `auto` (evaluates live from its rule), `saved`
(a named query) or `manual` (membership: Read later, imported collections). The Spaces list is a
second screen on the phone (`‹` from the grid; Settings lives behind the gear on that screen, so the
phone's grid bar stays one row) and a floating drawer on the desktop (top-left button, closed on every
load, closed by Escape, a click outside or picking a Space), rendered by one component. Rows are
grouped under headings the person names in the UI — created, renamed, reordered and deleted in the
list's edit mode — with per-Space icons picked in the editor from a curated set (inline paths, no
icon runtime; unknown keys fall back to a folder) and a count at the right. "Everything" is the first
row. No chips sit above the grid; the AI suggestion banner stays on the Spaces screen. Masonry columns
are chosen in Settings per device class: 1–2 on phones (default 2), 1–6 on tablets and desktops
(default 4). Colour/brand/visual search is a later addition, not a v1 surface.

**Failures wait on their own page.** Failed saves are never rendered inline in the feed. **Needs
attention** lists every undismissed failure — Retry and Dismiss per row, Retry all / Dismiss all — and
a dismissal persists (`items.attention_dismissed_at`), cleared by a retry or by a new failure of the
same save. The hazard button in the bar (and a Settings row that shows a count pill only when there is
one) exists only while something is undismissed; at zero it is gone. The copy says what the save lost
in the person's words (title, summary, tags), never a stage or a Go error.

**The floating band** holds Talk to Harbor at the left (issue #127 owns its flow; the slot ships
without a dead button) and the save plus at the right on both widths; on the phone the search pill
sits between them, and on the desktop the search pill floats centred in the top bar instead. The
same band is rendered on the Spaces overview screen as well, so search and saving work from there
(2026-12-18).

### Visual direction (settled 2026-11-03; mockup in `design/mockup/`)

**Dark only**, with one reference: the clickable mockup in [`design/mockup/`](../design/mockup/README.md).
Three directions were explored (Lantern, Chart Room, Quiet Gallery) and blended: Lantern's top bar and
4-column masonry; Chart Room's teal-black ground and chart magenta; Quiet Gallery's
single grotesque face, borderless cards and details on hover. Phone follows a native two-column
pattern with a floating glass bar.

- **Colour has three jobs.** Magenta = something you can act on (Save, active chip, focus, selection).
  Amber = something waiting on you (pending saves, needs attention, dead links, Read later). Teal =
  healthy or mirrored. Nothing else is coloured. The mockup has a switch that turns amber off.
  The one exception is **the lamp** (2026-11-27): the wordmark's lit core and the few brand moments
  (empty, waiting, arriving), in amber's hue so that "lit" and "waiting" read as one family.
- **Wordmark** (2026-11-27): lowercase `harbor` in the one face, the `o` drawn as a ring around the lamp
  (`Wordmark.svelte`). Explored in `design/wordmark.html`.
- **App icon** (2026-12-15, #114): the harbor at dusk seen from across the water: three rows of docks
  stepping toward you, one boat tied up alongside the middle row, and the lamp at the end of the nearest
  dock with its light on the water. One master, `design/icon/harbor.svg`, flat fills only (the sky is
  bands, every glow is stacked translucent shapes, never a gradient); it is also the favicon. Full-bleed,
  the near dock reaches past the 80% circle a launcher may crop to, so the maskable set comes from
  `design/icon/harbor-maskable.svg`: the same file framed tighter, only the transform on `#frame`
  changed, which `pwa.test.ts` holds to. Render with `homelab/scripts/make_icons.sh
  design/icon/harbor.svg web/static design/icon/harbor-maskable.svg` and commit the output. Meridian's
  icon is this same harbor from straight above, in Meridian's own colours.
- **Depth is allowed, borders still are not.** Cards and covers carry a tinted shadow (`--lift`) and lift
  on hover. A save with no picture gets one of eight simple abstract covers — `ember`, `tide`, `moss`,
  `dusk`, `paper`, `lamp`, `storm`, `clay` — chosen by a Jev `decide` question (`cover_feel`) and drawn as
  inline SVG from the item id (phase 15); the item id picks one as the fallback and while a save is
  still being read, and the item page carries a picker to override the model. Headings run 700 at 48 px with
  -0.04em tracking so hierarchy comes from weight and scale, not colour.
- **One face**, Schibsted Grotesk, including the reader. No serif, no mono except inline code.
- **No borders.** Separation is surface tone and space; the one hairline is the 7% rule between list rows.
- **Per-kind item pages** for all 12 kinds (recipe ingredients and method, video chapters and transcript,
  product price (current, from JSON-LD; a price-history trend is deferred), paper abstract and text-layer state, place address and hours, and so on).
- **Highlights have four colours** (amber, magenta, teal, blue), stored in `highlights.color`.
- **Dead links and paywalls are badges, not errors**: a card gets an amber "Link dead" badge and keeps
  its archive, with "archived on <date>" beside it on the item page; `is_paywalled` is stored on
  `items.paywalled` and shows as an amber "Paywalled" badge, while a transient check failure is a
  quieter amber "Couldn't check" (phase 11, 2026-12-24).
- **Recently deleted lives in Settings**, with Restore and Delete now.
- **Keyboard shortcuts** on desktop: `/` search, `n` new save, `g h` home, `j k` move, `x` select, `?` list.
- **Settings pages:** Tags, Spaces, Import, Recently deleted, Sources and tokens, Needs attention,
  Status, Export and backup, Shortcuts, Design system.
- Tokens: [`design/mockup/css/tokens.css`](../design/mockup/css/tokens.css) is the source of truth.

**PWA:** installable (manifest, icons, full-screen) and an Android `share_target` — which is
tailnet-only (it posts to the potato; iOS has no `share_target`, the Shortcut covers iOS). A **shell
service worker** precaches this build's own files and serves the shell cache-first (homelab project-start
§2.16, #115), so a Home Screen launch paints immediately on a slow tailnet instead of staring at a black
screen. **No data is ever cached**: `/api/*` and `/healthz` go to the network untouched, the library stays a
live round trip to the potato, and offline reading is not a v1 promise. The shell is not one of Harbor's
answers — it is the same bytes for every user and every library — which is why caching it is safe and
caching the library is not.

---

## 10. Deferred integrations (not in v1)

### Sharing — much later, and a separate project

Public sharing is not scoped into the core buildout. When it arrives it will be a **separate
Cloudflare Worker and R2 bucket dedicated to shared snapshots**: the potato pushes explicitly chosen
items to it (the secret lives only on the potato), the Worker serves unlisted links, and revoking
deletes the prefix. This is the same pattern as pixelsort-go's share Worker
(`pixelsort-go/PLAN.md` §6b). Consequences for now: the intake Worker described in §4 has no read
route and must never grow one, and the data model needs nothing extra. Revisit when it is wanted.

### Polaris integration

The research thread kept circling a `search_bookmarks()` tool for Polaris, but Polaris does not
support MCP servers today and this is not a v1 concern. Parked deliberately: no MCP endpoint, no
read-only SQLite mount, no schema coupling.

If it comes back, the likely shape is a small read-only HTTP/MCP surface owned by Harbor, not
Polaris reading the database directly. Until then, the library's job is to be good on its own.

---

## 11. Operations

- **Blob layout:** local originals are content-addressed at `data/media/<sha256[0:2]>/<sha256>`,
  with generated thumbnails alongside. Content addressing gives dedupe and a hash to verify every
  copy. Thumbnails are derived and rebuildable; originals are not.
- **R2 key schemes:** `incoming/<job-id>/<n>` (remote intake), `media/<sha[0:2]>/<sha>` (in-app
  mirror), `archives/<item-id>/<html|screenshot|pdf>`, `backups/<date>.db.zst`. The same bytes
  arriving by both doors briefly occupy two R2 objects; every R2 delete (purge, supersede) is
  reference-counted by key *and* by `media.sha256`, exactly like local unlinks.
- **R2 intake keys:** the Worker streams uploads to `incoming/<job-id>/<n>`, because it cannot hash
  a streamed body before writing it. The potato hashes on pull and records the real SHA-256; the
  R2 object is left where it landed and referenced by `media.r2_key`. (A later normalisation pass
  could copy it to a content-addressed key, but nothing depends on that.)
- **Mirror directions:** remote saves go **in** via the Worker; in-app saves go **up** via an
  idempotent background task that uploads any `media` row with an empty `r2_key` through the Worker's
`PUT /mirror/<key>` (`potato` scope — the potato holds no R2 credentials). Mirror failures
  never block saves; they show as a "not mirrored" count in Settings.
- **Orphan cleanup:** if an R2 upload succeeds but the D1 insert fails, the object is unreferenced.
  A daily Worker cron deletes `incoming/` objects older than 7 days with no matching job row. The
  reverse case — a job row whose object is gone — is a retryable `failed` job, not data loss.
- **Backup:** nightly `VACUUM INTO` (never `.backup` — the online-backup API livelocked against a
  live writer on this box once already; see `homelab/docs/coffer.md`), compressed and tiered from
  day one, → R2 with **30 daily snapshots**, plus an `rsync` copy to the MacBook Air
  (`100.94.193.102`) when it's online — a host-side script, ideally pulled by the Mac, since the Mac
is often asleep and a distroless container has no rsync. This is the Vaultwarden pattern, reused.
Keep only the last 3 snapshots on the potato's SD card (30 live in R2). A snapshot can exceed the
Worker's single-request body limit once embeddings and text pile up, so the backup route accepts a
multipart upload. The database
  **and** the media mirror are both required for a real restore. Test the restore.
- **Encryption:** no extra client-side layer. The R2 bucket is private and R2 encrypts at rest;
  the accepted risk is that anyone with bucket credentials can read the library. (Coffer encrypts
  because it is financial data; this is not.)
- **Pre-update snapshot:** `VACUUM INTO data/backups/pre-update.db` through the running container,
  restored automatically if the new image fails its health check.
- **Deletion:** `deleted_at` is a soft delete; the UI exposes **Recently deleted** for 30 days.
  The purge task then deletes the row (every child table cascades — see the DDL's foreign keys)
  and removes local media plus the R2 keys, each only if no other row still references the sha —
  through the Worker's `DELETE /objects` route (`potato` scope) so the potato never needs R2
  credentials for ordinary deletes. A missed R2 delete is caught by the orphan sweep.
- **Restore:** CLI + documented drill, not a UI button. `docker compose run --rm harbor restore
  <snapshot>` on the potato with the container stopped; Settings only reports the last backup. After
  any restore, `harbor replay --since <snapshot time>` re-ingests the Worker's retained done jobs,
  so the gap between the snapshot and the disaster is refilled for every remote save. The app should never replace
  the database it is currently running on.
- **Archive history and retention (2026-12-24):** one archive per item (`archives` PK is
  `item_id`); latest copy only, no version history. Because the R2 key scheme is fixed
  (`archives/<item-id>/<kind>`), a changed page overwrites the same key in place — there are no
  superseded keys to retain or expire. An object orphaned by a purge or failed write is deleted
  through `cleanup_queue` or the daily Worker orphan sweep, which removes `archives/` objects with
  no `renders` row; a purge queues all three fixed keys. Re-archive writes only when the normalised
  `content_hash` changes (HTML) or bytes change (screenshot), so an unchanged page leaves the
  archive row, `updated_at`, a cached PDF, and the R2 object alone.
- **Archive render (2026-12-23):** `POST /render` runs one Browser Rendering session per page on the
  Worker, never the potato. It stores sanitised HTML (scripts, inline handlers and `javascript:`
  URLs removed), a 1200×630 JPEG screenshot and an on-demand A4 PDF straight to R2 at
  `archives/<item-id>/{html,screenshot,pdf}`, each capped at 20 MB and each stage independent so a
  failed screenshot does not lose the HTML. Every changed-page render retakes the screenshot in the
  same session; identical bytes are not rewritten. HTML's churn hash is over the sanitised HTML
  after masking per-render volatile tokens (`mermaid-<epoch>` ids and their CSS selectors, CSP
  `nonce`s, long numeric id/for/ARIA suffixes) via `normaliseForHash` in `worker/src/render.ts`;
  D1 migration 0005 adds `renders.content_hash` while each artifact's `sha256` stays the digest of
  the stored bytes.
- **Single-file archive HTML (2026-12-24):** after the browser closes, the Worker's own inliner
  (no new dependency; +6.3 KiB raw / +3.2 KiB gzip in the bundle) fetches each external
  `<link rel=stylesheet>` and `<img src>` plus CSS `url()` images and embeds them as `<style>` blocks
  and base64 data URIs. Assets are capped at **200 KiB each** (CSS or image; fonts are always
  skipped), the finished HTML stays under **20 MB**, each asset fetch times out at 5 s with a 10 s
  overall inline deadline, and asset URLs go through the same public-URL guard as `/render` (plus
  `<base href>` and relative resolution). Anything skipped keeps its original reference and is
  counted; the route logs `{inlined, skipped}` per render. Inlined CSS is escaped so it cannot
  close its `<style>` block; external asset fetch happens after the browser session ends, so it
  never spends Browser Rendering time.
- **Card image preference (2026-12-24):** `og:image` (or a custom/still cover via `coverRef`) →
  archive screenshot → painted cover, never a broken image. List items carry `hasScreenshot` from
  one `archives` query per page; a failed cover falls through to the screenshot and a failed
  screenshot to the painted cover, while `coverSource: none` stays painted. Screenshots load from
  R2 only when `HARBOR_R2_HOST` is set, which widens the CSP `img-src`/`frame-src` to exactly that
  origin (keeping `'self'`).
- **Archive queue, budget and viewer (2026-12-24):** Worker `renders` rows are transient proof for
  `/presign` and the orphan sweep; the potato's `archives` row is authoritative. Browser time is
  counted per UTC day in `browser_usage`; scheduled renders (link checker and backfill) stop at
  **450 s (75% of the free 600 s)** while new saves and PDF requests are never blocked by that line.
  A save queues an `archive_jobs` row in its own transaction; the archive loop drains priority jobs
  first and at most one scheduled job per pass, retries a failed or incomplete render 15 m then
  45 m, parks after three attempts and waits out a 429's Retry-After without counting an attempt.
  `SeedArchiveBackfill` queues existing URL items with no archive as scheduled jobs in batches.
  The viewer route `/archive/[id]` gets flags from `/api/items/{id}/archive` and streams artifacts
  only through short-lived presigned 302 redirects (HTML downloadable as an attachment, PDF generated
  once on demand and cached); the archived HTML appears only in an `<iframe sandbox="">`. A manual
  Refresh queues a fresh priority archive job for URL items in the same transaction as the
  enrichment requeue; the Worker skips the R2 `put`/`renders` rewrite when the key already holds the
  same bytes or normalised hash, and the potato's archive upsert skips an unchanged row/`updated_at`.
- **Disk guardrails:** per-file upload cap (~25 MB), a storage number in Settings, and a warning
  before the SD card gets close. The potato has room, but not infinite room. The threshold is
  `HARBOR_DISK_WARN_PCT` (1–100, default 85, exposed as `disk_warn_pct` on `/api/status`) and
  Settings → Status shows the amber callout with a one-line what-to-do: export a copy, prune old
  archives, or delete media files. Saves still work — the guardrail warns, never blocks a save.
- **Export:** one command writes **JSON, Markdown, and Netscape HTML**, plus a `media/` folder and
  manifest so the export is restorable and readable without the app. Data ownership is the point —
  never build a roach motel like mymind's one-way export.
- **Secrets:** door tokens (`telegram`, `shortcut`) and the `potato` token are stored **hashed** in
  D1 with a `scope`, so one can be revoked or rotated without touching the others. There is no
  `quick` token: the quick-save page is tailnet-only and writes locally. `OPENROUTER_API_KEY` is
  held by the potato. The Worker holds `TELEGRAM_OWNER_ID`, the webhook secret, and a read-only R2
  S3 credential used solely to sign URLs.
- **R2 reads:** the bucket stays private. The Worker signs a **short-lived S3-style presigned GET**
  (~5 minutes, `aws4fetch`, read-only R2 credential scoped to this bucket) for one known key; the
  browser fetches directly from R2, so bytes never pass through the potato **or the Worker** (a
  Worker-served signed URL would be a public read path). The app's CSP allows exactly the R2
  host for `img-src` and `frame-src` plus `'self'` (HARBOR_R2_HOST, hostname only; unset keeps
  `'self'`), and the no-outside-addresses CI check whitelists it.
- **Scheduling:** one in-process scheduler with its last runs persisted in `task_runs` (so a reboot
  never skips a day) owns purge, mirror drain, link check, suggestions, and maintenance. systemd is
  used only for the update watcher and host-side jobs (rsync).
- **Rate limiting:** a fixed-window counter on `/save` and `/upload`, one D1 row per caller per
  minute (30/min), because the Workers rate-limit binding always answers `success: true` on live
  Workers (workers-sdk#16097, reproduced 2026-11-19) and the Cache API is a no-op on `workers.dev`.
  The binding is still called first, so it starts working for free when Cloudflare fixes it. Treat
  the whole thing as abuse-dampening, not a hard guarantee.
- **Cost guardrails:** cap LLM tokens per page, cap page bytes, cap archive size; alert if D1/R2
  usage moves.
- **Link checking / re-archive (2026-12-24):** `internal/linkcheck` runs once per UTC day (state in
  `task_runs`, name `link_check`; `/api/status` reports `last_link_check`) and picks a **staggered
  slice** of ready URL items saved **>30 days ago** and not checked in the **last 7 days**,
  ordered never-checked → oldest-checked → oldest-saved → seq, capped at **50 a UTC day** counted
  from `last_checked_at` so a restart cannot reset the budget. It re-fetches each item **on the
  potato** with the same caps/SSRF guard as enrichment (cheap) and hashes the extracted text; only
  a changed hash queues one **scheduled** archive job (`Store.QueueArchiveJob(id, true)`), which the
  archive loop renders inside the shared browser budget — because Browser Rendering's free plan is
  10 browser-minutes a day: S4 measured 2.9–4.9 s wall per page in one session (~4 s typical), so
  new saves (~13 s/day for 100/month) and occasional changed pages fit comfortably, while 50
  changed renders would use ~3.3 of the 10 minutes and a bulk archive backfill must be batched (see
  plans/11). Scheduled renders stop at **450 s a UTC day (75% of the free 600 s)**, leaving 150 s
  for new saves, which are never blocked by that line. Each item is stamped as it is checked and
  the task run is recorded only after a pass completes, so a crash resumes with the remainder. It
  records `link_status`, `last_checked_at` and (on a readable 2xx) `last_text_hash`, the last
  observed extracted-text hash — the comparison baseline, so a changed page queues one re-render
  rather than one every 7 days; enrichment's `content_text` is never rewritten and the archive row
  is left untouched. A 404/410/NXDOMAIN
  sets `dead` and keeps the last archive; a transient error sets `error` (a previous `dead` is
  confirmed, never reset to `error`); a 2xx sets `ok`, reviving a dead link. A re-render is queued only
  when the text hash changes, to limit churn.
- **Observability (2026-12-25):** structured JSON logs to stdout (captured by Docker) plus a Settings
  **Status** page at `/settings/status` fed by `/api/status`. No telemetry, no external logging. Every
  request log line carries a request id, and the one logger `serve` builds goes through
  `server/internal/logsafe`: content and credential keys are redacted, URLs, bearer/query tokens and
  DNS lookup hostnames are scrubbed from error text, and the configured secrets
  (`build.Config.Secrets()`) are replaced, so a log line never carries a title, URL, note or token.
  Model-produced prose is kept out at the call site too: an unreadable Nova answer is reported by its
  sha256 digest rather than its opening bytes, and decider validation errors drop the quoted model
  values they carry. The
  page shows version/uptime, item count/saved this week, enrichment queue depth, undismissed Needs
  attention count, real mirror-pending count, the Worker poll loop's last poll/last good poll/next
  poll/error, last backup with its size (amber when missing or older than 36 h), last link check,
  disk used/left and the storage guardrail warning against the configured threshold, vector cache {vectors, dims, model, embedder} and the next maintenance slot (next
  03:10 UTC backup). `/api/status` stays counts/timestamps/loop state only — never titles or URLs —
  and answers 200 even with a closed database. The page is the answer to "is it actually working?"
  without reading `docker logs`.
- **Deployment:** Docker Compose alongside the other potato services. `/healthz` stays static and
  two-field; the poll loop's last-success timestamp lives on `/api/status` and the Status page.

---

## 12. Build order

Each phase exits with something usable. Steps 0–4 are already a working link + note manager; the
rest adds the v1 scope without ever breaking the save path.

**The actual task lists, exit criteria, risks, and per-phase tests live in
[docs/plans/](plans/README.md)** — one document per phase, plus [testing.md](plans/testing.md) (TDD
and fuzzing) and [spikes.md](plans/spikes.md) (the twelve verifications that gate a phase). This table
is the summary; it does not drift, because the plans reference it and design.md wins any conflict.

| # | Step | Phase exit | Est. |
|---|---|---|---|
| 0 | Plumbing: repo skeleton, embedded SvelteKit, image, compose, GHCR publish, update watcher, `/healthz`, identity lock | Deploys and updates itself | a weekend |
| 1 | Worker: `POST /save` + `POST /upload` → D1 + R2 | Saves work even with nothing behind them, and blobs are durable immediately | 1 evening |
| 2 | Potato: poll loop, schema, in-app save composer | Saves land; links + notes usable | 1 evening |
| 3 | Fetch + extract + classify + FTS5 | Library organizes itself and is searchable | a weekend |
| 4 | Telegram bot, Shortcut/PWA share, quick-save page | The gesture works from every device | 1 evening each |
| 5 | Raindrop CSV + Netscape HTML import | The old library moves in; the switch is real | a weekend |
| 6 | Images + documents: Worker intake → R2, local store, vision/OCR, thumbnails, PDF text/scan extraction, mirror-up | Photos, screenshots, and PDFs save and search | a weekend |
| 7 | Video/podcast transcripts on the potato, into FTS5 + embeddings | Video is searchable by what's said | 1 evening + spike |
| 8 | Reader view + highlights + annotations | Reading happens in the app | a weekend |
| 9 | Tags + Smart Spaces: global tag manager (rename/merge/aliases), rules, chips, saved queries, Read later, bulk actions | Browsing by theme, not just search | a weekend |
| 10 | Brute-force vector search (hybrid ranking) + related items via Nova's `embed` | "That article about the thing", and what sits next to it | 1 evening |
| 11 | Archive rendering via Worker → R2, then the scheduled re-archive + link checker | Links keep their contents and stay honest | a weekend |
| 12 | Export command, `harbor restore` + restore drill, storage/mirror UI | Trustworthy to rely on daily | ongoing |
| 14 | Quiet chrome: Spaces as a shelf (list screen + floating drawer), user-named groups and per-Space icons, the Needs attention page with a hazard that vanishes at zero, desktop search pill in the top bar | The library opens on items, and the chrome only appears when it has something to say | a weekend |
| 15 | Something to look at: eight abstract painted covers, the Jev `feel` question that picks one, an item-page picker, and `harbor feel` for the existing rows | No save looks unfinished for want of an image | a day + a backfill sitting |
| 16 | Edit an item: date, picture, title, link and summary editable after saving, edits that survive a retry | A saved item can be corrected | a weekend |
| 17 | Actions and pictures: force fetch/summarize, add images to items or as new image items, keep imported covers on re-read | An incomplete row can be fixed in place and a picture can be added | a weekend |

Deliberately absent: extension, native apps, sharing (a much later, separate share Worker — §10),
collaboration, and the Polaris MCP tool (deferred; Polaris has no MCP support today).

**Build sequence (differs from the table order on purpose).** The numbers are stable ids, not the
order. The sequence that reaches "I can cancel Raindrop" fastest, with the irreplaceable data
protected before it exists, is: **0 → 1 → 2 → 3 → 12a → 5 → 4 → 9**, then 10, 8, 6, 7, 11, 12b.
Phase 12a (snapshot, backup to R2, `harbor restore` and the restore drill, export) lands *before*
the first real import. Details, the milestone, and the cut list are in
[plans/README.md](plans/README.md#build-sequence-and-milestones).

---

## 13. Decisions log

**Settled**

- Personal, single-user, tailnet-hosted; no accounts, no billing, no multi-tenancy.
- Public write-only Worker; private read-write potato; potato polls outbound.
- SQLite on the potato via `modernc.org/sqlite` + FTS5. No Postgres, no Meilisearch.
- Embeddings are exact brute-force cosine in Go over an in-memory cache — no `sqlite-vec` (cgo
  would break the static, cross-compiled binary; Polaris set the same precedent).
- Go backend + SvelteKit embedded with `go:embed`, shipped as a distroless Docker image.
- Docker Compose on the potato, GHCR multi-arch images, digest-pinned `.env`.
- GitHub Actions is the only builder: the Dockerfile builds the frontend and Go binary, and the
  gated publish job pushes one image per passing `main` commit. `web/build/` is never committed;
  the potato only pulls.
- Updates use the Warbler watcher: systemd path unit + oneshot service + tick timer, automatic
  health check, rollback, and pre-update DB snapshot. Meridian can trigger it.
- Save path never depends on enrichment succeeding.
- v1 saves links, notes, **and images**.
- Organizing is AI `kind` + AI tags, with manual tags allowed and Smart Spaces as a first-class
  navigation surface.
- Reader view, highlights, and annotations on highlights are in v1.
- Front doors: in-app composer, Telegram, iOS Shortcut (public), and two tailnet-only pages — the
  quick-save page and the Android PWA share target. No floccus, bookmarklet, email-to-save, or
  extension.
- Public collection sharing: **not in v1** — no public read path exists. If it ever comes, it is a
  separate share Worker the potato pushes chosen items to (§10), never a read route on the intake
  Worker.
- Non-goals for v1: no browser extension, no native mobile app (PWA if anything).
- **Reopened 2026-12-17 (post-v1):** a browser extension for saving links, notes and page highlights,
  Firefox/Zen first ([plans/13](plans/13-extension.md), issue #129). The phase 4 drop stands for v1;
  the original objection now covers only API churn, since a private extension is self-distributed
  through unlisted AMO signing rather than a store. No public read path is added: repainting
  highlights on revisit is browser-local.
- The Worker is the ingestion point for remote saves: it streams blobs into R2 immediately, then
  the potato pulls, verifies, and stores them locally (content-addressed). In-app saves write
  locally and mirror up. R2 is both the durable intake buffer and the off-box copy.
- Worker-rendered archives are written straight to R2 and referenced by key; they are never pulled
  down to the potato.
- All AI goes through Nova with one OpenRouter key. Nothing runs locally.
- Classification uses Jev (`typesafe/jev-1.16`) through Nova's `decide`; tags/summary/title use
  `deepseek/deepseek-v4.1-flash-1214` through `provider/openrouter`.
- Tags/summary/title and image reading moved from `deepseek/deepseek-v4.1-flash-1017` to
  `deepseek/deepseek-v4.1-flash-1214` on 2026-12-26, when 1017 was superseded: same 1M context, tool
  support and image input, and the cheapest served endpoint halves the output price ($0.02/$0.10
  against 1017's $0.02/$0.20; DeepSeek's own endpoint is $0.15/$0.60). The scored set has not been
  re-run on 1214 yet, so every recorded tag-recall number in the plans is still 1017's.
- Classification moved from `typesafe/jev-1.14` to `typesafe/jev-1.16` on 2026-12-16: Jev 1.16 is
  TypeSafe's first LTSafe release (24-month lifespan, 12 months' retirement notice) and costs half
  as much ($0.021/M input). The 41-case scored set was re-run first and held at 95.1% kind accuracy
  (the same two misses); the classify prompt was unchanged.
- Embeddings use `perplexity/pplx-embed-v1-0.6b` (1024 dims, unnormalized → cosine) through
  Nova's `embed` primitive, which is issue
  [#49](https://github.com/AutumnsGrove/nova/issues/49). Harbor is its first consumer.
- Highlight anchors are quote + prefix/suffix against a versioned extraction (see H2).
- Smart Spaces are user-defined rules plus AI suggestions the user can accept (see H3).
- `similar_to_item` resolves through a `Similarity` interface to a cosine over the stored
  embeddings at a configured threshold, default **0.75** (`HARBOR_SIMILARITY_THRESHOLD`, never a
  UI slider), excluding the seed item itself. Phase 9 scans `item_embeddings`; phase 10 swaps in the
  cache behind the same interface (2026-12-16).
- Images are read by the same `deepseek/deepseek-v4.1-flash-1214` model as text enrichment;
  thumbnails (max 1600px) are generated locally with Go's `image` package.
- Home is search + Spaces + pending + a **masonry** recent grid.
- Archiving: single-file HTML + screenshot on every save; PDF on demand.
- Telegram is a dedicated bot; it accepts links, text, photos, documents, and albums.
- Failed jobs retry 3× over ~an hour, then surface in a "needs attention" strip. A rate-limited
  answer gets 5 tries over ~16 hours instead.
- A wall (401/403/451) and a dead link (404/410/NXDOMAIN) are **filed, not failed**: the row keeps its
  imported title, shows an amber badge, and stays out of Needs attention. `prompt_version='wall.v1'`
  carries the wall; `link_status='dead'` carries the death.
- The fetcher presents a **browser User-Agent** (reversing the honest `Harbor/0` line, 2026-11-26).
  A page that then serves no readable text is a wall, not a broken save.
- Export is JSON + Markdown + Netscape HTML + a media manifest and files.
- Restoring a soft-deleted item has no duplicate path: `items_by_url` is UNIQUE across soft-deleted
  rows too, so a live item cannot share the URL; re-saving a deleted URL restores and merges into
  the same row (`MergeItem`), and `RestoreItem` only undeletes (2026-12-17).
- Soft-deleted items are purged 30 days after deletion by a daily in-process loop; a purge removes
  the row, the local media files and the R2 keys (`DELETE /objects` on the Worker, potato scope, only
  `incoming/`, `media/`, `archives/`), and a content-addressed file is removed only when its last
  reference is gone. Bulk actions are one transaction per batch, capped at 200 items (50 for Refresh)
  and at priority −1 so a refresh never jumps ahead of a new save (2026-12-16).
- Reader highlights anchor in one **normalised plain text** of the article (`anchor.Normalise`: NFC,
  smart quotes and primes folded to ASCII, zero-width characters and soft hyphens dropped, every run
  of whitespace collapsed). The anchor is the quote, 40 runes of prefix and suffix either side, the
  occurrence `ordinal`, and `text_hash` = SHA-256 of that normalised text (2026-12-17).
- Resolution order is: a quote that appears once is accepted as is; a repeated quote is accepted at
  the stored ordinal only if the stored prefix and suffix still fit there, and is otherwise
  **detached**, never moved to another occurrence that happens to fit; when the ordinal is out of
  range (the text has fewer occurrences than it did) a single fitting prefix+suffix is accepted and
  the anchor rewritten with the new ordinal. Occurrences are non-overlapping, left to right. A
  detached highlight keeps its anchor untouched and carries a one-line reason (2026-12-17).
- A quote that spans a paragraph boundary is normalised and allowed, not refused: the block boundary
  is whitespace in the normalised text.
- The reader does **not** show the original page's images (they would be hotlinked third-party
  files); images are the archive's job in phase 11.
- A detached highlight is never retried automatically: only the next extraction change tries again
  (no "try again" button).
- Reader HTML is goldmark (GFM, raw HTML off) with a `data-block` id on each top-level block, put
  through a bluemonday allowlist (no images, no scripts/styles/forms/frames, `href` limited to
  http/https/mailto). The reader's normalised text is flattened from the **sanitised** HTML so the
  two cannot disagree; the owner's Markdown notes go through the same sanitiser.
- The highlight API: `GET`/`POST /api/items/{id}/highlights` (list with spans against the item's
  current reader text; create from a selection) and `PATCH`/`DELETE /api/highlights/{highlightId}`
  (note and colour; delete is explicit). Creating a highlight whose quote is not in the text is
  accepted and returned `detached` with a reason, never refused; colours are amber, magenta, teal
  and blue, amber by default. Reading never writes: the stored anchor is rewritten only by the
  re-extraction pass (2026-12-17).
- The reader (2026-12-17): `GET /api/items/{id}/reader` returns the sanitised reader HTML, the
  normalised text, its hash, the block count, `highlightable` and the item's highlights placed
  against that text. Only an `article` with extracted text is highlightable (`readable` on the item
  DTO, the same rule for the reader and the item page's Read button); PDFs and other kinds are
  view-only in the reader. **The item page is the way in** (settled 2026-12-17): cards and search
  hits open the item page as before, its primary Read button opens the reader, and the reader
  carries the link to the original page beside the text; the item page stays one click away from
  the reader's header for tags, notes and editing. The browser paints each placed highlight by rune
  offset over the
  server's HTML, one `<mark>` per highlight; a span overlapping an already-painted one is left
  unpainted (still listed and editable) rather than nested. Paint simply wraps text, so it never
  changes the text the offsets are measured in.
- A selection is turned into the anchor client-side with the same normaliser and flattener as the
  server (`web/src/lib/reader/text.ts`, tested against the Go normalise cases); the ordinal is the
  occurrence nearest the selection's position, prefix/suffix are 40 code points either side. The
  toolbar keeps the anchor in state so a touch selection collapsing (or focus moving to the
  toolbar) does not lose it. Imported highlights show in the list marked as kept from the import,
  with a hollow colour dot and no invented colour.
- The item page's note preview renders the unsaved textarea through the reader's sanitiser:
  `POST /api/notes/preview {note}` -> `{html}` is a pure render (it touches no table, so it answers
  even when the database is broken, like `/api/status`), and the toggle switches between the
  textarea and the sanitised HTML rather than showing both (2026-12-17).
- Re-anchoring runs once per extraction change, in the **same transaction** as `ApplyEnrichment`
  writes the new reader text, and logs `reanchored` and `detached` counts. A failed or cancelled
  re-anchor rolls the enrichment back so the item is not marked ready against text its highlights
  were never placed in, and the job retries. A highlight that cannot be placed keeps its original
  quote, context and ordinal, has the new version hash stamped on it and `detached` set, so it is
  only tried again when the text changes again (no retry on an unchanged re-enrichment, and no "try
  again" button). Imported highlights (`anchor_json.source = "imported"`) are left alone and listed
  as imported with no span; a placed highlight gets `detached` cleared. Reads that order by
  `json_extract` guard it with `json_valid`, so one corrupt anchor row is detached rather than
  failing the item's highlight list or re-anchor pass (2026-12-17).
- One canonical item per URL; re-saving **merges** (append note, union tags, refresh archive).
- v1 imports **Raindrop CSV + Netscape HTML**; collections/folders become manual Spaces.
- Read later is an optional **manual collection**, not a read/unread state or queue.
- Deleting is soft for **30 days** (Recently deleted), then DB + media + R2 are purged together.
- Notes are **Markdown**; every field is editable (title, note, summary, tags, kind, link, dates, picture, Read later). A hand edit is recorded in `items.edited_fields` and is never overwritten by enrichment, a retry or a re-save; **Reset to the model's version** clears the mark.
- Kinds are the 12: article, product, book, recipe, video, tweet, note, image, paper, podcast,
  place, movie. `article` is the catch-all for written pages and unknown links.
- Search is instant and hybrid (FTS5 + cosine, RRF) with kind/tag/source/date filter chips.
- Bulk actions: delete, tag, add to Space, refresh.
- PDFs get local text extraction; scans OCR the first ~10 pages via DeepSeek, with a per-document
  cap.
- Tags are normalized on write (case/whitespace + reuse of existing canonical tags); merge leaves
  an alias behind, so re-imports don't resurrect the old spelling.
- UI is **dark-only**; the blended direction (Lantern layout, Chart Room colour, Quiet Gallery feel) is
  built in `design/mockup/` and is the reference for the SvelteKit app.
- The composer takes a URL, a Markdown note and up to **10 images** per save (Telegram albums included).
- Recently deleted lives in Settings. Highlights have four colours. Desktop has keyboard shortcuts.
- PWA is installable with a share target and a shell-caching service worker; data is never cached.
- No extra backup encryption: private R2 bucket + server-side encryption is the accepted risk.
- Video/podcast transcripts are v1, fetched on the potato, best-effort, never allowed to fail a
  save.
- Link rot is fought with a staggered scheduled re-archive + checker (~50/day, items >30 days),
  not a crawler; `content_hash` limits churn.
- Highlights are **articles only** in v1; PDFs and archives are view-only.
- First run offers Import or a first link; no multi-step wizard.
- Archived HTML renders in a sandboxed, script-disabled viewer; the reader is the default.
- Structured logs + a Settings Status page; no telemetry.
- Archives keep the latest copy only; a changed normalised `content_hash` overwrites, unchanged
  pages are skipped.
- Item pages show 3–6 related items from the embedding index.
- No Mac launcher/quick-save helper; the four chosen doors are enough.
- Restore is a CLI command plus a documented, actually-run drill — never a Settings button.
- No mymind importer in v1; Raindrop CSV + Netscape HTML only.
- The name is **Harbor**. The CNCF Harbor container-registry collision is accepted: this is a
  personal project, not a registry, and the gesture meaning is the point.
- The Polaris MCP tool is **deferred out of v1**. Polaris does not support MCP servers today; no
  read path is built for it.
- Remote writes authenticate with per-source bearer tokens, hashed in D1, revocable one at a time.
  The potato holds its own `potato` token, so it rotates independently of the public doors.
- Claimed jobs carry a **lease** (`claimed_at` + `lease_until`, 10 min) so a potato that dies mid-job
  cannot strand a save; the Worker's cron returns expired claims to `queued` and a job that exhausts
  its attempts becomes `failed` and is surfaced, never retried forever.
- Telegram albums are assembled by `(chat_id, media_group_id)` and held back from claiming for ~10 s,
  because a media group arrives as separate updates with no completion signal. This is the one
  deliberate delay in the pipeline.
- FTS5 rows are written explicitly in the same transaction as the item (no triggers), keyed by a
  surrogate `seq INTEGER PRIMARY KEY AUTOINCREMENT` so rowids are never reused or re-shuffled.
- Duplicate-note merging is a no-op when the incoming note is textually identical to one already
  present; imported highlights default to colour `amber` and `anchor_json.source = 'imported'`.
- Backups: nightly `VACUUM INTO` → zstd → R2 (30 daily snapshots) + rsync to the MacBook Air;
  media mirrors continuously to R2.

**Settled in the 2026-11-04 plan audit**

- Tokens carry a **scope**. Door tokens (`telegram`, `shortcut`) can only append; claim, pending,
  presign, mirror, purge, render, backup and admin answer only to the `potato` token. There is no
  `quick` token. The full route table is in §4.
- A Worker job is **done when the save is durable on the potato** (item row inserted), not when
  enrichment finishes. Enrichment retries live on the item (`attempts`, `next_attempt_at`,
  `last_error`).
- The Worker **keeps done jobs and their blobs**; `harbor replay --since` re-ingests them after a
  rollback or restore. Ingest is idempotent, so replay is always safe.
- The pending cards come from a read-only `GET /jobs/pending`; the loop claims in batches and
  drains the queue each poll.
- Enrichment is a separate stage from ingest and is ordered by `priority`, so interactive saves
  outrank an import backlog.
- The Telegram bot serves only the owner (`TELEGRAM_OWNER_ID`); everyone else is dropped with a 200.
- The Android PWA share target and the quick-save page are **tailnet-only** doors; a manifest form
  POST cannot carry a bearer token. The iOS Shortcut is the one public share-sheet door.
- Identity lock is header-based; `/healthz` and `/api/status` are the only exemptions, and only when
  the header is absent. Egress cannot be hostname-allowlisted (the app fetches arbitrary pages): an
  in-app dial-time SSRF guard plus a host firewall rule deny private, loopback and tailnet ranges.
- Presigned reads are S3-style, signed by the Worker with a read-only R2 credential; the Worker
  never proxies archive bytes.
- `items` has three clocks: `created_at` (original), `saved_at` (last save; home sorts on it),
  `updated_at` (last edit). Imported items get `saved_at = created_at`. Re-saving bumps `saved_at`
  unless the person edited it; a person's edit of either date moves only that clock (and drags the
  other along if it would leave `created_at` after `saved_at`), and dates in the future are refused.
- Re-saving a soft-deleted URL restores and merges. `url_original` keeps the pre-canonical URL.
- Every child table cascades from `items`; `tags_text` puts tags in FTS5; `content_md` backs the
  reader; `details_json` (JSON-LD first) backs the per-kind pages. Price-history trends are deferred.
- URL-less notes are kind `note` and skip classification.
- The link checker fetches and hashes on the potato and asks the Worker to re-render only when the
  hash changed (Browser Rendering free = 10 browser-minutes/day).
- One in-process scheduler (state in `task_runs`); systemd only for the update watcher and host-side
  rsync. CLI work runs through `docker compose run|exec`.
- Build sequence is 0 → 1 → 2 → 3 → 12a → 5 → 4 → 9 → …; backups and the restore drill precede the
  first real import.
- Nova is pinned; `go test -race` runs with `CGO_ENABLED=1` in CI while the shipped binary stays
  `CGO_ENABLED=0`.

**Settled in the 2026-11-18 packaging and spike pass**

- Harbor ships as a **container only**. GitHub Actions builds the frontend and the Go binary inside
  the Dockerfile and publishes a multi-arch image to GHCR; nothing built is committed (`web/build`
  is ignored except a `.gitkeep`), and the potato never builds. This is the Warbler/Ivy/Polaris
  pattern, not a hand-installed binary.
- The publish job runs only on a push to `main` that passes every test job, tags `latest` and the
  short SHA, and can publish a `broken-test` tag by manual dispatch for the rollback drill. Pull
  requests never push.
- The port is **8897**. S7 found 8895 already taken by Pixelsort; 8893 is Sepia, 8894 is reserved
  for Coffer, and 8896 is Outpost.
- S5 passed: `pplx-embed-v1-0.6b` returns 1024 unnormalised dimensions deterministically, with
  usage/cost, and `embed.NewRoles` refuses a wrong `Dims` instead of truncating.
- S10 passed: `tailscale serve` overwrites a forged `Tailscale-User-Login`, the Docker peer is the
  bridge gateway, and a host-local caller carries no identity header. The header-based lock stands.
- S11 passed: Nova is public and fetchable from a clean Docker build at commit `ef460da`; no build
  secret is needed.
- E2E tests are **functional only**. There is no screenshot comparison, pixel-diff or visual
  regression suite; the mockup is reviewed by a human, and Playwright asserts behaviour and
  accessibility instead of appearance.

**Settled in the 2026-12-17 quiet-chrome pass**

- Home opens on the items: the Space chip cloud is gone. Spaces are a list screen on the phone and a floating, closed-by-default sidebar drawer on the
  desktop (top-left button; Escape, a click outside or a pick closes it; not remembered across
  reloads); the active Space's name is Home's title, and Settings moves to the gear on the phone's
  Spaces screen. Spaces gain a **group** (a user-named heading from `space_groups`, ordered by
  `position`) and an **icon** (a curated key, `''` = folder); names, order, creation and deletion are
  edited in the UI, deleting a group moves its Spaces to the first remaining group in one transaction
  and never deletes a Space, and icons are picked in the Space editor. The migration creates one
  default group ("Spaces") holding every existing Space so the shelf opens populated. Enrichment
  failures leave the feed for `/needs-attention` (Retry / Dismiss per row, Retry all / Dismiss all;
  list cap 100 default and 200 max, retry-all cap 200); dismissal persists in
  `items.attention_dismissed_at` and a retry or a new failure clears it. The hazard button exists only
  while something is undismissed — zero failures, no button — and Settings carries an always-present
  row whose count pill appears only when there is one. The bottom band is Talk to Harbor (left,
  reserved for #127 and never an inactive button) and Save (right); the phone's search pill sits
  between them, and on the desktop the search pill leaves the bottom band for a centred glass pill in
  the top bar. Raindrop's structure is the reference; its look is not — the three colour jobs and
  quiet stroke icons stay Harbor's. Full plan: [`plans/14-quiet-chrome.md`](plans/14-quiet-chrome.md).

**Settled in the 2026-12-18 item-actions pass**

- An item page has two explicit force actions: **Fetch page again** (`POST /api/items/{id}/fetch`)
  always re-fetches the page, and **Summarize again** (`POST /api/items/{id}/summarize`) reuses
  stored text and fetches only when none is stored. Both run through `items.queue_mode` (migration
  0012), clear wall/dead/no-text markers and keep the phase 16 `edited_fields` protection.
- A re-read with no `og:image` keeps the item's existing `og_json` image/cover (`keepPicture`,
  issue #154), so an imported Raindrop cover survives a retry.
- Uploaded images (PNG/JPEG/GIF/WebP, ≤25 MB each, ≤50 MP, up to 10 at once) live in the local
  content-addressed media store with derived JPEG thumbnails; `/api/media/<sha>` serves originals
  (Range, immutable caching) and `/api/media/<sha>/thumb` the thumbnail. A picture added to an item
  with no cover becomes a `custom` cover with ref `media:<sha>`; otherwise it joins the item's
  gallery. Local image items are ready `kind=image` rows marked `prompt_version='image.v1'` until
  phase 6's vision pass exists. Media mirroring to R2 remains phase 6.

**Settled in the 2026-12-17 covers pass**

- A save without a picture gets one of **eight simple abstract covers** (`ember`, `tide`, `moss`,
  `dusk`, `paper`, `lamp`, `storm`, `clay`), drawn inline from the item id, instead of the dark gradient
  and kind glyph. A second, small Jev `decide` call (prompt `feel.v1.md`) asks one `choice`: which
  cover the page feels like. It is separate from classify because Nova rejects a choice outside its
  criteria, so a missing or invented answer can only lose the cover — the fallback draws — and never
  fails the save. The answer is stored in `items.cover_feel`, written only when empty (a pick made on
  the item page is never overwritten); a blank answer draws the seeded fallback
  (`FEEL_LIST[seedOf(id) % 8]`), which also covers pending cards. The item page carries a picker of
  the eight, and `harbor feel` fills existing rows with the same single-question decide call,
  `--dry-run` first (count + estimate from `usage_calls`, no network, no write — the run waits for
  Autumn's number). Full plan: [`plans/15-something-to-look-at.md`](plans/15-something-to-look-at.md).

**Settled in the 2026-12-18 transcript pass (spike S8)**

- **The transcript source is Tavily's Extract API**, not a local browser stack (replaced 2026-12-19).
  YouTube's watch page and InnerTube wall the potato and the caption endpoint answers 200 with 0
  bytes without a browser PO token (spike S8 numbers, 2026-12-18), so the first build bundled
  `yt-dlp` + `quickjs-ng` and ran them as child processes. A backfill of the video rows on the
  2 GB potato spawned those child processes back to back, pushed the box into swap thrash and hung
  it until a power cycle. The binaries are gone from the image: one HTTPS POST to Tavily returns the
  page text with its stamped transcript, and the runtime is back to `distroless/static-debian12`.
  The key is `TAVILY_API_KEY`; empty is an `error` state on the row, never a failed save.
- **Invariant 8 stays literal — one Go service, one process, no Node, no helper binaries.**
- **Fetches are throttled and 429s are respected:** one video transcript fetch at a time
  process-wide, a minimum gap, a per-host gap for podcast fetches, backoff on 429, a short success
  cache. One fetch is one HTTPS call with a byte cap and a timeout, never an unbounded child
  process.
- **No cookies, no login.** A video whose owner disabled embedding or captions, or that is gone,
  is `unavailable` and stays a usable item. Podcasts use a published transcript when one exists.
  Full plan: [`plans/07-transcripts.md`](plans/07-transcripts.md).

**Settled in the 2026-12-19 read-along pass**

- **Harbor's reader can be read aloud by Glimmer**, headlessly: the host keeps the reader and its
  highlights, and Glimmer adds audio and a moving word highlight with no Glimmer voice or engine
  chrome. The control is off unless `HARBOR_GLIMMER_URL` and `HARBOR_GLIMMER_TOKEN` are both set;
  with them empty there is no Listen button and the reader is exactly as it was. The token is
  Glimmer's `GLIMMER_TOKEN_HARBOR` bearer credential and stays on the server: the browser only talks
  to Harbor, whose `/api/items/{id}/listen` routes proxy Glimmer's timeline, job and range-capable
  audio.
- **The reader's normalised text is the shared string.** Harbor sends `reader.text` as plain text to
  Glimmer's `POST /api/v1/documents`; Glimmer's default voice narrates it and Glimmer's canonical
  text is checked against what Harbor sent, so the timeline's words belong to the page on screen.
  Glimmer's word offsets are UTF-8 bytes and are converted once, server-side, to the code-point
  offsets Harbor's reader and its DOM source map already use. Harbor remembers the association in
  `glimmer_links` (migration 0008: `item_id`, `doc_id`, `text_hash`, `updated_at`); it is a memory,
  not a source of truth — Glimmer is content-addressed and idempotent, so each Listen submits the
  text and the row is rewritten with the current text hash, and a re-extraction that changes the
  text makes the old audio unreachable.
- **The UI is two host pieces.** A *Listen* button in the reader's metaline opens a fixed bottom
  dock (Play/Pause, elapsed/total clock, Stop listening). While playing, the current word is lit by
  a soft neutral ink wash positioned from the word's own DOM range as a sibling overlay layer; the
  reader's DOM and its own highlight marks are never rewritten, and stopping removes the audio and
  overlay and restores the exact reader. A long chapter recorded in parts plays them in order on one
  clock. Failures show a host sentence in the dock, never a provider's message; the server log keeps
  the detail. Full contract: Glimmer's `docs/API.md` and `PLAN.md` D59.

**Settled in the 2026-12-19 shared-client pass**

- The reader's Listen control now uses `@autumnsgrove/readalong` (Glimmer D60), installed as a pnpm git
  dependency pinned to a Glimmer commit (`packages/readalong`). The package owns the clock math, the
  multi-part audio controller and the moving-word overlay boxes; Harbor keeps its own reader, text
  normalisation, DOM source map, listen routes and styling, and its reader page is the host's listen flow
  plus a thin binding to the controller.

**Also settled**

- Go for the potato service; SvelteKit embedded (Python loses on deployment and memory).
- Port **8897** (8893 Sepia, 8894 Coffer reserved, 8895 Pixelsort, 8896 Outpost); confirm free at
  install.
- Notes and links share one `items` table; images are `items` with `media` rows.
- Smart Spaces evaluate live from stored rules (`auto`), plus explicit saved queries (`saved`) and
  hand-curated `manual` collections; `space_items` is the membership table.
- Highlights anchor with a text-quote selector (quote + prefix/suffix + ordinal + text hash), not
  DOM paths, so they can re-anchor after re-extraction.
- R2 stays private; the browser gets short-lived presigned URLs.
- The Go module path stays `github.com/AutumnsGrove/Harbor` (2026-12-09, #109). The house sheet gives
  new projects a lowercase path, but Go compares module paths case-sensitively, so renaming rewrites
  every import in the tree and the build's `-X` ldflag for no change in behaviour, and nothing imports
  Harbor as a library. Revisit only if that stops being true. The image name is already lowercase.

### Still open

- Hybrid ranking weights (keyword vs semantic) — tune once there is real search data.

All twelve implementation spikes are answered as of 2026-12-23 (S4: Browser Rendering on the free
plan; HTML + screenshot + PDF in one session at 2.9–4.9 s per page —
[plans/spikes.md](plans/spikes.md#s4--browser-rendering-html--screenshot--pdf-in-one-session)).
Nova's `embed` prerequisite is no longer a blocker.

### How it is built (settled 2026-11-03)

- **Test-driven development.** Every behaviour starts as a failing test; a commit that adds behaviour
  without the test that demanded it is rejected on review. Pure rules and store behaviour are covered
  first, because they are the rules a user notices.
- **Fuzzing on every untrusted-input boundary.** Go's native fuzzer (`testing.F`, corpus committed in
  `testdata/fuzz/`) for URL canonicalisation, HTML/PDF extraction, FTS query building, Telegram
  updates, Space rules, highlight anchors, media keys, and Markdown sanitisation;
  `pgregory.net/rapid` for relational invariants (idempotence, merge commutativity, rule/SQL
  equivalence, import idempotence) and model-based queue tests; `fast-check` on the Worker/Frontend
  side. Full table: [plans/testing.md](plans/testing.md).
- **AI output is asserted for shape, not content.** Schema validity, a kind from the 12, 3–6 tags,
  1024 dims. Quality is tracked with a scored fixture set and reported, never used as a deploy gate.
- **A phase is not done until it is deployed** through the phase-0 update path and its exit demo has
  been run on the potato, from the door a human would actually use.
- **The plans are the plan; design.md is the truth.** If the build disproves a decision here, the
  decision log changes first, then the plan, then the mockup.

---

## 14. References

- [Raindrop Pro features](https://help.raindrop.io/premium-features) ·
  [pricing](https://contextbolt.com/blog/raindrop-pricing/)
- [mymind](https://mymind.com/) · [2026 review](https://www.marqly.com/blog/mymind-review-2026)
- [Karakeep](https://github.com/karakeep-app/karakeep) ·
  [Linkwarden](https://github.com/linkwarden/linkwarden) ·
  [linkding](https://github.com/sissbruecker/linkding) ·
  [Shiori](https://github.com/go-shiori/shiori)
- Go parsing: [go-readability](https://github.com/go-shiori/go-readability) ·
  [goquery](https://github.com/PuerkitoBio/goquery) · [monolith](https://github.com/Y2Z/monolith)
- Homelab precedents: `Warbler/docs/update.md`, `Polaris/docs/plans/embeddings.md`,
  `homelab/docs/coffer.md` (VACUUM INTO rule)
- [Cloudflare Browser Rendering pricing](https://developers.cloudflare.com/browser-run/pricing/) ·
  [D1 pricing](https://developers.cloudflare.com/d1/platform/pricing/) ·
  [R2 pricing](https://developers.cloudflare.com/r2/pricing/) ·
  [Workers limits](https://developers.cloudflare.com/workers/platform/limits/)
- [Jev on OpenRouter](https://openrouter.ai/docs/guides/community/jev) ·
  [DeepSeek V4.1 Flash 1214](https://openrouter.ai/deepseek/deepseek-v4.1-flash-1214) ·
  [Perplexity embeddings](https://docs.perplexity.ai/docs/embeddings/quickstart)
- Full cited list: [research-thread.md](research-thread.md)
