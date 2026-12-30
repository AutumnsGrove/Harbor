# Open questions → decisions

The refinement agenda, worked through on 2026-11-03. Almost everything is now settled; the
answers are folded into [design.md](design.md) and recorded here with the reasoning that produced
them.

**Still open:** hybrid ranking weights. S4 was verified on 2026-12-23 (one Browser Rendering session
per page returns HTML + screenshot + PDF in 2.9–4.9 s; see
[plans/spikes.md](plans/spikes.md#s4--browser-rendering-html--screenshot--pdf-in-one-session));
S5, S7, S10 and S11 were verified on 2026-11-18 (S7 changed the port to 8897), S9 on 2026-11-22
(highlights are prose; favourites are imported), S3 on 2026-12-17, and S8 on 2026-12-18 (transcripts
via a bundled yt-dlp + quickjs-ng; 8/10 from the potato). Everything else is decided.

Format: ~~question~~ → **decision** → why the alternatives lost.

---

## A. Product shape

### A1. ~~What is the minimum item type set for v1?~~ — **settled: links, notes, and images**
Images land on the potato's disk first (there is room), content-addressed by SHA-256; R2 is an
asynchronous mirror. Vision + OCR are part of the image pipeline. See design §6–7.

### A2. ~~What does "it organizes itself" mean, concretely?~~ — **settled: all of it**
AI `kind`, AI tags, **optional manual tags**, and **Smart Spaces** as a first-class navigation
surface. The schema now has `tags` with per-link `source` (`ai|manual`), plus `spaces` /
`space_items`. The remaining questions are the rule vocabulary for Spaces (H3) and tag
merging/synonyms.

### A3. ~~Do you actually want to read articles in this thing?~~ — **settled: reader + highlights + annotations**
Full reading surface in v1: extracted article view, select-to-highlight, an annotation on each
highlight, and highlights listed on the item. The hard part is anchoring (H2), not the UI.

### A4. ~~Is the UI one screen forever?~~ — **settled: Spaces + recent grid, masonry**
Home is search, Smart Space chips, pending cards, then the recent items in a **masonry** layout
(variable-height cards, responsive columns). Top of Mind / serendipity is a later addition, not
v1.

### A5. ~~Name~~ — **settled: Harbor**
Gesture-family name, chosen now: a harbor is where you bring things in and keep them safe.
`Harbor` is the repo, `harbor` the binary/service/image, and `github.com/AutumnsGrove/Harbor` the
module. Known collision: CNCF Harbor is a container registry; accepted deliberately for a personal
project.

---

## B. Stack & deployment

### B1. ~~What language/runtime for the potato service?~~ — **settled: Go**
Python was ruled out: it "costs" too much in deployment, memory, and maintenance. Parsing works in
Go — `go-readability` + `goquery`, with `trafilatura`/`selectolax` as reference behaviour to match,
not as a dependency.

### B2. ~~UI: Svelte SPA or server-rendered Go + htmx?~~ — **settled: SvelteKit**
Built to static assets and embedded with `go:embed`, same as Warbler/Polaris/bwmon. One binary, no
Node at runtime, no separate static origin. A small JSON API is fine; it is the same origin and the
same identity lock.

### B3. ~~How is it exposed on the tailnet?~~ — **settled: `tailscale serve`**
HTTPS + MagicDNS, app bound to `127.0.0.1:8897` in Compose. Confirm the port is free
(`ss -ltn`) at install. S7 (2026-11-18) found 8895 already held by Pixelsort, so Harbor moved to
8897; 8893 is Sepia, 8894 Coffer reserved, 8895 Pixelsort, 8896 Outpost.

### B4. ~~Worker framework and poll protocol~~ — **settled: Hono + claim-by-update**
- Hono for routing.
- `POST /jobs/claim?limit=N` atomically claims up to N of the oldest claimable jobs (status →
  `claimed`) and returns them with `r2_key` for any blobs; `POST /jobs/:id/{done,failed}` closes
  one. Claim-by-update means duplicate delivery can't double-process. `GET /jobs/pending` is a
  read-only list for the pending cards, and `GET /jobs/replay?since=` re-serves recent done jobs
  after a rollback or restore (see N1, N2). Every route and its token scope: design §4.
- `/save` and `/upload` create rows; `/upload` streams to `incoming/` first, then inserts.
- `/presign` signs short-lived R2 reads for the UI.

### B5. ~~Where does the SQLite file live, and how is it deployed?~~ — **settled: Compose + host bind mount**
`~/Harbor` on the potato, `docker-compose.yml` at the repo root, `./data:/data`, `./update-signal`
mailbox, loopback port 8897 behind `tailscale serve`, image pinned by digest in `.env`. The image is
built by the gated GitHub Actions publish job and pulled from GHCR; the potato never builds. Warbler's
watcher handles updates. Backup remains open (E2): in-app nightly `VACUUM INTO` → R2, plus a
documented, actually-run restore drill.

---

## C. Enrichment pipeline

### C1. ~~Which model, and what exactly does it return?~~ — **settled: Jev + DeepSeek, two calls**
Different model types for different jobs:

- **Classification:** Jev (`typesafe/jev-1.16`, moved from `jev-1.14` on 2026-12-16) through Nova's `decide` — a `choice` question over
  the kind taxonomy, plus optional `noul` checks. Typed answers with probabilities; nothing to
  parse.
- **Tags, summary, title:** `deepseek/deepseek-v4.1-flash-1214` through Nova's
  `provider/openrouter` — 3–6 tags, a two-sentence summary, a cleaned title, strict JSON schema,
  prompt version stored for re-enrichment.

The split is deliberate: a chat model should not be asked to pick from a taxonomy and have its
prose parsed, and a decision model should not be asked to write a summary.

### C2. ~~What gets archived, and who renders it?~~ — **settled**
Every save gets a single-file **HTML** archive and a **screenshot** (the card image); **PDF is on
demand**. The Worker renders and writes to R2; if the Worker is down the save is still accepted and
the archive job retries — it never blocks the save.

### C3. ~~Embeddings: Workers AI or OpenRouter?~~ — **settled: OpenRouter + Nova `embed`**
- **Model:** `perplexity/pplx-embed-v1-0.6b` — **1024 dimensions**, 32K context, **$0.004/M
  tokens**. The cheap default; `pplx-embed-v1-4b` (2560 dims, $0.03/M) is the quality step-up if
  retrieval disappoints.
- **Normalization:** Perplexity vectors are **unnormalized** — compare with cosine, never inner
  product.
- **Where:** Nova's `embed` primitive — **landed** on `main` (`embed`, `embed/openrouter`,
  `embed.NewRoles`), issue [#49](https://github.com/AutumnsGrove/nova/issues/49) is still open for
  bookkeeping. Nova's OpenRouter preset already defaults to `perplexity/pplx-embed-v1-0.6b`, and
  the documented role pins `Dims: 1024`. Harbor is the first consumer; no blocker remains.
- **Storage:** 1024 × 4 bytes ≈ 4 KB per item; 10k items ≈ 40 MB in RAM. Store `model`, `dims`,
  and `content_hash` per row so a model swap is detectable and only changed rows re-embed.

### C4. ~~Failed jobs: what does the user see?~~ — **settled**
Retry **3× with backoff over ~an hour**, then park as `failed` with the error stored. A dismissible
"needs attention" strip in the UI, with one-tap retry. No silent failures.

### C5. ~~Poll cadence and pending visibility~~ — **settled**
30s poll loop with jitter that drains the queue each time; opening the UI triggers an immediate
refresh; pending cards render from the read-only `GET /jobs/pending`. A failed poll is not an error
state — the loop backs off and retries.

---

## D. Front doors

### D1. ~~Is floccus viable?~~ — **dropped**
It targets WebDAV/Nextcloud Bookmarks/Google Drive/local files, not arbitrary JSON. The chosen
front doors are in-app, Telegram, iOS Shortcut / PWA share, and the quick-save page — no WebDAV
surface to maintain.

### D2. ~~Telegram bot: new bot or extend Mira?~~ — **settled: dedicated bot**
Own token, Worker webhook, isolated from Mira. Accepts links, text, photos, documents, and albums
(grouped by `(chat_id, media_group_id)`). Reuses the same intake path as every other door. Serves
**only the owner** (`TELEGRAM_OWNER_ID`) — a bot username is public (N5). Bot API downloads cap at
20 MB.

### D3. ~~Is the iOS Shortcut worth it if the PWA share target exists?~~ — **settled: both**
The Shortcut is the public share-sheet door (`POST /save` on the Worker, `shortcut` token). The PWA
`share_target` is **tailnet-only** (N6): a manifest form POST cannot carry a bearer token and the
PWA is served from the tailnet origin, so it posts to the potato like the quick-save page. iOS has
no `share_target`, which is why the Shortcut exists. Remaining detail (H4): what the Shortcut sends
for a page with no metadata beyond the URL.

### D4. ~~Email-to-save in v1?~~ — **dropped**
Not one of the chosen doors. It can be added later as another Worker route writing to the same
`jobs` table without touching the rest of the system.

---

## E. Security & operations

### E1. ~~Auth model for the write endpoint?~~ — **settled: per-source tokens**
One bearer token per door (`telegram`, `shortcut`) plus the separate `potato` credential, stored
**hashed** in D1 with a `scope`, revocable individually. Door tokens can only append; claim, read
and delete routes answer only to the `potato` token (N1). There is no `quick` token — the quick-save
page is tailnet-only and tokenless. The token also identifies the source, so the item records which
door it came from.

### E2. ~~Backup destination and retention.~~ — **settled**
Nightly `VACUUM INTO` → zstd → **R2 with 30 daily snapshots**, plus an `rsync` copy to the
**MacBook Air** (`100.94.193.102`, this machine) when it's online — not the mini. This is
Vaultwarden's existing backup pattern, reused. The media mirror is continuous and retrying, not
nightly. Restore drill documented and actually run once; restoring the DB without the media is not
a restore.

### E3. ~~Export format and commitment.~~ — **settled**
One command writes **JSON + Markdown + Netscape HTML**, plus a `media/` folder and `manifest.json`
so the export is restorable and readable without the app. Tested in CI with a fixture from day one.
Never a roach motel.

### E4. ~~How does the browser reach archived files in R2?~~ — **settled: presigned URLs**
Private bucket. The potato asks the Worker for a short-lived S3-style presigned GET (~5 minutes,
signed with a read-only R2 credential held as a Worker secret) and the browser fetches directly from
R2; archive bytes never pass through the potato **or the Worker**. A Worker-served HMAC URL was
rejected: it would be a public read path.

### E5. ~~Public sharing — confirm it's out.~~ — **settled: skip entirely**
No public read path exists in v1. The intake Worker stays append-only. When sharing becomes a real
need it is a **separate** share Worker and R2 bucket that the potato pushes explicitly chosen items
to — the pixelsort-go pattern (`pixelsort-go/PLAN.md` §6b) — never a read route on this Worker and
never the UI. Deliberately out of the core buildout.

### E6. ~~Cost/usage guardrails~~ — **settled**
5 MB page cap, 8k model input tokens, 25 MB per uploaded blob, 20 MB per archive, 10 saves/min/IP.
When a cap or free tier is hit, the queue **pauses and reports** rather than failing permanently.

---

### E7. ~~R2 upload abuse and orphan cleanup~~ — **settled**
25 MB per-object cap, content-type allowlist (images/PDF/text), per-source token and per-IP rate
limits, `incoming/` prefix with a 7-day orphan sweep, and a storage-threshold alert. Per-source
tokens make abuse attributable and revocable.

---

## F. Polaris integration — **parked (not v1)**

The thread's `search_bookmarks()` tool was the original motivation, but Polaris does not support
MCP servers today and this is explicitly not a v1 concern. No work is planned here: no MCP
endpoint, no read-only SQLite mount, no schema coupling.

If it returns: a small read-only surface owned by Harbor (HTTP or MCP over the tailnet), not
Polaris opening `harbor.db` directly.

---

## G. Things to verify with a spike (not decisions)

1. **Worker streaming upload** — confirm `env.BUCKET.put(key, request.body)` handles a 25 MB
   body on the free plan without buffering or hitting CPU/time limits, and that R2-then-D1 ordering
   leaves a recoverable state when the second step fails. Also: does R2 accept a body of unknown
   length (chunked) or is `Content-Length` mandatory, the Telegram `getFile` 20 MB ceiling, and a
   JSON-Schema validator that runs in Workers (Ajv's code generation does not).
2. **Worker → D1 queue claim semantics** — confirm the atomic update pattern works with D1's
   consistency model, and what happens on duplicate delivery.
3. **Brute-force vector cache** — measure RSS and search latency on the potato at a realistic
   library size (10k vectors × 1024 dims), and confirm the startup load time is acceptable.
4. **Browser Rendering from a Worker on the free plan** — **verified 2026-12-23 (pass)**: one session
   per page returned HTML, a 1200×630 screenshot and a PDF in 2.9–4.9 s across a static article, an
   SPA and a consent wall; a failed PDF stage kept HTML and screenshot; 100 saves/month ≈ 13 s/day
   of the 600 s free allowance, and scheduled work is capped at 450 s/day (75%). See
   [plans/spikes.md](plans/spikes.md#s4--browser-rendering-html--screenshot--pdf-in-one-session).
5. **Nova `embed` integration** — **verified 2026-11-18 (pass)**: 1024 dims, L2 norm 5.151501,
   deterministic, 14 tokens / $0.000000056 per call; a wrong `Dims` is refused. See
   [plans/spikes.md](plans/spikes.md#s5--nova-embed-returns-what-designmd-says).
6. **PDF text extraction in Go** — pick and prove a pure-Go library on a real text PDF and a real
   scan; measure extraction quality and RSS. The scan-detection threshold depends on this.
7. **Port 8895 → 8897** — **verified 2026-11-18 (changed-plan)**: 8895 is Pixelsort. Harbor uses **8897**,
   confirmed free on loopback and the tailnet.
8. **Video transcript source** — prove caption fetching from the potato's residential IP for a few
   real videos, including a no-caption case and a non-English track. Decide whether a bundled
   yt-dlp is needed or the caption endpoint alone is enough.
9. **Real Raindrop export** — **verified 2026-11-22 (pass; highlights corrected)**: the columns are
   `id,title,note,excerpt,url,folder,tags,created,cover,highlights,favorite`, folders are flat, and
   `highlights` is prose (`Highlight:`-prefixed blocks separated by a blank line) rather than
   structured rows — so one `highlights` row per block. `favorite` is imported into a seeded
   **Favourites** Space. See [plans/spikes.md](plans/spikes.md#s9--a-real-raindrop-export). Gates
   phase 5.
10. **Tailscale serve + Docker identity** — **verified 2026-11-18 (pass)**: a forged
    `Tailscale-User-Login` is overwritten, the Docker peer is the bridge gateway (`172.17.0.1`),
    and host-local callers carry no identity header. Gates the phase 0 identity-lock design.
11. **Nova as a dependency** — **verified 2026-11-18 (pass locally; CI at phase 0)**: the repo is
    public; commit `ef460da` (`v0.5.1-0.20261116000603-ef460da11cfc`) fetches from a clean Docker
    build with no secret. The first GitHub Actions run in phase 0 proves the same path.
12. **Image decode memory and EXIF** — measure peak RSS decoding a real 12 MP and a 48 MP phone
    JPEG with the stdlib, pick the EXIF-orientation approach, and set the pixel cap from the number.
    Gates phase 6.

---

## H. Opened by the v1 scope answers

### H1. ~~Image pipeline details~~ — **settled**
- **Model:** `deepseek/deepseek-v4.1-flash-1214`, reused from text enrichment because it accepts
  image input. One call returns `{kind, tags, ocr_text, description, colors}`.
- **Tradeoff accepted:** a recent OCR benchmark put DeepSeek V4.1 Flash at ~80% versus Ling 3.0
  Flash VL at 90–93%. If screenshot/receipt OCR turns out too weak in practice, swap in
  `inclusionai/ling-3.0-flash-vl` — same OpenRouter key, same prompt shape.
- **Caps:** original ≤ 25 MB; thumbnail max 1600px, generated on the potato with Go's `image`
  package (not the Worker). Dedupe by SHA-256 before any model call.
- **Embed:** OCR text + description, same `pplx-embed-v1-0.6b` model as text.

### H2. ~~Highlight anchoring~~ — **settled: quote + prefix/suffix, versioned text**
Store `anchor_json = {quote, prefix, suffix, ordinal, text_hash}` where `text_hash` identifies the
extraction version the highlight was made against. On load, re-anchor the quote against the
current extraction.

- Exact match wins; a unique prefix/suffix match is accepted; an ambiguous or missing match marks
  the highlight **detached** and shows it separately ("couldn't re-anchor") rather than guessing.
- Never store DOM offsets or character offsets as the primary anchor — both drift silently after
  re-extraction.

### H3. ~~Smart Space rule vocabulary~~ — **settled: rules + AI suggestions**
- **Rules:** `{tags_all, tags_any, kinds, sources, within_days, after, before, text,
  similar_to_item}`. `within_days` is the relative window auto Spaces need ("Long reads from the
  past 90 days") — a stored absolute `after` goes stale the next day; `after`/`before` are absolute
  bounds for saved queries. Fields AND, lists OR. `text` matches title, summary, content, note and
  tags. `similar_to_item` is cosine over the embeddings with a fixed config threshold; the mockup
  uses the same field names but its match is a shared-tag stand-in, not real cosine (N7).
- `auto` spaces evaluate live from their rule; `saved` spaces are explicit queries; `space_items`
  is only for manual pinning.
- **AI may suggest** a Space from a pattern ("you keep saving ARM SBCs — make a Space?"), but the
  user names it and chooses to keep it. The model never silently creates or renames a Space.

### H4. ~~What the in-app composer can save~~ — **settled**
URL + note + up to **10 images** per save (raised from 4 so a Telegram album fits), one `items` row. A quote is just a note
(there is no `quote` kind; see J1). No rich-text editor, no tag picker at save time (edit tags after).

### H5. ~~Telegram media handling~~ — **settled**
Photos, documents, text, and albums (grouped by `media_group_id`). With no caption, the title falls
back to the AI description, then the filename.

---

---

## I. Adoption & lifecycle

### I1. ~~Import the existing library?~~ — **settled: Raindrop CSV + Netscape HTML**
Both importers in v1. CSV preserves title, note, excerpt, URL, tags, created date, cover, and
highlights; collections become **manual Spaces**. HTML folders become manual Spaces. Import is
idempotent by canonical URL and merges like a re-save. Available in Settings and as a CLI for big
files.

### I2. ~~Read state / reading queue?~~ — **settled: no read state**
A library first. **Read later** is an optional hand-curated **manual Space**, not an unread/read
boolean and not a queue. A real queue (progress, reminders, daily picks) is a later version if
it's ever wanted.

### I3. ~~Re-saving a duplicate URL?~~ — **settled: merge + refresh**
One canonical item per URL. Append the new note, union tags, keep Read later membership, refresh
metadata/archive/screenshot, bump `saved_at`. A URL whose item is in Recently deleted is restored
and merged, not duplicated (N8). Canonicalisation drops fragments and tracking
parameters. A manual Refresh does the same without adding a note.

### I4. ~~Deleting an item?~~ — **settled: Recently deleted, 30 days**
Soft delete with an undo window, then purge the DB row (cascading media/highlights/tags), local
files, and R2 keys together. The Worker owns a token-gated purge route so the potato doesn't hold
R2 credentials for ordinary deletes.

### I5. ~~How editable is an item?~~ — **settled: Markdown, edit everything**
Title, note, tags, kind, and Read later are all editable. Notes render Markdown with a preview
toggle (sanitised server-side). The library is yours; the model's choice of kind is a default, not
a verdict.

---

## J. Shape of the library

### J1. ~~Kind taxonomy~~ — **settled: 12 kinds**
article, product, book, recipe, video, tweet, note, image, paper, podcast, place, movie.
`article` is the catch-all for written pages and unclassifiable links (including repos); the model
is never allowed to return `unknown`. Quote folds into note.

### J2. ~~Search behavior~~ — **settled: instant + hybrid + chips**
Results update as you type (~200 ms debounce, 2-character minimum). FTS5 and vector results are
merged with reciprocal rank fusion. Filter chips for kind, tag, source, and date. No separate
search page.

### J3. ~~Bulk actions~~ — **settled**
Multi-select with a bulk bar: **Delete, Tag, Add to Space, Refresh**. Long-press on mobile. Built
for cleaning up the Raindrop import.

### J4. ~~PDFs and documents~~ — **settled; the text layer is built, the OCR is #99**
Local text-layer extraction for FTS5 and embeddings, by `github.com/ledongthuc/pdf` with Harbor's own
gap-aware walker — spike S6's verdict, with the numbers in [spikes.md](plans/spikes.md#s6--pdf-text-extraction-in-pure-go).
A document under 50 characters per page over at least 3 pages, or with no text at all, is filed ready
with a badge and no model call (issue #74).

If the text layer is empty or tiny compared to the page count, OCR the first ~10 pages with
`deepseek/deepseek-v4.1-flash-1214`, capped per document. **Not built, and not buildable as written:**
no pure-Go library rasterises a PDF page, so "OCR the first N pages" needs poppler in the image or a
page renderer as a dependency, and OpenRouter's own PDF parsing needs a document part Nova does not
carry yet ([nova#153](https://github.com/AutumnsGrove/nova/issues/153)). Issue #99 holds the decision.
PDF archives stay on demand.

### J5. ~~Tag management~~ — **settled: full manager + AI normalization**
- On write: trim, collapse whitespace, lowercase, and **reuse an existing canonical tag** when one
  fits (the enrichment prompt carries the current vocabulary).
- Global tag manager: rename, merge, delete. A merge reassigns items and leaves the old spelling
  in `tag_aliases`, so a re-import or a later AI tag maps back to the canonical tag.

---

## K. Look, durability, and the wider web

### K1. ~~Visual direction~~ — **settled: the blend, built in `design/mockup/`**
Lantern layout, Chart Room colour, Quiet Gallery feel. See design.md §9 and `design/mockup/README.md`.
Original note:
Dark mode only. Calm editorial spacing, image-first masonry, a night-sky/amber hint from the
homelab family but its own identity. Mockups are a separate pass with Claude; this is direction,
not a spec.

### K2. ~~Backup encryption~~ — **settled: none extra**
Private R2 bucket + R2 server-side encryption. Accepted risk: anyone with bucket credentials can
read the library. Coffer encrypts because it holds financial data; this is a personal library, not
that.

### K3. ~~PWA scope~~ — **settled: installable + share target**
Manifest, icons, full-screen, Android `share_target` (tailnet-only — see D3/N6). **No service
worker, no offline cache.** The tailnet is assumed up.

### K4. ~~Video transcripts~~ — **settled: in v1, best-effort**
Fetch captions on the potato (not the Worker — residential egress behaves better), store in
`transcript_text`, feed FTS5 + embeddings. No captions → `transcript_state='unavailable'`, item
still succeeds. Podcasts use a published transcript if one exists; no audio transcription in v1.
Transcript source is a spike ([S8](plans/spikes.md#s8--video-transcript-source-from-the-potatos-ip),
passed 2026-12-18: bundled yt-dlp + quickjs-ng, no login, throttled).

### K5. ~~Link rot~~ — **settled: scheduled re-archive + checker**
Daily staggered slice of items older than 30 days (capped ~50/day): refresh archive/screenshot,
set `link_status` to `ok|dead|error`, keep the last archive on death, and skip writes when the
archive `content_hash` is unchanged.

---

## L. Reading, first run, and self-knowledge

### L1. ~~Highlight scope~~ — **settled: articles only**
Reader view of extracted article text; select-to-highlight with an annotation. PDFs and archived
pages are view-only in v1. PDF highlighting is a later addition with its own viewer.

### L2. ~~First run~~ — **settled: import or first link**
A two-path empty state: **Import Raindrop** or **Paste a first link**. No multi-step wizard.

### L3. ~~Archive viewing~~ — **settled: reader primary, sandboxed viewer**
Reader text is the default. The archived HTML opens in a sandboxed viewer (scripts disabled, no
forms, isolated R2 origin) and is downloadable. The app never renders archived HTML unsandboxed.

### L4. ~~Observability~~ — **settled: logs + Status page**
Structured JSON logs to stdout, plus a Settings **Status** page: last poll, queue depth, last
backup, mirror lag, disk usage, last link check. No telemetry, no external logging.

---

## M. History, relatedness, and recovery

### M1. ~~Archive version history~~ — **settled: latest only**
One archive per item (`archives.item_id` is the PK). Scheduled re-archive overwrites only when the
page `content_hash` changes; unchanged pages are skipped. No version history, no version picker.

### M2. ~~Related items~~ — **settled: yes, 3–6**
A quiet row at the bottom of the item page, powered by the embedding index you already maintain.
Not a graph view; just "what else is like this".

### M3. ~~Desktop quick save~~ — **settled: none**
No Raycast/Alfred helper and no bookmarklet. The four doors stand: in-app composer, Telegram,
iOS Shortcut / PWA share, tailnet quick-save page.

### M4. ~~Restore interface~~ — **settled: CLI + drill**
`harbor restore <snapshot>` on the potato with the container stopped, plus a documented drill that
is actually run. Settings reports the last backup but never restores in place — the app must not
replace the database it is running on.

### M5. ~~mymind import~~ — **settled: not in v1**
Raindrop CSV + Netscape HTML only. mymind's export is `cards.csv` plus files and desktop-only;
revisit if a real export ever lands on disk.

---

## N. The 2026-11-04 plan audit

A stronger-model review of `docs/plans/` found seams between phases that the quick first pass left
unowned. These are the decisions it forced, with why the alternatives lost. Mirrored in design.md §13.

### N1. ~~Are door tokens really append-only?~~ — **settled: scopes**
As first written, "the same source token" gated both `/save` and `/jobs/claim` + `/presign`, so a
leaked `shortcut` token could read other saves. Tokens now carry a `scope`: **door** (`telegram`,
`shortcut`) reaches only `/save` and `/upload`; **potato** reaches claim, pending, replay, presign,
mirror, purge, render, backups and admin. Rejected: separate Workers per scope (more to deploy for one
user); trusting obscurity of routes.

### N2. ~~When is a Worker job "done", and what protects remote saves from a rollback?~~ — **settled**
Done = the item row is durably inserted on the potato. Enrichment retries then live on the item.
Rejected: done-after-enrichment, which lets the 10-minute lease expire during the hour-long retry
window and double-processes. The Worker keeps done jobs and blobs, and `harbor replay --since`
re-ingests them, because a rollback or restore otherwise silently drops remote saves that D1 believes
are finished. Ingest is idempotent, so replay is always safe.

### N3. ~~Pending cards and batch claiming~~ — **settled**
Read-only `GET /jobs/pending` for the UI; `POST /jobs/claim?limit=N` and a drain loop for the potato.
Rejected: showing pending cards from the claim response (claiming one job per 30 s poll makes ten
Telegram saves take five minutes and leaves queued jobs invisible).

### N4. ~~Import backlog starving fresh saves~~ — **settled: `priority`**
Enrichment is its own stage, ordered by `priority` then `next_attempt_at`. Import and bulk refresh run
at -1. Rejected: a second worker goroutine (concurrency is the OOM risk on this box).

### N5. ~~Who may use the Telegram bot?~~ — **settled: the owner only**
The Worker checks the sender against `TELEGRAM_OWNER_ID` before any D1 write; strangers are dropped
with a 200. A bot username is public, so without this anyone can spend the LLM budget and fill R2.

### N6. ~~Is the PWA share target a public door?~~ — **settled: no, tailnet-only**
A manifest `share_target` is a plain form POST and cannot attach a bearer header, and the PWA is
served from the tailnet origin. It posts to the potato (`source='share'`), like the quick-save page
(`source='quick'`). The iOS Shortcut is the one public share-sheet door. Real public sharing is a
separate, much later project (E5, design §10).

### N7. ~~Space rule vocabulary vs the mockup~~ — **settled: `within_days` added**
See H3. The mockup is the visual reference and the rule *semantics* oracle for AND/OR behaviour, and
it now carries the settled field names (`within_days`, `similar_to_item`). Its `similar_to_item`
match is still a tag-overlap shortcut; the equivalence test's reference evaluator follows H3, not the
mockup's JavaScript.

### N8. ~~Items, clocks, and deleted URLs~~ — **settled**
`created_at` (original date), `saved_at` (last save; home sorts on it; imports set it to
`created_at`), `updated_at` (last edit). The unique URL index includes soft-deleted rows, so a re-save
of a deleted URL restores and merges. `url_original` keeps the raw URL so canonicalisation can be
fixed later. Rejected: sorting home by `created_at` (kills "re-saving resurfaces") or by `updated_at`
(an edit would reorder the library).

### N9. ~~Data-model gaps~~ — **settled in design §7**
Foreign keys with cascades on every child table; `seq` surrogate for FTS5; `tags_text` so tags are
searchable; `content_md` for the reader; `details_json` (JSON-LD first) for per-kind pages;
`archives` holds three keys; media gets `pdf_text_state` and `derived_at`; bookkeeping tables
(`processed_jobs`, `import_runs`, `task_runs`, `space_suggestions`). Price-history trends are
deferred rather than silently promised.

### N10. ~~Egress and the identity lock~~ — **settled**
A hostname egress allowlist is impossible for an app that fetches arbitrary pages, so the controls are
a dial-time SSRF guard (including the Tailscale ranges) plus a host firewall rule. The identity lock
is header-based with `/healthz` and `/api/status` as the only header-less exemptions, because
`tailscale serve` and Docker both make "loopback" meaningless as a test. (Spike S10 confirms.)

### N11. ~~Schedulers, CLI, and rsync in a distroless image~~ — **settled**
One in-process scheduler with persisted `task_runs`; CLI subcommands via `docker compose run|exec`;
rsync to the MacBook is a host-side script, pulled by the Mac. The link checker fetches and hashes on
the potato and asks the Worker to re-render only on change, because Browser Rendering's free plan is
10 browser-minutes a day.

### N12. ~~Order of work~~ — **settled: back up before the first real import**
Build sequence 0 → 1 → 2 → 3 → 12a → 5 → 4 → 9. Phase 12a (snapshot, backup, restore drill, export)
precedes the import that puts the irreplaceable data on the box. The "I can cancel Raindrop" milestone
is after phase 9. Phase numbers are stable ids, not the order. Plans README has the detail and the
cut list.

---

## O. Packaging and test policy (2026-11-18)

### O1. ~~Does Harbor deploy as a binary or a container?~~ — **settled: a published container**
GitHub Actions builds the frontend and the Go binary inside the Dockerfile and publishes one
multi-arch image per passing `main` commit to `ghcr.io/autumnsgrove/harbor` (`latest` + short SHA).
The potato only pulls a digest-pinned image; `web/build/` is git-ignored except `.gitkeep`, and no
binary is committed. Rejected: building on the potato (slow, RAM-hungry, and every sibling service
already pulls), and committing `web/build/` (source and output drift, and the image would no longer
be reproducible from the commit).

### O2. ~~Do the E2E tests compare screenshots?~~ — **settled: no visual regression**
Playwright keeps three functional flows at desktop and 390 px and asserts URLs, text, state and
accessibility. It does **not** call `toHaveScreenshot`/`toMatchSnapshot`, keep reference images, or
pixel-diff anything. Rejected: screenshot comparison is slow (the 20-minute CI job that adds little),
brittle across fonts and antialiasing, and does not catch the bugs Harbor actually has. Visual drift
is a human review against `design/mockup/`, not a gate.

### O3. ~~Which port?~~ — **settled: 8897**
See B3/N12 and spike S7. 8895 is Pixelsort, 8893 Sepia, 8894 Coffer reserved, 8896 Outpost. 8897 was
verified free on both loopback and the tailnet on 2026-11-18.

## P. What the web answers (2026-11-26)

Prompted by the library's own failure list, read off the potato: **148 rows in Needs attention**, and
almost none of them a Harbor fault. 39 × `answered 403`, 34 × `answered 404`, 23 × timeout (16 of
them uniqlo), 6 × `429`, 6 × TLS, 3 × `401`, 2 × dead DNS. Each of these was a real save of hers, so
each answer below is about keeping the row, not about clearing the number.

### P1. ~~Does the fetcher identify itself honestly?~~ — **settled: no, it presents a browser UA**
This reverses the earlier decision (design §6 step 1 and the `Harbor/0` User-Agent), on evidence:
`https://www.uniqlo.com/us/en/products/E478339-000/00?…` answers **200 in 0.7 s with a browser UA**
and never answers `curl/8` or `Harbor/r250`, and 16 of the 23 timeouts were that one shop. Retail
sites she actually saves from (rei, etsy, kate spade, swarovski) answer a browser and 403 a stranger.
Rejected: staying honest and accepting the loss (it is 40+ real saves reading "couldn't read this"),
and a per-host allowlist of browser UAs (an upkeep list that goes stale the moment a site changes its
check). Accepted cost: a page that serves *us* a JavaScript shell is now our own doing. It is still
not a failed save — a body with no readable text goes to the model with its title and Open Graph tags,
which is how The Strand was filed — and only a save with nothing to file it under fails.

### P2. ~~Is a wall a failed save?~~ — **settled: no — filed `ready`, badged, `wall.v1`**
401, 403 and 451 are the site refusing this client, which no retry can fix; parking them as `failed`
put 40+ of her rows in an amber "couldn't read this" strip that was not true. The row keeps its
imported title and note, gets `prompt_version='wall.v1'` and `extract_error` saying so, and shows a
**walled** badge.
**No model call and no tags**: a summary written from a title alone is a fabrication the library
cannot take back. Rejected: a fifth `state` (design says a walled item *stays* `ready`, and state is
the queue's vocabulary, not the reader's), a new `walled_at` column (one fact, and
`prompt_version`'s marker idiom already exists for exactly this — `oembed.v1` does the same job for
a video), and reusing `link_status='error'` (it means "the checker could not tell", which is phase
11's retry story, and a permanent 403 is not that).

### P3. ~~Is a dead link a failed save?~~ — **settled: no — `link_status='dead'`**
404 and 410, and a host that no longer resolves (NXDOMAIN), are the page being gone. The row is filed
`ready` from what the save has, `prompt_version='dead.v1'`, and carries `link_status='dead'` with
`last_checked_at`, which is the same answer phase 11's checker would reach — so the checker *updates*
that verdict (a link that comes back is `ok` again) instead of contradicting it. Rejected: a second
column for death (two fields holding one fact is the drift design §7 exists to prevent), and leaving
`link_status` alone until phase 11 (the rows would be filed today with no badge saying why they are
thin).

### P4. ~~How long is the retry budget?~~ — **settled: 3 tries over ~an hour; 5 over ~16 h for a 429**
C4's three tries over an hour stands for a broken answer: a 5xx, a timeout, a TLS failure, an
unparseable body. A 429 is different — the page exists and asked us to come back — so rate limiting
gets 15 m, 45 m, 3 h, 12 h and parks only after that. Rejected: infinite retry for 429 (an item that
never leaves the queue and never asks anything of her), and one budget for both causes (a site that
asked us to slow down is parked inside the hour, which reads as permanent for an answer that was
explicitly temporary).

## Q. The notebook export (2026-12-29)

Harbor is the second app to write into the notebook (Inky Letters) through the shared export shape
(ink's `docs/EXPORT.md`, ink D41/D122). The shape and the door were already settled in ink's repo;
the questions below are Harbor's half, answered by Autumn through the qna tool before any code.

### Q1. ~~Which Harbor kinds go under `Literature/Harbor/`?~~ — **settled: things read, listened to or watched**
`article`, `book`, `paper`, `podcast`, `video` and `movie` go to `Literature/Harbor/`; every other
kind (`product`, `image`, `recipe`, `tweet`, `place`, `note`) goes to `Saved/<kind-slug>/`. The
shared shape's wording said "read or listened to"; she includes watching, which moves the 431 videos
and 14 movies beside the articles. Rejected: read-and-listen only (videos filed as Saved/video reads
like a drawer, not the library), and articles-and-papers only (books and podcasts are the same kind
of thing as articles).

### Q2. ~~Which marked sections should a Harbor note carry?~~ — **settled: all four**
`summary` (the model's), `notes` (her own note on the item), `content` (the reader's markdown — no extracted-text fallback,
see Q6) and `highlights` (quote blockquotes with their `hl` comments).
Rejected: dropping `content` to keep the vault small (19.5 MB of article text is worth having in the
one place that outlives the app), and dropping `summary` (it is Harbor's enrichment and the reason
items are useful at a glance).

### Q3. ~~How is the notebook export reached on the CLI?~~ — **settled: a format on `harbor export`**
`harbor export --out DIR --format notebook` writes the files, `harbor export --format notebook
--push` sends them (`--out` is then optional), and both together does both. The token is
`HARBOR_INGEST_TOKEN` in `~/Harbor/.env`, the URL `HARBOR_INGEST_URL` (default
`http://127.0.0.1:8902`). Rejected: a separate `harbor notebook export` subcommand (Glimmer's
shape) — one export command, one contract document, one set of guarantees.

### Q4. ~~How far does the first rollout go?~~ — **settled: deploy and push all**
The PR merges, the watcher deploys, the `harbor` ingest token is minted in the notebook and written
to `~/Harbor/.env`, and the whole library (1,491 live + 9 soft-deleted items) is pushed into the
real vault, with ink's and homelab's docs updated as built. Rejected: staging an export for her to
read before the real push (she wants the library in).

### Q5. ~~What happens to a note over the door's 1 MiB cap?~~ — **settled: drop `content`, keep the rest**
Two items have reader markdown over 900 KB (one at 2.1 MB) and the door refuses a composed note over
1 MiB with 413. Such a note is written without its `content` section; summary, note and highlights
still go. Rejected: truncating the text (mangled words are worse than absent ones) and failing the
item (a 413 is not a send to retry).

### Q6. ~~Does `content` fall back to the extracted text?~~ — **settled: reader markdown only**
Staging the first real export surfaced what the fallback meant: 132 video items carry raw YouTube page
script (`var ytInitialPlayerResponse = {…}`) as their extracted text, 78 MB of it, and the staged export
was 102 MB with the fallback against 16 MB without. The `content` section is the reader's markdown
(`content_md`) and nothing else; a video with no reader markdown keeps its summary, note and highlights
and no `content` section. Rejected: falling back everywhere (junk in the vault and a 100 MB sync), and
falling back for everything but videos (an exception that would need a rule for the next junk-shaped
extract).
