# Phase 7 — Transcripts: video and podcasts become readable

**Status:** ◐ built, not yet demoed — S8 passed 2026-12-18 (yt-dlp + quickjs-ng, 8/10 usable from the potato); the `transcripts` package, store + pipeline wiring, the image tools, `harbor enrich --transcripts`, the item-page transcript panel and podcasts have landed on main. The exit demo on the potato is outstanding · **Design refs:** [§6](../design.md#6-enrichment-pipeline) (video/podcast jobs),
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

- [ ] Implement the S8 verdict: a pinned bundled `yt-dlp` (`youtube:player_client=web_embedded`,
      `--ignore-no-formats-error`) with `quickjs-ng` as its JS runtime for the `n` challenge — both
      downloaded by pinned version + checksum in the image build, runtime base
      `distroless/cc-debian12` (design §6, §13; [spikes.md](spikes.md#s8--video-transcript-source-from-the-potatos-ip)).
      No cookies, no login, no Node.
- [ ] **Re-enrich every `prompt_version='oembed.v1'` row**: those are the videos phase 3 could only
      file from public metadata — **359** on the potato at the first drain, not the 371 that were
      walled. Of the other 12, 11 were videos whose oEmbed refused or 404'd and one was a broken
      affiliate redirect; none of them got an `oembed.v1` row then. Issue #79 has since filed five of
      the 11 refused ones `ready` from the page's title, under the same `oembed.v1` marker — they
      play in a browser, so they are rows this task re-enriches too, 364 once #79 has run — leaving
      six genuinely gone. The transcript is what they are missing, and a `harbor enrich` after this
      phase is what fills them — the fallback wrote no summary and no tags on purpose.
- [ ] `transcripts` behind an interface, with a fake that serves the fixtures, so the pipeline tests are
      offline.
- [ ] The transcript columns (`transcript_text`, `transcript_state`, `transcript_lang`,
      `transcript_fetched_at`) already exist from `0001` (design §7), so no migration is needed;
      `transcript_state` takes `ok|unavailable|error|too_large`.
- [ ] Language preference config (`HARBOR_TRANSCRIPT_LANG=en`, comma list).
- [ ] Throttle as design §6 says: one transcript fetch at a time process-wide, a minimum gap between
      fetches, 429 backoff, a short success cache — the per-IP limit outlives the burst. A player
      answer whose caption maps are silently missing while throttled is `error`, never `unavailable`.
      Podcast fetches use a per-host delay.
- [ ] Cap stored transcript size and truncate rather than refusing (see build-time decisions;
      `0001` has no `transcript_truncated` column, so either a migration adds one or the cap is
      recorded in prose).
- [ ] Item layout: transcript panel, collapsible, with a "find in transcript" box that highlights
      matches, and timestamps linking to `?t=`. Empty state explains what's missing in one line.
- [ ] Re-fetch policy: `transcript_state='ok'` is not re-fetched on re-save unless older than 30 days;
      `unavailable` is retried at most once a month (auto-captions appear later on some videos).
- [ ] Update design.md §6 with the chosen source, the cap, and the retry policy.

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

## Risks

- **The caption endpoint is not a stable API.** It will break. yt-dlp is the bundled source, so the
  fix for a YouTube change is a yt-dlp version bump in the Dockerfile (a normal image update). The
  ladder: a clean terminal answer — no caption tracks, captions disabled, the video removed or
  embedding disabled (S8's `z3pV6FHvcgM` and `jD3b1s-s9bk` cases) — is `unavailable`; a parse
  failure is `unavailable`; a missing binary, a throttle (429) or an empty answer when tracks were
  advertised is `error`, retried later; only an unexpected non-zero yt-dlp exit that is not one of
  the terminal signals stays `error`. The feature must degrade to "no transcript" without a code
  change overnight, and never fail the item.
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

- Caption source: **decided by S8** — bundled yt-dlp + quickjs-ng (design §6/§13).
- Caps (2026-12-18, `server/internal/transcripts`): a parsed transcript is trimmed to **500,000
  runes** and kept `ok` (no `transcript_truncated` column is added); a raw caption payload over
  **4 MB** is `too_large` before parsing. A clean "no tracks / captions disabled / video gone"
  answer is `unavailable`; an advertised track that comes back empty, a missing binary or an
  exhausted 429 backoff is `error`; an unparseable payload is `unavailable`. One fetch at a time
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
