# Phase 7 — Transcripts: video and podcasts become readable

**Status:** done — built and demoed on the potato 2026-12-20 (`r527.f910aa5`), ticked 2026-12-23: the video source is Tavily's Extract API (`TAVILY_API_KEY`, one HTTPS call, no child processes — the yt-dlp + quickjs-ng path that came before it hung the potato on 2026-12-19 and was removed the same night), the `transcripts` package, store + pipeline wiring, `harbor enrich --transcripts`, the item-page transcript panel and podcasts are live, and the backfill gave 170 of the 355 waiting videos a transcript (171 rows with the pre-flight test). See "What actually happened" for the demo. The fresh-link rate depends on Tavily's page extraction (1 of 4 fresh YouTube links; the library-wide 170/355 is the real number) · **Design refs:** [§6](../design.md#6-enrichment-pipeline) (video/podcast jobs),
[K4](../open-questions.md) · **Depends on:** phase 3 only (nothing here uses media) · **Gate:**
[S8](spikes.md#s8--video-transcript-source-from-the-potatos-ip) · **Est:** 1 evening + the spike

## Goal

A YouTube link is searchable by what is *said*, not just its title. Captions are fetched from the
potato (residential egress), stored in `transcript_text`, and fed to FTS5 and the embedding. A missing
transcript is a state, never a failure. Podcasts use a published transcript when one exists; no audio
transcription in v1.

This is the smallest phase and the most likely to be de-scoped by its own spike. That is fine — the
design is written so that "no transcript" is a normal, visible outcome rather than a broken feature.

## Scope

In: caption fetching (manual then auto-generated, language preference), VTT/SRT/JSON3 parsing into
plain text with paragraph breaks, storage + FTS + embedding, `transcript_state`, transcript display on
the video/podcast item layout, stale-transcript policy, published podcast transcripts via the feed
link.

Out: audio transcription, translation, speaker diarisation, chapter detection beyond what the page
provides, `yt-dlp` unless the spike says it is required.

## Deliverables

```
server/internal/transcripts/
  detect.go       host → provider (youtube, vimeo?, podcast feed link)
  youtube.go      id extraction (watch, youtu.be, shorts, embed), caption track discovery
  parse.go        VTT / SRT / json3 → []paragraph {start, end, text}
  podcast.go      fetch the episode page/feed, use a published transcript link if present
  testdata/       real payload shapes: manual, auto (no punctuation), multi-language, empty, malformed
web/src/routes/item/[id]/+page.svelte   transcript panel (collapsible, searchable, timestamp links)
```

## Tests first

1. **ID extraction**: `watch?v=`, `youtu.be/`, `/shorts/`, `/embed/`, with tracking params, with a
   timestamp, with a playlist — all yield the same video id. A non-video URL yields `no_transcript`
   rather than an error.
2. **Parsing**: VTT with cue ids and styling, SRT with CRLF, json3 with events and `segs`; output is
   plain text with paragraph breaks at ~30 s gaps and no duplicated rolling captions (the auto-caption
   overlap problem — assert by a fixture that repeats lines).
3. `FuzzTranscriptPayload`: arbitrary bytes never panic, never produce a 20 MB string from a 1 KB
   input, and malformed input sets `unavailable`.
4. **States**: `ok`, `unavailable` (no captions), `error` (network), and `too_large` (a 4-hour video's
   captions) all leave the item `ready` with a usable title/summary. One item, four outcomes — never a
   failed save.
5. **Search**: a phrase from a transcript finds the video; the transcript ranks below a body-text match
   by default (weight, not exclusion) — assert ordering with a fixed fixture ranking.
6. **Embedding**: transcript text is included in the embedding input, capped; changing the cap is a
   `prompt_version`-like migration, not a silent re-embed of everything.
7. **Language preference**: `en` preferred, falls back to the first available track, records which
   language was used (`transcript_lang`) so a later re-fetch can improve it.
8. **Podcast**: an episode with a transcript link uses it; one without sets `unavailable`; no audio
   download is attempted (assert on the fake HTTP client's requested URLs).

## Tasks

- [x] ~~Implement the S8 verdict: a pinned bundled `yt-dlp` + `quickjs-ng`~~ — removed 2026-12-19.
      Video transcripts come from Tavily's Extract API: one POST to `/extract` with the watch URL,
      parse the stamped lines after the `Transcript` heading. Key `TAVILY_API_KEY`; runtime back to
      `distroless/static-debian12` (design §6, §13). No cookies, no login, no child process, no Node.
- [x] **Re-enrich every `prompt_version='oembed.v1'` row** (done 2026-12-20: 355 waiting → 170 `ok`, 184 `unavailable`, 1 `error` due on the next `--transcripts`): those are the videos phase 3 could only
      file from public metadata — **359** on the potato at the first drain, not the 371 that were
      walled. Of the other 12, 11 were videos whose oEmbed refused or 404'd and one was a broken
      affiliate redirect; none of them got an `oembed.v1` row then. Issue #79 has since filed five of
      the 11 refused ones `ready` from the page's title, under the same `oembed.v1` marker — they
      play in a browser, so they are rows this task re-enriches too, 364 once #79 has run — leaving
      six genuinely gone. The transcript is what they are missing, and a `harbor enrich` after this
      phase is what fills them — the fallback wrote no summary and no tags on purpose.
- [x] `transcripts` behind an interface, with a fake that serves the fixtures, so the pipeline tests are
      offline. (`enrich.TranscriptSource`.)
- [x] The transcript columns (`transcript_text`, `transcript_state`, `transcript_lang`,
      `transcript_fetched_at`) already exist from `0001` (design §7), so no migration is needed;
      `transcript_state` takes `ok|unavailable|error|too_large`.
- [x] Language preference config (`HARBOR_TRANSCRIPT_LANG=en`, comma list).
- [x] Throttle as design §6 says: one transcript fetch at a time process-wide, a minimum gap between
      fetches, 429 backoff, a short success cache. A page with a Transcript heading but no stamped
      lines is `unavailable`; a per-URL failure, a network error or an exhausted backoff is `error`.
      Podcast fetches use a per-host delay.
- [x] Cap stored transcript size and truncate rather than refusing (500,000 runes; an extracted page
      over 4 MB is `too_large` — recorded in the build-time decisions below).
- [x] Item layout: transcript panel, collapsible, with a "find in transcript" box that highlights
      matches, and timestamps linking to `?t=`. Empty state explains what's missing in one line.
- [x] Re-fetch policy: `transcript_state='ok'` is not re-fetched on re-save unless older than 30 days;
      `unavailable` is retried at most once a month (auto-captions appear later on some videos).
- [x] Update design.md §6 with the chosen source, the cap, and the retry policy.

## Exit criteria

Automated: parser + fuzz + state tests green; the fake-pipeline test proves all four outcomes keep the
item `ready`.

Demo:

1. Save five YouTube links, including one with no captions and one in a non-English language → four
   transcripts, one `unavailable` badge, all five items usable.
2. Search a distinctive phrase spoken 20 minutes into a video → the item is found with a snippet.
3. Open the transcript panel, click a timestamp → the video opens at that point (or, if embedding is
   out of scope, the YouTube link with `?t=` opens).
4. Save a podcast episode with a published transcript → text present; one without → `unavailable` and
   nothing downloaded.
5. Re-save the same video → no second caption fetch (assert in the log).
6. Record the real fetch success rate over the 10-video spike set and put the number in the S8 verdict.

## What actually happened (2026-12-19 – 2026-12-20)

**The source changed mid-phase.** The S8 recipe (bundled yt-dlp + quickjs-ng) was built, deployed and
started on its first backfill on 2026-12-19 — and took the potato, and the homelab with it, offline:
two child processes per video (PyInstaller unpacking into tmpfs, quickjs solving YouTube's challenge)
swap-thrashed the 2 GB board into a hard lockup until a power cycle. That path was removed the same
night (#168); video transcripts now come from **Tavily's Extract API** (`TAVILY_API_KEY`, one HTTPS
call per video, free tier 1,000 requests/month), and the runtime is back to
`distroless/static-debian12` with no child processes.

**Backfill on the real library (2026-12-20, `r527.f910aa5`):**

- `harbor enrich --transcripts --dry-run` → **355 videos** waiting (the `oembed.v1` rows phase 3 filed
  from public metadata).
- First a batch of 20 (approved as a batch): drained in under 2 minutes — 7 `ok`, 12 `unavailable`,
  box at load 0.5 with ~800 MB free. Then the remaining 348 (approved): drained in about 28 minutes
  at ~15–20 a minute.
- Final, of the 355: **170 became `ok`** and got a full model pass (summary, tags, embedding);
  **184 are `unavailable`** — 72 of them had a readable page and were summarised from the page itself,
  112 stayed `oembed.v1` rows with no text to summarise; **1 is `error`** (`deep house therapy`,
  due for a transcript retry on the next `harbor enrich --transcripts`). One video
  (`How We Built The ISS`) came back `error` — the write call returned no summary — and the queue
  retried it at 18:21Z and filed it `ready` from its page (its transcript is `unavailable`, so it is
  in the 72). With the one `ok` the pre-flight Tavily test had already written (Mac Miller — not part
  of the 355, it was already `tag.v1`), **171 rows now carry a transcript**.
- Model cost of the whole backfill: write +237 calls / +$0.094, classify +237 / +$0.009, embed +234 /
  +$0.0006; month-to-date $0.14. Tavily: ~360 of the 1,000 free monthly requests.

**Demo, on the real library:**

1. **Fresh saves.** A podcast with a published SRT transcript (`podpage.com/podcasting-20/cridle-tickle/`)
   → `ok`, 68,611 chars, timed paragraphs, summary and tags from it; a podcast without one
   (`dwarkesh.com/p/rsiobjections`) → `unavailable`. A fresh YouTube video whose page Tavily extracts
   with its transcript (`youtube.com/watch?v=kCc8FmEb1nY`) → `ok`, 108,989 chars, `lang=en`; three
   other fresh YouTube links (3Blue1Brown's neural-network video, the Rick Astley video, the
   event-loop talk) → `unavailable` ("no stamped transcript in the extracted page"). So whether a
   fresh YouTube link gets a transcript depends on Tavily's extraction of that page; the library-wide
   **170/355 (~48%)** is the real rate. This half of criterion 1 is therefore only partly met on
   fresh links.
2. **Search.** "how many Stanley Cups did he win" (spoken ~90k chars into *Deep Dive into LLMs like
   ChatGPT*) finds that item with a transcript snippet. Transcript matches rank below a body-text
   match (bm25 weight 0.1 on `transcript_text`, plans/07 test 5).
3. **Panel.** Opened the item page in a real browser (Playwright against the potato) for "Building a
   COZY CABIN IN THE WOODS": 19 timestamp links (first `?t=8s`), and the find box marks 32 hits for
   "cabin".
4. **Podcast.** Covered in 1.
5. **Re-save.** Re-saving the cozy-cabin URL merged (`merged: true`), left the row `ready`, did not
   change `transcript_fetched_at`, and the log shows no transcript fetch afterwards.
6. **S8's numbers** stand in the spike record; the Tavily rate on the real library is the 170/355 above (171 rows in total with the pre-flight test).

The fresh demo saves were removed afterwards (soft-deleted; they sit in Recently deleted until the
30-day purge). Left open: the 112 `unavailable` `oembed.v1` rows (no text from Tavily or the page, so
nothing to summarise); `transcript_lang` is empty for a podcast unless its feed transcript tag carries
a language attribute (the demo feed's did not).

## Risks

- **The transcript source is a third party's page reader.** Tavily's Extract output can change; a
  page with a Transcript heading but no stamped lines (YouTube's "Follow along" chrome) is
  `unavailable`, a per-URL failure, a throttle (429) or a network error is `error`, retried later.
  The feature must degrade to "no transcript" and never fail the item. Keep one fetch to one HTTPS
  call with a timeout and a byte cap — the yt-dlp/quickjs child processes that came before it took
  the potato down on 2026-12-19 (OOM / swap thrash, hard lockup until a power cycle).
- **Auto-captions have no punctuation and rolling duplicates.** Parsing must dedupe overlaps or the
  transcript is unreadable and the embedding is noisy; the fixture set covers it.
- **Billing by transcript length.** A 4-hour video is a lot of embedding tokens; the cap is the guard.
- **Do not fetch from the Worker.** That was settled for a reason (datacenter IPs get blocked); the
  spike measures it. If someone later "simplifies" by moving it, the spike numbers are the argument
  against it.
- **Language detection is unreliable.** Store what was used rather than inferring; a wrong-language
  transcript is worse than `unavailable`, so only accept a track whose language matches the preference
  or the video's declared language.

## Build-time decisions

- Caption source: **Tavily Extract API** since 2026-12-19 (`TAVILY_API_KEY`), replacing the S8
  verdict's bundled yt-dlp + quickjs-ng after that path hung the potato during a backfill.
- Caps (2026-12-18, `server/internal/transcripts`; source changed 2026-12-19): a parsed transcript
  is trimmed to **500,000 runes** and kept `ok` (no `transcript_truncated` column is added); an
  extracted page over **4 MB** is `too_large` before parsing. A page with a Transcript heading but
  no stamped lines is `unavailable`; a per-URL failure, a missing `TAVILY_API_KEY`, a non-2xx
  answer, an unparseable body or an exhausted 429 backoff is `error`. One fetch at a time
  process-wide, 2 s minimum gap, 429 backoffs of 8 s and 20 s, 1 h success cache.
- The transcript is the text the model pass reads for a video (classify, summary/tags and the
  embedding) when it is `ok`; the existing caps apply (8,000 chars to the write call, 2,000 to the
  embedding). It never fills `content_text`: it lives in `transcript_text`, which is indexed.
- Podcast transcripts (2026-12-19, `transcripts.FetchPodcast`): episode page → its alternate feed link
  → the feed item whose `<link>` or `<enclosure url>` matches the episode → that item's Podcasting 2.0
  `<podcast:transcript url type>`. VTT/SRT/json3/text are parsed (timed paragraphs for the first
  three); no audio or enclosure is ever fetched; no transcript in the feed is `unavailable`. The
  pipeline asks once the page is classified `podcast`, after the page read, and the transcript becomes
  the summary and embedding text without replacing `content_text`.
- Re-fetch policy (2026-12-18, `enrich.applyTranscript`): an `ok`, `unavailable` or `too_large`
  outcome is reused for 30 days; `error` is retried on the next pass. A refetch that does not come
  back `ok` never replaces a stored transcript. A video with an ok transcript skips the page fetch.
