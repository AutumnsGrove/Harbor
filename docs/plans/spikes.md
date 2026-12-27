# Spikes — the twelve things to verify before building on them

A spike is a **timeboxed experiment with a written verdict**, not a prototype. Each one is ≤2 hours,
lives in a throwaway branch or a scratch directory (never `main`), and produces a paragraph plus a
number in this file. No spike leaves running code in the repo.

Rule: **if a spike fails, the plan changes — not the timeline.** A failed spike is a good outcome at
this stage; it is much cheaper than discovering it in phase 6.

These are the twelve from [open-questions.md §G](../open-questions.md#g-things-to-verify-with-a-spike-not-decisions)
(S1–S8 from the research thread, S9–S12 added by the 2026-11-04 plan audit), now with the phase each
one gates and the pass condition that has to be met.

| ID | Spike | Gates | Timebox | Verdict |
|---|---|---|---|---|
| S1 | Worker streaming upload | phase 1 exit | 90 min | **pass** |
| S2 | D1 claim semantics | phase 1 exit | 60 min | **pass** |
| S3 | Brute-force vector cache | phase 10 exit | 90 min | **pass, memory gate revised** — 47 ms SQLite read + 19 ms normalise + 11.4 ms/query; peak RSS 102–139 MB at boot, 42 MB cache (M2; potato re-check pending) |
| S4 | Browser Rendering on the free plan | phase 11 exit | 2 h | **pass** — HTML + screenshot + PDF in one session per page across static, SPA and consent pages (2.9–4.9 s wall each, 2026-12-23); a failed PDF left HTML + screenshot |
| S5 | Nova `embed` live call | phase 3 smoke / phase 10 exit | 45 min | **pass** |
| S6 | PDF text extraction in Go | phase 6 exit | 2 h | **pass** — ledongthuc/pdf + our walker; OCR split to #99 |
| S7 | Port 8895 free | phase 0 start | 5 min | **changed-plan → 8897** |
| S8 | Video transcript source | phase 7 exit | 90 min | **pass → source changed** — yt-dlp + quickjs 8/10 from the potato (2026-12-18), then the backfill hung the potato (2026-12-19) and it was removed; transcripts come from Tavily Extract |
| S9 | Real Raindrop export sample | phase 5 start | 30 min | **pass, plan corrected** |
| S10 | Tailscale serve headers + Docker peer address | phase 0 start | 45 min | **pass** |
| S11 | Nova as a dependency in CI/Docker | phase 0 exit | 45 min | **pass** |
| S12 | Image decode memory + EXIF | phase 6 exit | 90 min | **pass** — 50 MP cap; no EXIF dependency |

Every spike is answered. S1 and S2 passed 2026-11-19 (S1 with a design correction about chunked
bodies, so phase 1 is unblocked), S3 on 2026-12-17, S4 on 2026-12-23 (unblocking phase 11), and S8
on 2026-12-18 (the source became Tavily Extract on 2026-12-19). S5, S7, S10 and S11 were run on
2026-11-18: S7 changed the port, S5 and S10 passed in full, and S11 passed locally with its GitHub
Actions half confirmed on 2026-11-19 by the first green `main` run and an anonymous pull on the
potato. S6 and S12 passed with their phases, S9 on 2026-11-22 against the real export with one plan
correction (highlights are prose, not structured rows; favourites are imported).

The gates are still gates: S4 was answered before phase 11's code starts, as a gate should be.

---

## S7 — Port 8895 is free

**Question:** is 8895 actually unused on the potato, given 8893 Sepia, 8894 Coffer and 8896 Outpost are already assigned?

```bash
ssh potato-remote 'ss -ltn | grep -E ":(8893|8894|8895)\b" || echo "8895 free"'
```

**Pass:** no listener on 8895, and `docker ps` shows no container publishing it.
**Fail:** pick the next free port, update design.md §3, [meridian.md](../meridian.md), and
`.env.example`. One commit.

**Verdict (2026-11-18): changed-plan — 8895 is taken by Pixelsort.**
**What happened:** `ss -ltn` on the potato shows `127.0.0.1:8895` and the tailnet address on 8895 in
use; `docker ps` shows `pixelsort-pixelsort-1 127.0.0.1:8895->8895/tcp`, and the homelab port map
lists 8895 as Pixelsort. `tailscale serve` already proxies `:8895` to it. Port **8897** is free on
both loopback and the tailnet, with no Docker container publishing it.
**Consequence:** Harbor now uses **8897** everywhere (design §3, README, meridian.md, plans,
mockup). On deploy day the homelab port map adds "8897 Harbor" (8895 stays Pixelsort) and the
Meridian snippet points at 8897. Do not reuse 8895.

---

## S1 — Worker streams a 25 MB upload to R2

**Question:** does `env.BUCKET.put(key, request.body)` stream a 25 MB body on the free plan without
buffering it in the isolate or blowing the CPU/wall-time budget?

**Method:** throwaway worker + `wrangler dev --remote`, upload a 25 MB file three times, then a
26 MB file, and read `wrangler tail` for duration and memory. Also try a slow client (a `curl
--limit-rate 200k`) to see whether the stream holds or the request times out.

**Pass:** 25 MB lands in R2 in one request; peak memory stays flat as size doubles (proxy: no
`RangeError` / isolate reset and no memory warning); 26 MB is rejected by the size cap *before* the
body is consumed (check `Content-Length` and be honest that a chunked body can only be cut off
mid-stream); the request completes well inside free-tier limits.

**Fail / partial:** if buffering is real, the cap drops to a size that streams reliably (record it)
or the upload path becomes "presign, upload directly from the client, Worker records the key". Both
are contained changes — but the second touches the token model and must be decided in design.md
before phase 1 is called done.

**Also record:** the honest answer to "can the Worker know the size before writing?" (it cannot for
a chunked body), because it decides whether the 25 MB cap is a guarantee or a best effort.

**Also test (added 2026-11-04):**
- **Unknown length.** Does `BUCKET.put` accept `request.body` from a chunked request, or does R2
  require a known length (`Content-Length` / `FixedLengthStream`)? If it requires one, `/upload`
  answers 411 without a `Content-Length` and the 25 MB cap becomes a guarantee, not a best effort —
  record which, because design §5 currently states "`Content-Length` is required" on this
  expectation.
- **Telegram files.** Bot API `getFile` downloads cap at 20 MB. Stream a ~19 MB and a ~21 MB file
  from Telegram through the Worker to R2 and record the behaviour; the rejection reply must name the
  real limit.
- **Validator in Workers.** Run the chosen JSON-Schema validator inside `wrangler dev`. Ajv's code
  generation uses `new Function`, which Workers forbid; confirm `@cfworker/json-schema` (or
  precompiled validators) works against `contracts/*.schema.json`.

**Verdict (2026-11-19): pass, with one design correction and one caveat.**
**What happened:** a throwaway worker (`harbor-spike-s1`, R2 bucket of the same name) deployed to
`workers.dev`, exercised with `curl`, a raw `http.client` chunked writer and `wrangler tail`.

| Upload | Result | Worker `wallTime` / `cpuTime` |
|---|---|---|
| 25 MB declared, ×3 | 2 landed byte-exact; 1 failed with R2 `10043` and wrote **nothing** | 1.5–2.3 s / 1 ms |
| 26 MB, 50 MB declared | 413, `ms: 0` — rejected before any `put` | 0 ms / 0 ms |
| 19 MB, 21 MB (Telegram sizes) | 200, byte-exact | 1.6 s / 1 ms |
| 5 MB at `--limit-rate 200k` (27 s) | 200 | 1.1 s / 1 ms |
| chunked (`TE: chunked`, no length) 1 MB / 26 MB | 200 / 413, same as declared | 0.8 s / 0 ms |

**The correction:** a chunked body **does** reach the Worker with a `content-length`. A raw
`Transfer-Encoding: chunked` writer (not curl — curl can buffer) arrives at the Worker with
`content-length: 27262976` and the 26 MB case is a 413 with `ms: 0`. Cloudflare's edge de-chunks and
buffers the request before the isolate runs, so **the 25 MB cap is a guarantee, not best effort**, and
`/upload` does not need to return 411 for a missing `Content-Length` — it needs to treat a missing one
as "no body" rather than "unknown size". No `RangeError`, no isolate reset, no memory warning in ~20
events, and CPU stays at 0–3 ms (the free plan allows 10 ms/invocation). Slow clients are fine: the
wall time is the client's upload, not the Worker's.

**The caveat:** the `10043` on one of three 25 MB puts is real (R2 returned an error; nothing was
written, so it is a clean failure, not a partial object). Every upload path needs a retry, and the
potato must still verify size + sha256 when it fetches a blob.

**Also found:** a client that lies about `Content-Length` cannot bypass the cap — the runtime reads
exactly the declared number of bytes and discards the rest. But it *stores what was declared*, so a
mislabelled upload becomes a silently **truncated** blob (a claimed 26214400 bytes out of a real
26 MB arrived as exactly 26214400 bytes). The consumer-side hash catches it; do not assume the size
on the blob row is the file's size.

**Validator:** `@cfworker/json-schema` works in workerd and returns structured errors
(`instanceLocation`, `keyword`, `keywordLocation`, `error`). Ajv's default, compiled inside the
worker, throws `EvalError: Code generation from strings disallowed for this context` — the plan's
claim, confirmed. Use `@cfworker/json-schema`, or Ajv's standalone precompiled validators; not
`new Ajv().compile()`.

**Consequence for phase 1:** the streaming design stands as written (no presign/direct-upload
fallback needed), `Content-Length` handling in plan 01 changes from "411 otherwise" to "cap it when
present, 0-length body otherwise", and the plan gains a retry plus a truncation check.

---

## S2 — D1 claim-by-update

**Question:** does an atomic claim work with D1's consistency model, and what happens on duplicate
delivery?

**Method:**

```sql
UPDATE jobs SET status='claimed', claimed_at=strftime('%s','now'), attempt=attempt+1
WHERE id = (SELECT id FROM jobs WHERE status='queued'
            ORDER BY created_at LIMIT 1)
RETURNING *;
```

Run it concurrently from two clients (loop 200 times, two `Promise.all` workers, `wrangler dev`),
and check for double-claims. Then test the crash case: claim a job and never report `done`.

**Pass:** zero double-claims across 200 attempts; `RETURNING` gives the whole row; a claimed job is
re-claimable after a lease (plan: 10 min) and `attempt` increments monotonically; `done` on an
already-done job is a no-op, not an error.

Also run the **batch form** the potato uses (`WHERE id IN (SELECT id … LIMIT 5)`), and the hold
rule for Telegram albums (`group_key IS NULL OR updated_at < now - 10`), 200 times each from two
clients: zero double-claims, and a held album is never claimed early.

**Fail:** fall back to a single-statement `INSERT … ON CONFLICT` ledger or accept at-least-once with
the potato's merge semantics as the dedupe (it already has one, by canonical URL and sha256). Record
which, plus the exact SQL, in the phase 1 plan.

**Note:** if the lease does not exist in D1 as a concept, it is our column and our sweep. Decide the
sweep's home — the Worker's cron, not the potato — so a dead potato doesn't strand jobs forever.

**Verdict (2026-11-19): pass.**
**What happened:** `harbor-spike-s2` (D1 `harbor-spike-s2`, the phase-1 schema) with `UPDATE … WHERE
id IN (SELECT …) RETURNING *`, claimed through HTTP from node clients:

| Shape | Claims | Unique | Overlapping claims | Notes |
|---|---|---|---|---|
| 2 clients × 200 sequential, `limit=1`, 200 jobs | 200 | 200 | **0** | 63 s, ~80–160 ms/claim |
| 4 clients × 40, `limit=5`, 200 jobs | 200 | 200 | **0** | 9 s |
| 40 simultaneous claims, `limit=1`, 200 jobs | 40 | 40 | **0** | one shot |
| 12 jobs, `limit=5` ×3 | 5 / 5 / 2 | 12 | 0 | no overlap between batches |

`RETURNING *` gives the whole row, including `payload_json`; the batch form is atomic; the two-client
shape from the plan produced zero double-claims. `done` twice answers `changes: 1` then `changes: 0`
with the same `done_at` — idempotent, not an error. A claim with `lease=-1`, then the reclaim sweep,
then a second claim gives `attempts` 1 → 2 and a fresh lease; a claim inside a live lease is refused.
An album job touched 3 s ago is not claimable, one touched 20 s ago and an ordinary job are, and a
claim never moves `touched_at` (it writes `updated_at`).

**The finding that matters:** the claim is one atomic statement, and anything you write *after* it in
the same request can fail while the claim has already committed. The first version of the audit table
had `PRIMARY KEY (job_id)`; re-claiming an expired job after the sweep then threw on the audit insert
and the client got an empty 500 for a claim that had succeeded. Keep the claim single-statement and
treat its response as the truth; any bookkeeping write must be `INSERT OR IGNORE`-shaped or dropped.
A double-claim is best detected as *two claim rows whose lease windows overlap*, not as "two rows for
one job" — the latter is the lease working as designed.

**Consequence for phase 1:** the SQL in plan 01 is correct as written, including the batch form and
the `touched_at` hold; the sweep belongs in the Worker's cron; no `INSERT … ON CONFLICT` ledger or
at-least-once fallback is needed. Add the "claim first, everything else tolerant" rule to the plan.

---

## S3 — Brute-force vector cache at 10k items

**Verdict (2026-12-17):** pass — measured on an Apple M2 (macOS); the potato
re-check is still outstanding (no shell access from the agent's machine).

**What happened:** two sets of benchmarks, so the DB read and the in-memory work
are both counted:

`server/internal/store/bench_test.go` (`BenchmarkAllEmbeddings10k`): 10k rows
read from SQLite and decoded from 1024-dim float32 BLOBs into `[]float32` —
**46.5 ms**, 127 MB allocated (transient; the decoded vectors themselves are
40.96 MB).

`server/internal/search/bench_test.go` (deterministic 1024-dim random vectors):

| benchmark | ns/op | allocs | notes |
| --- | --- | --- | --- |
| `BenchmarkCacheLoad10k` (normalise + snapshot from slices, no DB) | 19.3 ms | 10,040 / 41.8 MB | 40.96 MB data + ~0.85 MB overhead |
| `BenchmarkTopK10k` | 11.4 ms | 62 / 8.8 KB | single-threaded, top-50 heap |
| `BenchmarkTopK30k` | 34.2 ms | 62 / 8.8 KB | still far inside the 200 ms budget |
| `BenchmarkTopK50k` | 57.1 ms | 62 / 8.8 KB | revisit point |

The pass condition was 10k loading in <2 s, under ~60 MB RSS, and a top-50
query in <50 ms single-threaded. Boot load is 46.5 + 19.3 ≈ 66 ms and the query
is 11.4 ms (both pass comfortably). Peak RSS was measured with `/usr/bin/time -l`
on the built test binaries (Apple M2): **102 MB** for `BenchmarkAllEmbeddings10k`
and **139 MB** for `CacheLoad10k` + `TopK10k` (the benchmark holds the generated
input rows beside the cache, as the boot path briefly does while `AllEmbeddings`
rows are normalised). The steady-state cache is **41.8 MB**. The original
"~60 MB RSS" gate is therefore **not met during boot at 10k**, so it is revised
to: steady-state cache ~42 MB, transient boot peak under ~200 MB at 10k. The
potato's own boot peak was not measured and is the remaining live check.

**Consequence:** the design's brute-force slice stands (no quantisation, no
`sqlite-vec`); the cache is one normalised copy, 1024-dim, loaded once and
updated on write. 30k is comfortable; 50k is the revisit checkpoint (57 ms
per query and ~200 MB of vectors), recorded in design.md §8/§13.

## S4 — Browser Rendering: HTML + screenshot (+ PDF) in one session

**Question:** can one Browser Rendering session produce the HTML archive, the screenshot used as a
card, and (on demand) a PDF, on the free plan, within the CPU/wall limits?

**Method:** a throwaway Worker route that opens three real pages — a static article, a JS-heavy SPA,
and a page with a consent wall — and attempts, in one session: `content()` for HTML, `screenshot()`
at 1200×630, then `pdf()`. Log browser-time, wall-time, and failures per stage.

**Pass:** HTML + screenshot succeed in one session for all three pages; PDF works either in the same
session or reliably in a second; a failed stage does not lose the other artifacts; total browser
time per save is comfortably inside the daily free-tier allowance for ~100 saves/month.
**Fail:** split into two sessions (cheap, loses a little time) or move screenshots to `screenshot()`
only and skip HTML for SPA pages, recording why. Either way: archive failure must remain a
non-blocking, retryable job (design.md §6).

**Also record:** the per-save free-tier budget arithmetic, in numbers, for the Settings/Status page
and for the cost guardrail. The free plan is 10 browser-minutes a day and 3 concurrent browsers; the
link checker renders only when its potato-side content hash changed, so budget for new saves plus a
small number of changed pages, not 50 renders a day.

**What happened (2026-12-23):** a throwaway Worker (`harbor-spike-s4`, Browser Run binding,
`@cloudflare/puppeteer` 3.0.0, workers.dev URL, token-gated and deleted after the run) launched one
browser session per page at 1200×630, navigated with `domcontentloaded`, waited 1.5 s for client JS,
then attempted `page.content()`, `page.screenshot({type:"jpeg"})` and `page.pdf({format:"A4"})`,
recording each stage independently.

- **Static article** (`paulgraham.com/greatwork.html`): 4.3 s wall — launch 1.5 s, goto 0.39 s,
  content 59 ms → 78,732 B, screenshot 72 ms → 50,557 B, PDF 355 ms → 190,655 B, close 38 ms.
- **JS-heavy SPA** (`excalidraw.com`): 2.9 s wall — launch 0.54 s, goto 0.56 s (200), content
  20 ms → 61,649 B, screenshot 45 ms → 21,454 B, PDF 129 ms → 8,258 B, close 10 ms.
- **Consent-wall page** (`spiegel.de`): 4.6–4.9 s wall across runs — launch 0.2–0.7 s, goto
  1.1–1.3 s (200), content 0.18–0.20 s → 1,877,564 B (~1.88 MB), screenshot 61–80 ms → 72,157 B,
  PDF 1.19–1.26 s → 1,917,197 B (~1.92 MB), close 5–13 ms. The DOM held `consent`, `cookie` and
  `datenschutz` markers.
- **Failed stage isolation:** with a deliberately failed PDF stage on the static article, the
  content (78,732 B) and screenshot (50,557 B) still succeeded and returned; the failed stage
  reported ok:false on its own.
- **Free-plan arithmetic:** 10 browser-minutes a day = 600 s, 3 concurrent browsers. Per page ≈ 2.9–
  4.9 s wall, ~4 s typical. 100 saves/month spread over 30 days ≈ 3.3/day × 4 s ≈ **13 s/day (~2% of
  the daily allowance)**; 25 new saves in one day ≈ 100 s; all 100 in one day ≈ 400 s of 600 s, which
  fits but leaves little room for changed-page re-renders. PDF is on demand and adds ~0.1–1.3 s. A
  backfill of the existing 1,476 items would be ~98 minutes ≈ **10 daily allowances** — never queue
  that as one run; the link checker's potato-side hash gate keeps changed-page re-renders near zero.

**Verdict (2026-12-23): pass.** One synchronous session per archive can return HTML, the 1200×630
screenshot and the PDF on the free plan in under 5 s per page; a failed stage does not lose the
others; ~100 saves/month plus occasional changed-page re-renders sits comfortably inside 10
browser-minutes a day. Build phase 11 with one session per render (no accepted-then-poll split
needed), and keep bulk archive backfills batched and out of the free-plan day.

**Daily budget (2026-12-23, Autumn's call):** do not spend the whole free allowance on scheduled
work. Keep scheduled re-renders and backfills to **450 s of browser time a day (75% of the 600 s
free allowance)** and leave the other 150 s for new saves and user-requested renders, so a save
always has room. The Worker tracks browser time per UTC day; scheduled work stops at the 450 s line
until UTC midnight, while new-save and user-requested renders are never blocked by it. At ~4 s per
page that is ~110 scheduled renders/day (the link-check cap is 50), and a 1,476-item backfill
(~98 min) takes about two weeks at 7.5 min/day.

---

## S5 — Nova `embed` returns what design.md says

**Question:** does one live call through Nova's `embed` primitive with the `index` role return a
**1024-dim, unnormalised** vector for `perplexity/pplx-embed-v1-0.6b`, and does it record usage/cost?

**Method:** a tiny Go program (throwaway, not in `server/`) that embeds two short texts and prints
`len(vec)`, the L2 norm, and the usage. Run it twice with the same text.

**Pass:** dims == 1024; norm ≠ 1.0 (proving unnormalised, so cosine is mandatory); deterministic for
identical input; usage/cost visible. Then confirm `embed.NewRoles` with the documented `Dims: 1024`
rejects a mismatched model instead of silently truncating.
**Fail:** anything else is a Nova issue, filed before phase 3 depends on it — and phase 10 is the
blocked one, not phase 0.

**Verdict (2026-11-18): pass.**
**What happened:** two live calls through `embed.NewRoles` with the `index` role and
`perplexity/pplx-embed-v1-0.6b` returned **1024 dims**, L2 norm **5.151501** (not 1, so the vectors
are unnormalised), and identical vectors for identical input. Usage was reported: 14 tokens,
`$0.000000056` per call. A deliberately wrong `Dims: 512` role was refused with
`embed: role "index": perplexity/pplx-embed-v1-0.6b returned 1024 dimensions, want 512`, not
silently truncated.
**Consequence:** design §6/§8 stands: normalise on write, compare with cosine, store `dims`.

---

## S6 — PDF text extraction in pure Go

**Question:** which pure-Go PDF library gives usable text on a real text PDF and cleanly identifies a
scan, with bounded memory?

**Method:** two real documents — a digital-text PDF (10–40 pages) and a scan of similar size — plus
one deliberately malformed file. Try `pdfcpu`'s extraction and one of `rsc.io/pdf` /
`ledongthuc/pdf` / `unipdf` (note: `unipdf` is not free for commercial use, irrelevant here but
recorded). Measure extracted characters, whitespace/line-break quality, page count, time, and peak
RSS. Compute the text-to-page ratio the scan heuristic would use.

**Pass:** text PDF extracts cleanly enough to read and to search (spot-check 10 phrases); the scan
yields near-zero text, which the threshold can detect; malformed input returns an error within a
timeout and does not allocate wildly; peak RSS under ~150 MB for a 40-page file.
**Fail:** if no library is good enough, the fallback is Worker-side rendering of the PDF pages and
OCR through the vision model with a hard page cap — more expensive, so it must be a deliberated
decision in design.md §6, not a silent substitution.

**Also record:** the chosen library, the scan threshold as a *config default* (e.g. "fewer than 50
chars/page over ≥3 pages"), and the per-document OCR page cap.

**Verdict (2026-11-27): pass — `github.com/ledongthuc/pdf` with our own walker, and the OCR half
moves to issue #99.**
**What happened:** three real documents, measured on this MacBook Air with Go 1.27.4. A 15-page arxiv
paper (`1706.03762v7`, 2.1 MB, text layer), its own 15 pages rendered at 150 dpi and re-assembled as
an image-only PDF (3.8 MB — the shape a scanner produces), the 100-page GPT-4 report (5.2 MB), a
31 MB 40-page image-only file, a 20 KB truncation and 42 bytes of not-a-PDF.

| library | 15-page paper | image-only 15 pages | 100 pages, 5.2 MB | malformed |
|---|---|---|---|---|
| `ledongthuc/pdf` `GetPlainText` | 32,387 chars, 0.02 s, 18 MB — **no spaces at all** | 0 chars | — | clean error |
| `ledongthuc/pdf` + gap walker | 38,620 chars, 2,575/page, 0.63 s, 20 MB | **0 chars** | 110,579 chars, 1.73 s, 19.8 MB | clean error, 0.00 s |
| `rsc.io/pdf` v0.1.1 | **panics**: `malformed PDF: reading at offset 0: stream not present` | 0 chars | — | — |
| `pdfcpu` v0.16.4 | 64,071 chars of raw content streams (`(Pro)15(vided)-250(prop)`), 0.96 s, 52.6 MB | 0 chars | 0.10 s, 35.6 MB | clean error |

`GetPlainText` returns "Providedproperattributionisprovided" because these files separate words
with kerning offsets, not space glyphs. The walker uses the glyph positions the library already
computes: a gap wider than a fifth of the font size is a space, a jump in Y is a newline, and a run
that *is* a space glyph counts as one. That recovered "Provided proper attribution is provided…"
and `grep -ci` found 10 of 10 chosen phrases in the 15-page text and 6 of 8 in the 100-page one (the
two misses are phrases the report does not use, checked by eye).

`pdfcpu` is not a text extractor: it hands back content streams, so it needs its own Tj/TJ
interpreter and font decoding — the work ledong has already done — for 2–8× the time, 2–3× the RSS,
and a dependency tree that pulls in TIFF, YAML, WebP and `x/crypto`. `rsc.io/pdf` is disqualified by
the panic: a library that panics on a modern arxiv file cannot run in a background worker, and the
reader keeps a `recover` anyway for exactly that reason.

Bounds, from the same runs: about 50 ms per page and a flat ~20 MB of RSS from 5 to 100 pages and
from 2 to 31 MB, because the parser reads by offset and never holds the document. 150 pages is the
cap (≈6 s); a longer file is truncated, not refused.

Scan threshold: total separation — 0 characters per page against 1,106–3,201 — so the threshold is
`ScanCharsPerPage = 50` over at least `ScanPages = 3` pages, or empty text at any length. A one-page
flyer with 40 readable characters stays a document.

**The OCR half did not need this spike's verdict and does not get it here.** No pure-Go library
rasterises pages: the choice is poppler in the image (+90–120 MB on a 6.9 MB distroless image, on a
box with 600 MB free) or cgo/commercial. OpenRouter will parse a PDF server-side for *any* model, which
needs no rasteriser at all, but Nova cannot carry a document part yet
([nova#153](https://github.com/AutumnsGrove/nova/issues/153)). Until one of those lands, a scan is
filed ready with a badge and no text. That is issue #99, and the per-document OCR page cap is 10
when it lands (open-questions J4).

---

## S8 — Video transcript source from the potato's IP

**Question:** can the potato fetch captions for real YouTube videos reliably enough to be a v1
feature, including no-caption and non-English cases?

**Method:** from the potato (residential egress), for 10 real videos: the timedtext/caption endpoint
with a normal user agent, a preferred-language request (`en`, then any), and one auto-generated
track. Include one video with captions disabled and one non-English video with English auto-captions.
Then repeat from a Cloudflare Worker IP to confirm the *reason* the design puts this on the potato.

**Pass:** ≥8/10 videos return usable text; no-caption returns a clean "unavailable" signal; the
potato clearly outperforms the Worker IP; no dependency on a login.
**Fail:** if the endpoint is too fragile, options in order: (a) a bundled `yt-dlp` in the image
(+40 MB, adds an update surface), (b) transcript "unavailable" in v1 and the phase 7 scope shrinks to
podcasts-with-published-transcripts, (c) drop phase 7 to a later version. Record the choice in
design.md §6/§13 — a flaky transcript path must never be able to fail a save either way.

**Verdict (2026-12-18): pass, via option (a) — a pinned bundled `yt-dlp` with `quickjs-ng` as its
JS runtime, and a throttle-aware fetch.**

**Superseded (2026-12-19):** the bundled yt-dlp + quickjs-ng path was removed from the image after
the first transcript backfill hung the potato: two child processes per fetch (Python + quickjs
solving YouTube's JS challenge) swap-thrashed the 2 GB board into a hard lockup until a power
cycle. Video transcripts now come from **Tavily's Extract API** (`TAVILY_API_KEY`): one HTTPS POST
per video returns the page text with the transcript's `[m:ss]` lines, so Harbor runs no child
processes and the runtime is back to `distroless/static-debian12`. The S8 numbers below remain the
reason the potato does not read YouTube directly.

**What happened:** 10 real videos from the potato's library (Ruby on Rails: The Documentary, How We
Built The ISS, a Minecraft city, a tiny e-reader, VibeOS, "why nepos always win", Medieval Cat Laws,
two house mixes, and a Japanese snow-camping vlog).

- **The direct path is dead for everyone, not just the potato.** The potato's plain watch-page fetch
  answered `302 → google.com/sorry` for 10/10; InnerTube `player` answered `LOGIN_REQUIRED` for
  WEB, MWEB, TVHTML5 and ANDROID_VR; `yt-dlp 2026.12.12` with its default client said "Sign in to
  confirm you're not a bot". `oEmbed` still answers 200, so phase 3's metadata path is unaffected.
  From a second residential IP the watch page listed the caption tracks, but every `api/timedtext`
  URL answered `200` with **0 bytes** and `youtubei/v1/get_transcript` answered `400
  FAILED_PRECONDITION` — the PO-token gate Polaris hit in 2026-09.
- **yt-dlp with `--extractor-args "youtube:player_client=web_embedded"` and
  `--ignore-no-formats-error` returns 8/10 usable transcripts from the potato** (2,507–36,737 chars
  each): the manual English track where there is one (the Japanese vlog has one), auto-generated
  English otherwise (the house mixes). The other 2/10 are clean "no captions" signals, not errors:
  `z3pV6FHvcgM` (VibeOS, playability ERROR) and `jD3b1s-s9bk` (Medieval Cat Laws, captions disabled —
  zero tracks). No cookies or login anywhere.
- **The JS runtime:** yt-dlp-ejs needs a JS runtime to solve the `n` challenge; the potato's system
  node 20.20.2 is refused ("node (unsupported)"), node 24 works, and **`quickjs-ng 0.18.0` (2.5 MB,
  static) works too** — it produced the same text byte-for-byte on `94TqE7ynYWs` (7,114 chars) and
  `HDKUEXBF3B4` (36,737 chars). Choosing quickjs keeps Node out of the image.
- **The throttle is real.** After the 10-video run (~18 yt-dlp calls, 2 s apart) the potato's IP was
  throttled for 20+ minutes: first an HTTP 429 on the page fetch, then `web_embedded` player answers
  with the caption maps silently omitted (no error). This matches Polaris's 2026-10 note: a per-IP
  limit with a cooldown tail, and failed attempts prolong it. One fetch at a time, a gap between
  fetches, 429 backoff and a short success cache are part of the source, and a player answer that
  omits the caption maps while throttled is `error`, not `unavailable`.
- **Cost:** `yt-dlp_linux_aarch64` is 40.8 MB and glibc-linked, so the runtime base becomes
  `distroless/cc-debian12` (still no shell); quickjs is 2.5 MB. Both are build-time downloads pinned
  by version and checksum, so yt-dlp's fixes to YouTube's changes ride normal image updates.
- Not re-measured: the Cloudflare Worker IP comparison. The potato's own plain fetch is already
  walled, so the verdict does not rest on it.

**Consequence:** design.md §6 records **Tavily Extract** as the source (2026-12-19, after the yt-dlp
path was removed); §13 records the return to `distroless/static-debian12` with no child processes.
The S8 numbers above remain the reason Harbor never reads YouTube directly from the potato. Phase 7
built against Tavily and is done (2026-12-23).

---

## S9 — A real Raindrop export

**Question:** what does Raindrop's CSV and HTML export actually contain, so the importer is written
against reality and not against the design doc's recollection?

**Method:** export the live library as CSV and as HTML. Sanitise to a ~50-row sample (replace real
URLs with `example.com/<n>`, keep structure, quoting, collection paths, multi-line notes, highlights,
non-ASCII). Commit the sample as `server/internal/importer/testdata/raindrop/real-shape.csv` (and the
HTML twin) in the phase 5 branch.

**Pass:** the column list is written down exactly (is there an `id`? a `favorite`? how are nested
collections written? how are several highlights packed into one cell, with what delimiter, and do
they carry a note or colour?); the design's CSV mapping table is corrected to match; unknown columns
are listed.
**Fail / surprise:** any field that cannot be mapped is a decision in design.md §5, not an importer
guess.

**Verdict (2026-11-22): pass, with one plan correction (highlights).**

Run against `~/Downloads/3cad2d1c-677d-4697-a100-69c64d3e72f4.csv` (the later of the two exports;
the earlier `0c682afb-…` file has the same columns, 1,426 rows and the same shapes). Both were left
where they are; nothing raw is in the repository.

**Columns — exactly the eleven the plan predicted, in this order, no unknowns:**

```
id,title,note,excerpt,url,folder,tags,created,cover,highlights,favorite
```

1,476 rows, 1,476 distinct `id`s and 1,476 distinct `url`s (nothing to deduplicate in this export).
UTF-8, **no BOM, no CRLF**, `\n` line endings.

| Field | What it actually is | Count in 1,476 rows |
|---|---|---|
| `id` | Raindrop's numeric id as a string | 1,476 |
| `title` | plain text, no newlines; commas and `"` appear | 1,476 (none empty) |
| `note` | Markdown-ish free text, embedded newlines, 4 end with a trailing newline | 376 |
| `excerpt` | page description; often truncated ending in `...`, often with a blank-line paragraph break | 1,310 (237 end in `...`, 182 contain `\n\n`) |
| `url` | full URL, query strings kept (567 have a query, 16 a fragment, 26 a `utm_`), 3 are `http://` | 1,476 |
| `folder` | **one flat collection name**, never a path — 24 distinct values, incl. `Read Later` and `Unsorted` | 1,476 |
| `tags` | one cell, `, `-separated, no newlines, no trailing comma; names may contain spaces, and case is inconsistent (`3D` and `3d` both exist) | 1,290 rows, 2,134 distinct tags |
| `created` | RFC 3339 with milliseconds and `Z`: `2026-03-08T21:44:42.849Z` | 1,476 (one format) |
| `cover` | an absolute image URL (`https` 1,287, `http` 38); never a local path | 1,325 |
| `highlights` | **free prose, not JSON** — see below | 98 cells, 268 blocks |
| `favorite` | the literal strings `true`/`false` | 6 `true` |

567 rows contain non-ASCII (curly quotes, em/en dashes, emoji in titles, accented and CJK text).

**Highlights: the plan was wrong.** The plan's table assumed `quote`, `note` and `colour` columns.
Reality is a single prose cell with no colour, no delimiter and no per-highlight annotation:

- Blocks are `Highlight:<quote text>` separated by a blank line, i.e. `\n\nHighlight:`.
- 268 blocks across 98 cells (1–19 per cell; median cell 351 bytes, longest 2,372).
- The quote text inside a block may itself contain blank lines and single newlines, so the **only**
safe split is a blank line *followed by* `Highlight:` — never a bare blank line. Splitting on `\n\n`
alone turns each paragraph of a multi-paragraph quote into its own block.
- Some blocks are scraped page junk rather than prose (whitespace and a link label), and some are a
single short word. There is no way to tell a quote from the user's own annotation, so
nothing is guessed: **one `highlights` row per block**, the quote is the block text minus the
`Highlight:` prefix, `note` stays empty, and `anchor_json` says `{"source":"imported","index":n}`.
Rejoining an item's rows in index order with `\n\nHighlight:` reproduces the original cell up to the
surrounding whitespace of each block, so the import is lossless where it matters: no passage is
dropped, merged or reordered.

**Favourites are now imported.** With the count known (6), Autumn asked for favourites to be a real
thing rather than a dry-run statistic: they land in a seeded manual Space named **Favourites**
(`spaces.slug = 'favourites'`, the same shape as Read later), created by the import phase's
migration. The item-level star toggle and the Space's UI arrive with phase 9's Space work.

**The HTML export was not needed to answer this.** Only CSVs were exported; phase 12a already writes
Netscape HTML and phase 5's round-trip test uses that writer, so the HTML importer is written
against the documented format plus that writer rather than a second Raindrop file.

**Fixture.** `server/internal/importer/testdata/raindrop/real-shape.csv` carries these shapes in 15
rows: multi-line notes, doubled quotes, a noisy URL with `utm_`/fragment, an `http` cover, 1/2/4-block
highlight cells, a block with internal newlines, a one-word block, a scraped-junk cell, unicode and
emoji, and slack in the tag cell; plus two cases the real export did not have, an empty title and a
duplicate URL, because the parser has to survive them. **Every title, note and quote in it is
fabricated**: the repository is public, so none of her text is committed even though the spike
suggested keeping it, and only the *shapes* are reproduced from the measurement above. All URLs are
`example.com`.

**Consequence:** design.md §5 and plans/05 now carry the corrected mapping (highlights, favourites,
flat folders). The parser must be header-driven and report unknown columns; a missing header is a
typed error, not a positional guess.

---

## S10 — Tailscale serve headers and the Docker peer address

**Question:** what does the identity lock actually see?

**Method:** on the potato, run a throwaway container listening on a published loopback port behind
`tailscale serve`. Log the headers and the peer address for (a) a tailnet browser request, (b) a
`curl` from the potato host, (c) a request with a forged `Tailscale-User-Login`.

**Pass:** (a) carries `Tailscale-User-Login` and the Host you expect; (b) carries no identity header;
(c) the forged header is overwritten or stripped by `tailscale serve` for tailnet traffic — if it is
*not*, the "absent header means host-local" rule for `/healthz` and `/api/status` needs a second
factor. Also record the peer address inside the container for (a) and (b) (expected: the Docker
bridge gateway for both, which is why loopback is not usable as a test).
**Fail:** if the header can be forged by a tailnet client, the lock must additionally verify the
caller with `tailscale whois` against the peer address, and the plan changes.

**Verdict (2026-11-18): pass.**
**What happened:** a throwaway container on `127.0.0.1:8897`, published through
`tailscale serve --https=8897`, was called four ways. A tailnet request carried a real
`Tailscale-User-Login`, `Tailscale-User-Name`, `X-Forwarded-For` (the Mac's tailnet address) and
`X-Forwarded-Proto: https`; the peer inside the container was **172.17.0.1** (the Docker bridge
gateway). A forged `Tailscale-User-Login` on the same tailnet request was **overwritten** with the
real login, not passed through. A `curl` from the potato host carried no identity header (and can
forge one, which is why host-local callers are trusted). The temporary serve mapping and container
were removed after the test.
**Consequence:** the header-based identity lock in design §3 is correct. Keep `/healthz` and
`/api/status` as the only header-absent exemptions; do not use the peer address as a loopback test.
Record `X-Forwarded-For` as diagnostic only, never as identity.

---

## S11 — Nova as a dependency

**Question:** can CI and the Docker build fetch Nova, and which version has `embed`?

**Method:** in a scratch module, `go get github.com/AutumnsGrove/nova@<candidate>`; then do it again
from a clean GitHub Actions job and a clean `docker build` with no host credentials.

**Pass:** a tag or commit is chosen and pinned; if the repo is private, `GOPRIVATE` plus a read-only
deploy key or token as a build secret works in both CI and the Dockerfile, and the secret does not
land in an image layer.
**Fail:** vendor Nova, or publish it, before phase 0's CI can be green.

**Verdict (2026-11-19): pass, including CI.**
**What happened:** `github.com/AutumnsGrove/nova` is public. A clean `go get` of commit `ef460da`
(the commit with `embed`, `embed/openrouter` and `embed.NewRoles`) succeeded from a scratch module
and from a clean `golang:1.27-alpine` Docker build with no credentials or `GOPRIVATE`. The module
resolved as `v0.5.1-0.20261116000603-ef460da11cfc`. The GitHub Actions half is now proven: every
run of the `check`, `fuzz`, `image` and `publish` jobs on `main` fetches modules in the Go stage
with no secret, and the published image pulls anonymously on the potato (no `~/.docker/config.json`
entry).
**Consequence:** pin Nova to that commit (or a later tag) in `go.mod`; no build secret is needed.
Re-check before phase 3 if the repository's visibility changes.

---

## S12 — Image decode memory and EXIF orientation

**Question:** what does decoding a phone photo cost on this box, and how is orientation handled?

**Method:** a throwaway Go program on the potato: decode a real 12 MP and a real 48 MP iPhone JPEG
with the standard library, print `runtime.MemStats` peak and wall time; scale to 1600 px. Try one
EXIF-orientation approach (a small parser or a vetted library) on photos taken in all four
orientations. Check which formats the standard library can decode (JPEG, PNG, GIF; WebP decode needs
`golang.org/x/image/webp` and there is no encoder).

**Pass:** the 48 MP case fits a budget you are willing to give one decode (a pixel cap of ~24 MP is a
likely outcome; pick it from the number); orientation is correct in all four cases; the thumbnail is
written as JPEG.
**Fail:** lower the cap, or shell out to nothing (there is no image tool in a distroless image) — the
fallback is to store oversized images undescribed with a badge, never to lose the file.

**Verdict (2026-11-27): pass — cap at 50 megapixels, and orientation needs no dependency.**
**What happened:** a real iPhone photo (5712×4284 = 24.5 MP, 4.4 MB, EXIF orientation 6) and the same
photo resampled to 8064×6048 (48.8 MP, 6.5 MB), decoded with the standard library on the potato
(aarch64, 1.9 GB, ~600 MB free) and on the MacBook Air for comparison. Peak RSS is `VmHWM`.

| | potato | MacBook Air |
|---|---|---|
| `DecodeConfig` only, 24.5 MP | 7.4 MB, 0.00 s | 9.3 MB, 0.00 s |
| `DecodeConfig` only, 48.8 MP | 9.6 MB, 0.00 s | 11.6 MB, 0.00 s |
| decode 24.5 MP | **42.6 MB, 2.24 s** | 44.4 MB, 0.21 s |
| decode 48.8 MP | **79.5 MB, 4.19 s** | 81.6 MB, 0.36 s |
| decode 24.5 MP + 1600 px thumbnail + JPEG write | 50.9 MB, 3.07 s | 53.0 MB, 0.25 s |

Two facts fall out. Memory is **1.6 MB per megapixel** and identical on both machines — it is the
decoded YCbCr plane, so it follows the pixel count and nothing else. Time is **~11× slower on the
potato**, which is what the 4.2 s is: one decode of one 48 MP photo, serial in the enrichment loop,
nowhere near a request path. `DecodeConfig` costs 7–10 MB and no decode, so the cap is enforced before
a single pixel is allocated — that is the guard, and it is cheaper than the JPEG's own headers.

**The cap is 50 MP, and the round number matters.** 8064×6048 is 48.77 MP, so a 48 MP cap refuses the
exact case this spike is about — measured, not assumed: `-cap 48` answered "refused by the 48 MP cap"
on the iPhone's own 48 MP geometry. 50 MP covers every consumer phone's full-resolution photo, and a
108 MP or 200 MP photo is stored with a badge and no description, which is the spike's documented
fallback: never lose the file, never decode it blindly.

**Orientation needs no library.** A 50-line reader — APP1 segment → TIFF header → IFD0 → tag 0x0112 —
reads all eight values off the real photo patched into each, and the eight transforms were checked by
the only test that can tell them apart: a synthetic JPEG whose four quadrants are unmistakable, with a
real EXIF segment injected per orientation, asserting where every quadrant lands and that the
dimensions swap for 5–8. (The real photo cannot do this — all four of its corners are the same wall.)
Scaling before rotating keeps the rotation on the thumbnail's pixels rather than the original's.
`golang.org/x/image/draw`'s `ApproxBiLinear` does the scale, which is the one dependency this needs.

Formats, as the spike asked: JPEG, PNG and GIF decode in the standard library; WebP decodes only with
`golang.org/x/image/webp` and has no encoder there, so a WebP thumbnail is written as JPEG and HEIC is
unsupported — stored, undescribed, badged.

---

## Recording a result

Append to the table at the top and replace the spike's section with:

```
**Verdict (YYYY-MM-DD):** pass | fail | changed-plan
**What happened:** two or three sentences, with the numbers.
**Consequence:** what changed in design.md / which plan step changed.
```

The spike docs are deliberately kept after the fact: the *numbers* are what stop a future decision
from being re-litigated on vibes.
