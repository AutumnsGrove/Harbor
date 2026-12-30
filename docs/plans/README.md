# Harbor — build plans

**Status: a real library is live on the potato.** These are the plans the build follows, in order;
the [Progress](#progress) table is the one place each phase's state is recorded. Phase 0 is deployed
on the potato and has survived a real update and a real rollback drill, and the Worker, the library,
enrichment, the 12a drill and import have all run against the real library. The front doors are
built, with the iPhone demo partly run. They do not
replace [design.md](../design.md); they say *how and in what order* the thing described there gets
built, and what "done" means for each step.

| Document | Role |
|---|---|
| [design.md](../design.md) | **The source of truth** for shape, stack, data model, and settled decisions. |
| [open-questions.md](../open-questions.md) | The decision record: every question, its answer, why the losers lost. |
| [README.md](README.md) (this file) | Sequencing, dependencies, invariants, and what "done" means. |
| [testing.md](testing.md) | The TDD + fuzzing contract every phase is held to. |
| [spikes.md](spikes.md) | The twelve verifications that gate a phase, with pass conditions. |
| `00`–`18-*.md` | One plan per phase: goal, deliverables, tests first, tasks, exit demo, risks. |
| [design/mockup/](../../design/mockup/README.md) | The visual reference the UI is ported from. |

Suggested reading order before the first build session: this file → [spikes.md](spikes.md) →
[testing.md](testing.md) → [00-foundations.md](00-foundations.md).

If a plan and design.md disagree, **design.md wins and the plan is wrong** — fix the plan in the same
commit. If the *build* proves a design decision wrong, change design.md's decision log first, then
adjust the plan and the mockup. One direction of truth, never two.

---

## Build discipline (settled 2026-11-03)

Two decisions apply to every phase. They are not aspirational; a phase that skips them is not done.

### Test-driven development, for sure

- **Test first.** Every behaviour starts as a failing test. A commit that adds behaviour without the
  test that demanded it is rejected on review — same as a compile error.
- **The test is the spec.** For anything with a written rule in design.md (canonicalisation, merge,
  canonical tags, rule vocabulary, anchoring, retry budget), the test file is the executable version
  of that rule and cites the design section in a comment.
- **No mocking the thing under test.** SQLite tests run real `modernc.org/sqlite` against a temp
  dir; HTTP tests use `httptest`; Nova, R2, Telegram, and OpenRouter sit behind small interfaces with
  hand-written fakes. Fakes are in `internal/*/fakes.go`, not generated.
- **AI output is never asserted for content**, only for *shape*: a schema-valid response, a kind
  from the 12, 3–6 tags, a 1024-dim vector. Quality is measured by a scored fixture set, not by
  snapshot tests that break every prompt tweak.
- Refactor is a separate step from red→green, and it is not optional: after green, the code is
  cleaned up with the tests still running.

### Fuzzing, for sure

The library exists to swallow hostile input from the public internet — arbitrary HTML, PDFs, URLs,
Telegram updates, model JSON, filenames. That is exactly the shape fuzzing is for.

- **Engine: Go's native fuzzing** (`testing.F`, `go test -fuzz`). No external fuzz runner, no
  OSS-Fuzz in v1 — one toolchain, runs in the same `go test` invocation CI already has.
- **Properties: [`pgregory.net/rapid`](https://pkg.go.dev/pgregory.net/rapid)** for the invariants
  that are not "don't panic" but "always hold" (idempotence, merge commutativity, rule semantics) and
  for stateful model-based tests of the queue and the importer. This is the only fuzz/property
  dependency added to the Go module.
- **Frontend/Worker: `vitest` + [`fast-check`](https://fast-check.dev/)** properties for the same
  kinds of rules on the TS side (intake validation, Space rule evaluation).
- Every fuzz target commits its seed corpus to `testdata/fuzz/<FuzzName>/`. A crash found in CI
  becomes a seed file in the same commit as the fix — that is the regression suite.
- Fuzz targets are named per phase in the plans below. The full table and the CI budget live in
  [testing.md](testing.md).

---

## Invariants that no phase may break

These are checked at every exit gate. A phase that violates one is reverted, not patched around.

1. **The save path never fails.** Accepting a save does no parsing, no AI, no archiving, no network
   call beyond writing the row/blob. Enrichment failure is a badge, never a lost save.
2. **The potato is never a server to the public internet.** Outbound only. Door tokens can *append*
   and nothing else: they cannot claim, read, presign, enumerate or delete. Only the `potato`-scope
   credential reaches those routes (design §4). The Worker has no public read route, ever.
3. **`harbor.db` is the irreplaceable artifact.** Migrations are forward-only, a `VACUUM INTO`
   snapshot is taken before every update, and a failed update restores it automatically.
4. **Export always works.** From any shipped version, with no network, without the Worker or R2. It
   is tested in CI from phase 12 and manually at every release before that.
5. **No public read path exists.** Not a flag, not a token, not a "preview mode".
6. **Enrichment is replayable.** The original URL, note, and blob are stored before any model sees
   them, so kind/tags/summary/vectors can be recomputed without re-saving.
7. **Every external call has a timeout, a byte cap, and a retry budget.** No unbounded read, no
   unbounded retry, no unbounded page.
8. **One binary, one process, no Node at runtime.** The frontend is embedded at build time, and
   transcript fetches are one HTTPS call to Tavily's Extract API, not a child process.
9. **Remote saves are replayable.** The Worker never hard-deletes done jobs or their blobs, and any
   rollback or restore is followed by `harbor replay --since`. A save is lost only if it was made
   in-app inside a rollback window.
10. **Only the owner can write.** Door tokens are revocable one at a time and the Telegram webhook
    drops any sender that is not `TELEGRAM_OWNER_ID` before touching D1.
11. **Nothing built is committed, and the potato never builds.** `web/build/` is ignored except a
    `.gitkeep`; the Go binary lives only inside the image. GitHub Actions builds and publishes one
    multi-arch image per passing `main` commit; Compose pulls it by digest. This is the Warbler /
    Ivy / Polaris packaging rule, not a local build.

---

## Phase map

Dependencies are real: a phase starts when its predecessors' exit criteria pass, not when its own
code is written. "Gate" is the spike or verification that must be answered before the phase can
exit; the spike list is [spikes.md](spikes.md).

```
spikes ──► 00 foundations ──► 01 worker ──► 02 core library ──► 03 enrichment
                                                    │                  │
                                                    ├──► 12a backup/restore/export  (before 05's real run)
                                                    ├──► 04 doors ◄────┘   (links + text; photos finish in 06)
                                                    ├──► 05 import         (needs 03: the tag write path)
                                                    ├──► 06 media
                                                    ├──► 08 reader         (needs 03)
                                                    ├──► 09 tags + spaces  (needs 03)
                                                    └──► 10 search         (needs 03, 09)
                                    07 transcripts (needs 03)
                                    11 archive + link rot (needs 01, 03)
                                    12b status / maintenance / runbook (alongside)
```

| # | Plan | Depends on | Gate | Phase exit demo |
|---|---|---|---|---|
| — | [spikes.md](spikes.md) | — | — | 12 verifications answered, each in ≤2 h |
| 0 | [00-foundations.md](00-foundations.md) | — | S7, S10, S11 | A deployed Harbor that updates and rolls itself back |
| 1 | [01-worker.md](01-worker.md) | 0 | S1, S2 | `curl` a save and an upload; nothing behind it yet |
| 2 | [02-core-library.md](02-core-library.md) | 1 | — | A save from Telegram/curl becomes an item you can open |
| 3 | [03-enrichment.md](03-enrichment.md) | 2 | S5 (smoke) | 20 real links organise themselves and are searchable |
| 12a | [12-durability.md](12-durability.md) (first pass) | 2 | — | Snapshot → R2 → a restore drill on a clean box reproduces the library; export opens without the app |
| 5 | [05-import.md](05-import.md) | 2, 3, 12a | S9 | The real Raindrop library moves in, twice, safely |
| 4 | [04-doors.md](04-doors.md) | 2 (3 for quality) | — | Link and text from four front doors, each attributed (photos/albums finish in 06) |
| 9 | [09-tags-spaces.md](09-tags-spaces.md) | 3 | — | Merge two tags; re-import doesn't resurrect the old one |
| 10 | [10-search.md](10-search.md) | 3, 9 | S3 | "That article about the thing" in <150 ms at 10k items |
| 8 | [08-reader.md](08-reader.md) | 3 | — | A highlight survives a re-extract, or says it can't |
| 6 | [06-media.md](06-media.md) | 2 (4 for remote intake) | S6, S12 | A Telegram photo and album, and a 20 MB PDF, are searchable |
| 7 | [07-transcripts.md](07-transcripts.md) | 3 | S8 | A YouTube link is searchable by what is said |
| 11 | [11-archive-linkrot.md](11-archive-linkrot.md) | 1, 3 | S4 | A JS-heavy page is readable offline; a dead link is honest |
| 12b | [12-durability.md](12-durability.md) (second pass) | 2 | — | The Status page answers "is it working?" cold |
| 13 | [13-extension.md](13-extension.md) (post-v1) | 4, 8 | — | Save from Zen, a highlight on the page, and the highlight painted on revisit |
| 14 | [14-quiet-chrome.md](14-quiet-chrome.md) | 3, 9, 10 | — | The library opens on items: Spaces on a shelf (list screen + floating drawer), a hazard that vanishes at zero, search floating where it belongs |
| 15 | [15-something-to-look-at.md](15-something-to-look-at.md) | 3 | — | Imageless saves wear one of eight painted covers the model picked; no gradient-with-glyph placeholder anywhere |
| 16 | [16-edit-an-item.md](16-edit-an-item.md) | 3, 9, 15 | — | Fix an item after it is saved: its date, its picture, its name and its link, and the fix stays |
| 17 | [17-item-actions-and-images.md](17-item-actions-and-images.md) | 3, 16 (media groundwork from 6) | — | Force a fetch or a new summary on any item, add an image as a new image item or to an existing gallery, and keep an imported cover through a re-read |
| 18 | [18-the-notebook-export.md](18-the-notebook-export.md) | 12a | — | `harbor export --format notebook` writes every item as a note in the shared shape, and `--push` lands the library in the notebook |

The table is in **build sequence** order, not number order; the numbers are stable ids that the
design doc, the mockup notes and the commit history refer to.

Ordering is deliberately *usable-first*: 0–3 is already a working link-and-note library. Everything
after adds v1 scope without ever putting itself in the save path. Phases 4–11 can be reordered
against each other, but two things are fixed: **12a lands before the first real import**, and a
phase never claims a migration number in advance (below).

---

## Build sequence and milestones

Sequence: **0 → 1 → 2 → 3 → 12a → 5 → 4 → 9 → 10 → 8 → 6 → 7 → 11 → 12b.**

Why this order: the import puts the irreplaceable data on the box, so snapshot, backup and the
restore drill come first (12a). Import needs the tag write path from phase 3. The phone gesture (4)
and browsing by theme (9) are what make Raindrop replaceable day to day; images and documents (6),
transcripts (7) and archives (11) widen the library afterwards. Phase 14 is a UI pass over what 2, 3,
9 and 10 built, and can land any time after 10; phase 15 rides the classify call and only needs 3.

| Milestone | After | What is true |
|---|---|---|
| M1 Deployed | 0 | An empty Harbor updates itself and rolls back |
| M2 Saves land | 2 | `curl`/Telegram/composer saves become items |
| M3 Organises itself | 3 | Links are filed, tagged, summarised and keyword-searchable |
| M4 Safe to import | 12a | A restore from R2 on a clean box has been *run*; export works |
| **M5 Cancel Raindrop** | 5, 4, 9 | The old library is in, the phone gesture works, and it can be browsed by tag and Space |
| M6 Whole v1 | 6–8, 10–12b | Images, documents, transcripts, reader, hybrid search, archives, status |

**Sizing, honestly.** "A weekend" is the optimistic case. Phases 3, 6 and 9 each hold several
separable jobs and will likely take two. The milestones above are the real checkpoints; calendar
estimates are not commitments.

**Cut list, in the order to cut if time runs short** (none of these is a settled v1 promise except
where design.md says so — cutting one means editing design.md first):
1. AI Space suggestions (phase 9; Spaces work without them).
2. Per-kind layouts beyond a generic layout plus article, video, recipe, product (phase 3); the rest
   follow as the data exists.
3. The 40-item scored fixture set shrinks to 20 (phase 3).
4. Fuzz targets that are not parsers or security boundaries drop to seed-corpus tests.
5. Transcripts (phase 7) shrink or drop if spike S8 says the endpoint is too fragile.

Deferred outright: product price-history trends, public sharing (design §10), the Polaris tool.

**Migration numbering.** Strictly sequential in *merge order* (`0001`, `0002`, …), each named for the
phase that introduced it. A phase plan that says "migration 0003" means "the next number when this
merges". Phases never reserve numbers, because several can be in flight. `0001` creates the whole
schema from design §7, so most later migrations only add a column or an index.

**Worker routes.** The complete route and token-scope table is design §4. If a phase needs a route
that is not in that table, the table changes first.

---

## Progress

Tick a phase only when **all** of its exit criteria pass, its plan is updated with what actually
happened, and `make check` is green on `main`.

| # | Phase | State |
|---|---|---|
| — | Spikes | ✅ all answered — S1, S2, S3, S5, S6, S7, S9, S10, S11, S12 (S7 → 8897; S3 pass 2026-12-17; S4 pass 2026-12-23: Browser Rendering HTML + screenshot + PDF in one session, 2.9–4.9 s/page on the free plan); S8 pass via yt-dlp + quickjs-ng (2026-12-18), source replaced by Tavily Extract (2026-12-19) |
| 0 | Foundations | ✅ deployed 2026-11-18, updated to `r56.4c93aa8` and rollback-drilled 2026-11-19 |
| 1 | Worker intake | ✅ deployed 2026-11-19; exit demo run, and the `/presign` R2 credential is now set |
| 2 | Core library | ◐ store, Worker ingest, items API, pending window and the library UI are in the tree and green; the potato demo ran in anger on 2026-11-23, leaving two demands unrecorded (kill mid-poll, a second `replay --since`), and the scheduler skeleton waits on phase 9 |
| 3 | Enrichment | ◐ code complete and merged, 95.1% kind accuracy on the 41-case scored set; **the real library was enriched on the potato 2026-11-23/24** — 954 read by the model for $0.51, 359 walled videos filed from public metadata, 163 genuine failures left for phases 6/11. The demo's own two open items: the owner's agreement count, and the RSS/prompt-drift measurements |
| 4 | Front doors | ◐ built and merged (#112, #113); **iPhone demo 2026-12-16**: Safari → Shortcut → item, and the bot's link + note with its `saved` reply. The quick page, token rotation, the 30 MB file and the second-account checks were not run, and the Android share target is unverified (no Android device) |
| 5 | Import | ✅ **the real library imported on the potato 2026-11-23, from Settings → Import**: 1,476 items, twice (second pass all merges), the HTML twin, and a cancelled-then-resumed pass. The two criteria that need phases 8 and 10 moved to those plans' demos |
| 6 | Images + documents | ◐ documents first: PDF text layer read and merged (#74), S6 answered; scans wait on the OCR decision (#99), and the image half is #75, whose S12 gate is now answered |
| 7 | Transcripts | ✅ built and demoed 2026-12-20 (`r527.f910aa5`): video transcripts via Tavily Extract (the yt-dlp/quickjs path hung the potato on 2026-12-19 and was removed), podcasts from published feed transcripts, item-page transcript panel + `/api/items/{id}/transcript`, `harbor enrich --transcripts`; backfill of the 355 waiting videos: 170 became `ok` (171 rows carry a transcript with the one pre-flight test), 184 `unavailable`, 1 `error` due for retry; search finds transcript phrases (weighted 0.1 below body text); the ~48% rate and fresh-link results depend on Tavily's page extraction |
| 8 | Reader + highlights | ◐ in progress — the anchor, reader renderer, highlight store/API, re-extraction hook, reader route, item-page highlight list and note preview have landed; the accessibility pass and the phone/desktop demo remain |
| 9 | Tags + Spaces | ◐ built and merged (#121–#124, #135–#138): rules + equivalence property, tag manager, bulk actions, purge + Worker `DELETE /objects`, home chips, Settings → Spaces/Tags, item tag editor + Read later, bulk bar, nightly suggestions. The exit demo on the real library has not been run |
| 10 | Hybrid search | ◐ built and merged (#131–#134): FTS5 + vector cache + cosine + RRF, `GET /api/search` (filters, cursor, degraded mode), `/api/items/{id}/related`, the bottom glassy search bar, related row, tag/source chips, S3 passed (memory gate revised). The weight-tuning session and the potato demo remain |
| 11 | Archive + link rot | ✅ **complete 2026-12-24** (r595.808b927 + Worker 4f7be2f): Worker `/render` one session per page (sanitised HTML + 1200×630 screenshot + on-demand A4 PDF to R2, 20 MB caps, 450 s scheduled budget), single-file inliner (no new dep, 200 KiB per asset, 20 MB HTML), `archive_jobs` queue + legacy backfill + retries/park/429 wait, presigned 302 viewer with `sandbox=""` iframe and cached PDF, card cover → archive screenshot → painted preference (`hasScreenshot`, CSP `HARBOR_R2_HOST`), link checker (30-day min age, 7-day recheck, ≤50/day, text-hash gate, `task_runs` + `last_link_check`), `LinkBadge` (dead/paywalled/quieter error), persisted `items.paywalled`, archived-on date, manual Refresh priority re-archive + normalised content-hash churn guard (`renders.content_hash`), design §11 caps/retention/scheduler recorded. Real-library demo run (screenshot/iframe/download/PDF/checker transitions/dead badge with archive); known pre-existing app-wide `style-src` inline-style console notices remain |
| 12a | Backup, restore drill, export (before first real import) | ◐ code complete and merged; **the real drill ran on the potato 2026-11-23** (1,476 saves, backup → restore → identical counts); the clean-box-from-R2 half is unblocked — presign signs `backups/` and the Worker holds the R2 credential — and needs only the drill run |
| 12b | Status page, maintenance, runbook | ✅ **built 2026-12-25** — `/api/status` operational fields (needs attention, real mirror pending, backup bytes, next maintenance, poll loop, vector cache) + `/settings/status` page, log redaction (`logsafe` + seeded-content test), storage guardrail warning (`HARBOR_DISK_WARN_PCT`, `disk_warn_pct`), runbook disaster-recovery sections (lost Worker/R2/potato, Settings → Status pointer) and Meridian wiring verified on the potato; human demo items remain (stale-backup amber, `/healthz` under load) |
| 13 | Browser extension (post-v1) | ☐ planned, [#129](https://github.com/AutumnsGrove/Harbor/issues/129) |
| 14 | Quiet chrome | ◐ built and deployed 2026-12-18 (`r490.427b826`, #141 + #148): schema 0005 seeded the Spaces group over all 25 Spaces, phone Home at the fold and the Needs attention page (`total` 21) walked on the real library, drawer and top-bar search pill checked on desktop; the mutating edit-mode walk and Space pick on the potato remain; Talk to Harbor stays parked on [#127](https://github.com/AutumnsGrove/Harbor/issues/127) |
| 15 | Something to look at | ◐ built and deployed 2026-12-18 (`r490.427b826`, #144 + #148): pipeline picks on new saves, seeded fallback and item picker draw on the old library; `harbor feel --dry-run` counted 233 imageless items at an estimated **$0.0089** and the backfill ran 2026-12-18 17:59Z — 233 asked, 233 written, $0.00749 total; the fresh-save demo remains |
| 16 | Edit an item | ◐ built and deployed 2026-12-18; demo ran on the real library — rename from a card, saved-date fix moved the card, cover swap/restore, retry + refile kept the text edits. One criterion failed: a restored imported cover vanished when the re-read page had no `og:image` ([#154](https://github.com/AutumnsGrove/Harbor/issues/154)) — fixed in #158 and deployed `r494.504c18a`; the demo re-run on the potato is outstanding |
| 17 | Item actions + images | ◐ built and tested locally 2026-12-18; the potato deploy and exit demo are pending — Fetch again / Summarize again, imported covers kept through a re-read (#154), composer image items, item galleries and `/api/media/` |
| 18 | The notebook export | ✅ **built and deployed 2026-12-30** (`r637.6cec16d`, #199–#201): `harbor export --format notebook [--out DIR] [--push]`, the shared export shape (`internal/notebook`); the real push landed 1,500 notes under `Literature/Harbor/` and `Saved/`, a re-run all 1,500 `unchanged` |

---

## Target repository layout

Nothing below exists yet except `docs/` and `design/`. This is what the phases build toward; each
phase plan names the parts it adds.

```
Harbor/
├── Makefile                 dev · web · build · test · fuzz · docker · deploy · check
├── Dockerfile               multi-stage: node frontend → Go cross-build → distroless runtime
├── .dockerignore            source-only context; excludes .git, data/, node_modules, web/build
├── docker-compose.yml       project `harbor`, loopback 8897, ./data, ./update-signal
├── .env.example             image digest, UID/GID, port, deployment mode, allowed login/hosts,
│                            Worker URL + potato token, OpenRouter key (placeholders only)
├── contracts/               JSON Schema + fixtures shared by Worker and potato
│   ├── save.schema.json     POST /save request
│   ├── job.schema.json      claim response (one job, with blobs)
│   └── fixtures/            cases both sides validate against
├── server/                  the Go binary (built inside the image, never committed)
│   ├── cmd/harbor/          main: config, wiring, graceful shutdown
│   └── internal/
│       ├── build/           version stamp, env config
│       ├── httpapi/         routes, middleware, identity lock, static embed
│       ├── store/           sqlite open, migrations, every query
│       ├── model/           item, tag, space, media, highlight types
│       ├── canon/           URL canonicalisation (fuzzed)
│       ├── fetch/           capped HTTP client, content types, timeouts
│       ├── extract/         readability, markdown, PDF text (fuzzed)
│       ├── enrich/          Nova decide/chat/embed wrappers + prompts
│       │   └── enrichtest/  fixture-backed fakes (a _test-style package: never linked into the binary)
│       ├── queue/           ingest stage (poll, drain, claim, done) and enrichment stage (priority, retry, backoff)
│       ├── scheduler/       the one in-process scheduler; last runs persisted in task_runs
│       ├── media/           content addressing, thumbnails, mirror
│       ├── search/          FTS5 queries, vector cache, RRF
│       ├── spaces/          rule parse + evaluate (fuzzed)
│       ├── tokens/          door-token admin through the Worker's /admin routes (no secrets stored on the potato)
│       ├── transcripts/     captions, published podcast transcripts
│       ├── backup/          VACUUM INTO, zstd, R2 upload, restore
│       └── workerclient/    the Worker's HTTP API, typed, contract-validated
├── web/                     SvelteKit, static output, embedded at image build time
│   ├── src/app.css          ← design/mockup/css/tokens.css, unchanged
│   ├── src/lib/             components, api client, stores
│   ├── src/routes/          / · /item/[id] · /reader/[id] · /spaces/… · /settings/…
│   ├── build/.gitkeep       the only tracked file in build/; `make web` fills it
│   └── embed.go             //go:embed all:build
├── worker/                  Cloudflare Worker (Hono), D1, R2, Browser Rendering
│   ├── src/index.ts         routes, auth, rate limit
│   ├── src/{queue,blobs,render,presign,mirror,admin,telegram}.ts
│   ├── migrations/          D1 schema
│   └── test/                vitest + miniflare + fast-check
├── deploy/                  update watcher units, install.sh, security notes
├── docs/                    design, questions, plans, update, runbook
└── .github/workflows/       ci.yml (tests + gated multi-arch publish on main)
```

**Packaging rule:** the Dockerfile is the only place the frontend and Go binary are assembled. The
frontend stage runs on `--platform=$BUILDPLATFORM`, the Go stage cross-compiles with
`CGO_ENABLED=0`, and only the distroless runtime is per-arch. `ci.yml` publishes `latest` and the
short SHA only after every test job passes; the potato pulls the digest the watcher pins.

**Package rule:** SQL lives in `store/`, network lives in `fetch/`/`enrich/`/`workerclient/`, and
nothing above `store` knows about `database/sql`. That is what keeps the fuzz targets small enough to
be meaningful.

---

## How to run a phase

1. **Read the plan and the design sections it cites.** If the plan is ambiguous, resolve it in the
   plan before writing code.
2. **Answer the phase's gate.** A spike that fails changes the plan, not the schedule.
3. **Write the failing tests first**, in the order listed under "Tests first" in the phase plan.
   Commit them red if they need a longer discussion; never commit behaviour without them.
4. **Build to green**, then refactor. Keep `make check` green at every commit.
5. **Run the exit demo for real**, on the potato, from the door a human would actually use.
6. **Update the docs in the same branch**: tick the phase here, record anything the build taught in
   [open-questions.md](../open-questions.md), and change [design.md](../design.md) if a decision
   moved.
7. **Update the mockup** if the UI diverged from it — the mockup is the visual reference and drift
   makes it useless.

## What "done" means globally

`make check` green (gofmt, vet, `go test -race`, fuzz smoke, `pnpm check`, vitest, functional
Playwright smoke with no screenshot comparison), the phase demo run on the potato, the docs updated,
and — from phase 0 onward — a container that has survived at least one update-and-rollback cycle. A
phase without a deploy is a prototype, not a phase.
