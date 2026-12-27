# Phase 11 — Archive and link rot

**Status:** ✅ complete (2026-12-24) — slice 1 (2026-12-23): the Worker `/render` route (one Browser
Rendering session per page, per-stage HTML/screenshot/PDF into `archives/<item-id>/<kind>`, scripts
stripped, 20 MB caps), the `renders`/`browser_usage` D1 migration, archive presigning and orphan
sweep, and the 450 s scheduled browser budget are in. Slice 2 (2026-12-23): the server `archive`
package queues every new save (priority) and the existing library backfill (scheduled) in
`archive_jobs` (migration 0009), calls `/render` through workerclient, stores `archives` rows and
retries 15 m / 45 m then parks; a 429 waits out Retry-After without burning an attempt. Slice 3
(2026-12-23): `/api/items/{id}/archive` metadata, presigned 302 redirects for html/screenshot/pdf
(no bytes through the potato), on-demand cached PDF, the `/archive/[id]` viewer with a `sandbox=""`
iframe and the item-page Archive link. Single-file asset inlining (2026-12-24): Worker inliner
embeds stylesheets and images as `<style>`/data URIs under a 200 KiB per-asset cap, 20 MB total cap,
fonts skipped, counts logged. Card image preference (2026-12-24): cover → archive screenshot →
painted cover, `hasScreenshot` on list items, CSP widened to exactly `HARBOR_R2_HOST`. Link checker
(2026-12-24): `internal/linkcheck` staggered, ≤50/day, >30 days old / 7-day recheck,
text-hash gate queues one scheduled re-render only on change, `task_runs` + `last_link_check` on
`/api/status`. Link badge polish (2026-12-24): `LinkBadge.svelte` dead/paywalled/`Couldn't check`
on cards and item page, `items.paywalled` persisted from the classifier (migration 0011),
`archive.updatedAt` and "archived on <date>" beside a dead badge. Manual Refresh re-archive
(2026-12-24): `BulkRefresh` queues a priority archive job for URL items, and the Worker skips the
R2 put/renders rewrite when the artifact's normalised hash/bytes are unchanged; `normaliseForHash`
masks per-render volatile tokens (`mermaid-<epoch>` ids/CSS selectors, nonces, long numeric id
suffixes) so generated ids do not churn (migration `0005_render_content_hash.sql`). **Phase finish
(2026-12-24):** design §11 records the caps, retention and scheduler parameters; real-library demo
run against r595.808b927 / Worker 4f7be2f — screenshot 1200×630 from R2, sandboxed iframe rendered
the archived article, HTML download attachment script-free with inlined data URIs, dead link badge
+ archived date with archive retained, quieter error badge, cached/on-demand PDF 200
`application/pdf`, and a live double render returning identical normalised `content_hash` without
rewriting `renders`. Known pre-existing console noise: app-wide `style-src` inline-style notices
from layout/wordmark/SvelteKit announcer, unrelated to archive routes · **Design refs:** [§5](../design.md#5-save-path) (archives),
[§11](../design.md#11-operations) (link checking, archive history), [C2/K5/L3](../open-questions.md)
**Depends on:** phases 1, 3 · **Gate:**
[S4](spikes.md#s4--browser-rendering-html--screenshot--pdf-in-one-session) · **Est:** a weekend

## Goal

Links keep their contents, and stay honest when the web changes. Every save gets a single-file HTML
archive and a screenshot; PDF is on demand. A daily staggered slice of older items is re-fetched, and a
404 shows an amber "link dead" badge while keeping the last archive. Archived HTML opens in a sandboxed,
script-disabled viewer — never in the app's own origin.

This is the phase that makes the library feel permanent, and the one where "is it archived?" must have
an unambiguous answer per item.

## Scope

In: Worker render routes (HTML, screenshot, PDF), R2 writes for rendered artifacts, `archives` rows,
presigned viewing, the sandboxed viewer, screenshot as card image, PDF on demand, the re-archive/link
check scheduler, `link_status`, badges, content-hash churn control, archive failure as a retryable job.

Out: version history (latest only, M1), WARC, video archiving, cookie walls/authenticated archives,
archive of PDFs as HTML, replay of interactive pages.

## Deliverables

```
worker/src/render.ts        `POST /render {url, kinds}` (potato scope): Browser Rendering content() → HTML,
                            screenshot(), pdf() (on demand). Synchronous — the potato waits (S4 measures
                            the time; switch to accepted-then-poll only if it exceeds ~60 s)
worker/src/presign.ts       extend: archive keys, 5 min TTL
worker/migrations/<next>_renders.sql   transient `renders` records only; the potato's `archives` table is
                             the authoritative per-item record (numbered in merge order)
server/internal/archive/
  request.go    ask the Worker to render; retry; never block the item
  store.go      archives row, content_hash, screenshot key, pdf key
  check.go      the staggered link checker, registered in the in-process scheduler: >30 days old,
                ≤50/day, jitter; fetches and hashes the extracted text on the potato and asks the
                Worker to re-render only when that hash changed
  status.go     ok|dead|error transitions, keep-last-archive rules
server/internal/httpapi/archive.go   presigned redirect, "download original file"
web/src/routes/archive/[id]/+page.svelte    iframe sandbox="" + screenshot + PDF button
web/src/lib/components/LinkBadge.svelte     dead / paywalled / error
```

## Render rules

- **HTML:** single-file (monolith-style inlining: CSS, images as data URIs where size allows, fonts
  skipped), capped at 20 MB. Scripts stripped. A partial render (images failed) is still an archive.
- **Screenshot:** 1200×630, used as the card image when `og:image` is missing. Stored in R2 beside the
  HTML.
- **PDF:** generated on demand for the item page's "save as PDF" action; cached; 20 MB cap.
- **Never on the potato.** The Workers render; the potato asks and stores keys. The potato's egress is
  for fetching text and captions, not Chromium.
- **Daily browser budget (2026-12-23):** scheduled renders (link-check re-archives and backfills)
  stop at **450 s of browser time a UTC day — 75% of the free plan's 600 s**; the remaining 150 s is
  headroom for new saves and user-requested renders, which are never blocked by the 450 s line. The
  Worker tracks browser time per UTC day; at ~4 s/page 450 s is ~110 renders (the link-check cap is
  50). At the free hard cap an archive job simply retries later — the save still commits. A
  1,476-item backfill is ~98 min, about two weeks at 7.5 min/day.
- **Failure is a job, not an item state.** A failed render leaves the item `ready` with no archive and
  a badge; retried 3× then parked.

## Tests first

1. Render request: the Worker accepts `{url, kinds:["html","screenshot"]}`, returns keys + content
   hashes, and a partial result (HTML ok, screenshot failed) is representable and does not fail the
   item.
2. `archives` upsert: one row per item; a second archive with an unchanged `content_hash` does **not**
   rewrite the row or the R2 object (assert on the fake R2 put count); a changed hash overwrites the row
   and writes a new object, leaving the old key deleted (or orphan-swept — **decide and test**).
3. Link check transitions: 200 → `ok`; 404/410 → `dead` + archive retained; 403/429/5xx/timeout →
   `error` + retry later; a `dead` item that comes back to life → `ok` again. Enrichment already
   writes `dead` for a 404 it meets (issue #76), so the checker must treat that as its own verdict
   rather than a foreign value: it may confirm or revive it, never reset it to `error`.
4. Scheduler: only items older than 30 days and not checked in the last 7 days; at most 50 per run;
   ordering is stable and staggered; a crash mid-run resumes without re-checking the same 50.
5. Sandbox: the viewer route renders an `<iframe sandbox="">` with no `allow-scripts`, no
   `allow-same-origin`; the CSP on that route forbids inline script; a fixture archive containing
   `<script>` and an `onerror` attribute is inert (assert by structure, and manually in the demo).
6. Presign: archive keys only, TTL ≤300 s, GET only, and an expired URL is refused.
7. Archive bytes never pass through the potato: assert the handler issues a redirect to the presigned
   URL rather than proxying (a test on the 302 and its `Location`).
8. A page that is 100% JS (empty `content()` before hydration) still yields a screenshot and a
   "reader text unavailable" state — the item is not broken.
9. **Checker budget:** 50 due items whose content is unchanged make 50 potato-side fetches and **zero**
   render requests; one changed page makes exactly one. A dead page (404) makes none.

## Tasks

- [x] Worker render route with S4's session shape (one session for HTML + screenshot, PDF separately if
      needed) and per-stage timeouts. `POST /render {item_id, url, kinds?, scheduled?}` on the
      potato scope; HTML, 1200×630 JPEG screenshot and an on-demand A4 PDF each have their own
      stage and timeout; one session per page; a failed stage is represented per kind and does not
      lose the others; artifacts are written to R2 at `archives/<item-id>/<kind>` with bytes and
      sha256 in the contract response. 2026-12-23.
- [x] Single-file inlining: a small, dependency-light implementation on the Worker (or `monolith` via
      WASM if it fits the bundle budget — record the choice and size). Slice 1 strips `<script>`,
      inline event handlers and `javascript:` URLs and caps the stored HTML at 20 MB; stylesheet and
      image inlining (per-asset cap, recorded skips) is the remaining slice. Built in-house in
      `worker/src/inline.ts` with no new dependency (+6.3 KiB raw / +3.2 KiB gzip; upload 1,069 KiB /
      220 KiB gzip): linked stylesheets become `<style>` (CSS `url()` images inlined, fonts skipped),
      `<img src>` becomes a data URI, assets resolve against the page / `<base href>`, per-asset cap
      200 KiB, finished HTML under 20 MB, 5 s per-asset timeout / 10 s overall deadline, asset fetch
      runs after the browser closes, skipped references stay put and are counted/logged per render.
      2026-12-24.
- [x] `archives` table + migration; `content_hash` computed by the Worker over the rendered HTML.
      The SQLite `archives` table already existed in 0001 (design §7); the Worker's D1 migration
      `0004_renders.sql` adds the transient `renders` proofs and `browser_usage`; `content_hash` is
      the sha256 of the stored HTML archive. 2026-12-23.
- [x] The render request is made right after fetch/extract and runs asynchronously; it never gates
      classify, tag, or embed (design §6 step 3). Archive failure is a retryable job, never a failed
      item. Implemented as an `archive_jobs` row written in the save's own transaction (new save
      priority 0, import backlog scheduled 1) and drained by `archive.Loop`; the render never touches
      the enrichment pipeline. 2026-12-23.
- [x] Archive backfill (settled 2026-12-23, Autumn): the existing 1,476 items get archived too,
      alongside new saves from day one. New saves render immediately; the backfill runs in the
      background from the scheduler and shares the 450 s scheduled budget, never starving new saves.
      `SeedArchiveBackfill` queues legacy URL items in 500-row batches with scheduled=1; the loop
      renders priority jobs first and at most one scheduled job per pass (5 s cadence), stops at
      450 s locally and on the Worker's 429, and a priority save always bypasses that line.
      2026-12-23.
- [x] Card image preference order: `og:image` → screenshot → placeholder; never a broken image.
      List and item DTOs carry `hasScreenshot` (one batched `archives` query per list page); the card
      tries the page cover, falls through on error to `/api/items/{id}/archive/screenshot` and then
      the painted cover, and `coverSource: none` stays painted. The app CSP adds exactly
      `https://HARBOR_R2_HOST` to `img-src` and `frame-src` so R2 redirects load in the browser, and
      the config rejects anything that is not a bare hostname. 2026-12-24.
- [x] Viewer route: screenshot first, "view archive" loads the sandboxed iframe on demand (it is heavy),
      "download HTML" and "download PDF". `/archive/[id]` fetches `/api/items/{id}/archive`,
      shows `/archive/screenshot` first, toggles an `<iframe sandbox="" title="Archived page">`
      with no allow-* attribute, links `?download=1` for the HTML attachment, and links PDF
      on demand. The server answers presigned 302s (no archive bytes proxy) and generates a PDF
      once through the Worker, caching it in `archives.pdf_key`. Item page links Archive when a
      snapshot exists. A fresh HTML or screenshot result clears the cached `pdf_key`/bytes, so a
      re-save, URL edit or re-archive regenerates the PDF instead of serving the old page's. Purge
      queues all three deterministic `archives/<item>/...` keys when an archive row exists, so a
      cleared `pdf_key` cannot leave its R2 object behind. 2026-12-23.
- [x] Link badge: dead (amber), paywalled (amber, from `is_paywalled`), error (amber, quieter). Dead
      badge appears on the card and the item page, with "archived on <date>" beside it.
      `LinkBadge.svelte` owns the three states on both Card and the item page (dead → paywalled →
      error precedence; error is `link-badge error` at 0.68 opacity); dead shows `Link dead`, the
      classifier's flag is `Paywalled`, and a failed check is `Couldn't check`. `is_paywalled` is
      persisted: migration `0011_paywalled.sql` adds `items.paywalled`, `store.Enrichment.Paywalled`
      is written by `ApplyEnrichment` from `Classification.Paywalled`, cleared on URL edit, exposed
      as `paywalled` on the item DTO. `archiveSummary` now carries `updatedAt`; the item page shows
      "archived on <date>" beside a dead badge when the archive exists. 2026-12-24.
- [x] Link checker registered in the in-process scheduler (state in `task_runs`), staggered, capped,
      decoupled from rendering as described above, with a Status page line ("last link check", "next
      batch"). Built as `server/internal/linkcheck` (`TaskName = "link_check"`): ready URL items
      saved >30 days ago and not checked in the last 7 days, ordered never-checked → oldest-checked →
      oldest-saved, ≤50 per UTC day counted from `last_checked_at` (so a restart cannot reset the
      cap). It fetches with the same `fetch.Client` caps/guard as enrichment, extracts text, and
      queues a scheduled archive job (`Store.QueueArchiveJob(id, true)`) only when the text hash
      changed (compared against `items.last_text_hash`, set on every readable 2xx; first check
      falls back to the sha256 of enrichment's `content_text`), then the archive loop renders
      within the shared 450 s/day budget; 404/410/NXDOMAIN
      is `dead`, other failures `error` (a transient failure never turns `dead` into `error`), 2xx is
      `ok`; the archive row is untouched. Each item is stamped as it is checked and `task_runs` is
      recorded only when a pass completes, so a crash resumes with the remaining slice; `/api/status`
      reads `last_link_check` from `task_runs`. Status-page "next batch" line waits on phase 12b.
      Migration `0010_link_check_hash.sql` adds `items.last_text_hash`, the checker's baseline, so a
      changed page queues one re-render and not one every 7 days. 2026-12-24.
- [x] Re-archive on manual Refresh reuses the same path and the same content-hash rule.
      `Store.QueueArchiveJob` and URL edits queue a fresh priority job; the Refresh endpoint's call
      and the content-hash skip wait for the viewer/refresh slice. `BulkRefresh` now also calls
      `enqueueArchiveTx(..., false)` for URL items in the same transaction (priority job, bumps the
      job generation; notes get none), and the Worker's `storeArtifact` hashes the staged bytes
      first and skips the R2 `put`/`renders` row rewrite when the key already holds the same sha256 —
      the potato's `ApplyArchiveResult` already leaves an unchanged archive row and `updated_at`
      alone. `ApplyArchiveResult` now compares the reported HTML/screenshot against the existing archive
      before treating the render as a new cycle, so an unchanged Refresh keeps a cached PDF and does
      not rewrite the row/`updated_at`. Tests cover bulk priority requeue, a repeated render doing
      zero R2 puts while a changed page rewrites only the changed artifact, and unchanged Refresh
      with a cached PDF. The Worker also masks per-render volatile tokens before hashing HTML
      (`normaliseForHash`: `mermaid-<epoch>` ids/CSS selectors, `nonce` attributes, long numeric id
      suffixes — live probe showed robertheaton.com regenerating mermaid ids every load), stored in
      D1 `renders.content_hash` (migration `0005_render_content_hash.sql`); the response
      `content_hash` is the normalised hash while each artifact's `sha256` stays the stored bytes'.
      2026-12-24.
- [x] R2 lifecycle: old archive keys on overwrite, orphan sweep extended to `archives/` prefix. The
      fixed key `archives/<item-id>/<kind>` is overwritten in place, so there is no superseded key;
      `/objects` deletes archive keys and their `renders` proof; the daily sweep deletes
      `archives/` objects with no renders row. `/presign` signs an archive key only when a renders
      row proves the Worker wrote it. 2026-12-23.
- [x] Update design.md §11 with the exact caps, the retention rule for superseded archives, and the
      scheduler's parameters as built. 2026-12-24: §11 has the 20 MB artifact/archive caps, 200 KiB
      per-asset inlining cap with 5 s/10 s timeouts, 450 s scheduled browser budget, 30-day min age,
      7-day recheck, 50/day checker cap, stable ordering and `task_runs` state; archive history and
      retention records fixed keys overwritten in place only on a changed normalised hash/bytes,
      latest copy only, purge queues all three keys, daily orphan sweep removes `archives/` objects
      with no `renders` proof.

## Exit criteria

Automated: render/archive/checker tests green; sandbox structure test green; presign TTL test green;
`make check` green.

Demo:

1. Save a JS-heavy SPA and a static article → both get a screenshot; the static one gets a full HTML
   archive; the SPA's archive is a shell with a working screenshot and reader text unavailable.
2. Open the archive viewer on the SPA → the iframe runs no script, the page is visible, the app's own
   navigation is unaffected, and the CSP report shows no violations in the console.
3. Download the archived HTML → it opens standalone in a browser and looks approximately like the page.
4. Archive a page containing a `<script>` that would write a cookie → nothing happens; verify manually.
5. Backdate 60 items past 30 days and run the checker: ≤50 checked, statuses set correctly, a
   deliberately dead URL is badged amber, its archive still opens.
6. Re-archive an unchanged page → no new R2 object (assert from the log/put count), `updated_at`
   unchanged on `archives`.
7. Kill the Worker mid-render → the item is still `ready`, the archive badge says "not archived", and
   the job retries and succeeds after recovery.
8. Generate a PDF on demand → cached; second click is instant; the PDF renders in the sandboxed viewer.

## Risks

- **Browser Rendering cost/limits.** The free plan is 10 browser-minutes a day and 3 concurrent
  browsers. That is why the link checker fetches and hashes on the potato and renders only on change.
  S4 (2026-12-23) measured 2.9–4.9 s wall per page in one session (HTML + screenshot + PDF); ~100
  saves/month spread over 30 days ≈ 13 s/day (~2% of the 600 s allowance), and a failed stage keeps
  the others. An initial backfill of the existing 1,476 items would be ~98 minutes (~10 daily
  allowances): batch it or limit it to chosen kinds, never queue it in one run. If the budget is
  tighter than assumed, the archive becomes weekly rather than per-save for low-value kinds, or
  screenshot-only. Record the decision in design.md.
- **Single-file HTML is a trap for size.** Inline images can explode the 20 MB cap; cap per-asset
  inlining (e.g. ≤200 KB each) and skip the rest, recording how many were skipped.
- **Sandbox escape** is the security boundary of this phase. No `allow-same-origin` with
  `allow-scripts`, ever; archives load from R2's own origin so even a mistake isn't same-origin with the
  library. A presigned R2 object comes back with only the headers stored on the object, so we cannot
  attach a CSP there: the controls are `sandbox=""` on the iframe, scripts stripped at render time, and
  the different origin. Test those three; do not claim a CSP the origin cannot send. The *app's* CSP
  must allow exactly the R2 host for `frame-src` and `img-src`.
- **Dead-link checking burns the site's goodwill.** Real UA, low volume, respect `Retry-After`, no
  retries on 4xx. 50/day is the cap for a reason.
- **Content hashes that change every render** (timestamps, nonces in the HTML) make every re-archive
  look like a change. Normalise volatile attributes before hashing; the churn test is the guard.
- **Archive orphaning.** Overwrites leave old keys; if the sweep doesn't know about `archives/`, storage
  grows silently. Extend the sweep and the Status page storage number.

## Build-time decisions to record

- Inlining implementation and bundle size on the Worker — **settled 2026-12-24:** hand-written
  inliner in `worker/src/inline.ts` over the sanitised HTML, no new package; +6.3 KiB raw / +3.2 KiB
  gzip (upload 1,069 KiB / 220 KiB gzip). Inlined stylesheets are `<style>` blocks, images are
  base64 data URIs, fonts are skipped, CSS is escaped so `</style>` inside a stylesheet stays inert.
- Per-asset inline cap and total archive cap — **settled 2026-12-24:** 200 KiB per asset (asset
  body read capped before over-cap bytes stay in memory), finished HTML under 20 MB; 5 s per-asset
  timeout and 10 s overall inline deadline; skipped assets keep their original URL and are counted
  (`inlined`/`skipped` logged per render).
- Superseded-archive retention — **settled 2026-12-24:** fixed key per kind is overwritten in
  place only when the normalised `content_hash`/bytes change; no superseded keys exist and no
  version history is kept. Purge queues all three fixed keys; the daily orphan sweep deletes any
  `archives/` object with no `renders` row.
- Scheduler parameters — **settled 2026-12-24:** ready URL items saved >30 days ago and not checked
  in 7 days, ordered never-checked → oldest-checked → oldest-saved → seq, **≤50 per UTC day** counted
  from `last_checked_at`, one pass per UTC day recorded in `task_runs` (`link_check`); an interrupted
  slice resumes because each item is stamped as it goes and the task run is written only on a
  complete pass.
- Whether screenshots are re-taken on every re-archive — **settled 2026-12-24:** every changed-page
  render retakes the screenshot in the same browser session; the link checker only queues a render
  on a changed text hash, a manual Refresh renders but identical screenshot bytes are not put to R2,
  and a cached PDF is cleared only when HTML or screenshot actually changed.
- Daily browser budget — **settled 2026-12-23:** 450 s scheduled per UTC day (75% of the 600 s free
  allowance), 150 s left for new saves; tracked in the Worker.
- Archive request shape (2026-12-23): `{item_id, url, kinds?, scheduled?}` — `item_id` is needed for
  the fixed `archives/<item-id>/<kind>` key; `kinds` defaults to `html` + `screenshot`; `scheduled`
  is true only for the link checker and the backfill. Worker `renders` rows are transient proofs;
  the potato's `archives` row is authoritative.
- Archive job (2026-12-23): new/re-save/URL-edit jobs queue in `archive_jobs` (priority); legacy
  items are seeded scheduled=1. Retries 15 m then 45 m, three attempts then parked; a 429 from the
  Worker reschedules at Retry-After without counting an attempt. A render is complete when HTML and
  screenshot both succeed (judged against the current archive cycle's flags on `archive_jobs`, so
  alternating partial retries complete while a requeued job never inherits the previous archive row);
  each requeue bumps `archive_jobs.generation` and results from an older generation are ignored; partial
  successes are stored and the missing kind retried. `archives` keeps per-kind byte sizes (0009) so
  the total is the sum of kept keys, and BulkPurge queues archive keys for R2 deletion through `/objects`.
  A purge while a render is in flight queues the Worker's returned keys into `cleanup_queue` inside
  the same transaction that detects the missing item; if that write fails the loop retries the
  keys from memory on the next pass.
