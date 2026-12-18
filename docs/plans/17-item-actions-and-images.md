# Phase 17 — Actions and pictures: fetch again, summarize again, and add an image

**Status:** in progress — built and tested locally 2026-12-18; the potato deploy and exit demo are pending ·
**Design refs:** [§6](../design.md#6-enrichment-pipeline), [§7](../design.md#7-data-model-sketch--open-in-details),
[§9](../design.md#9-ui-sveltekit-embedded), [§11](../design.md#11-operations) ·
**Depends on:** phase 16 (sticky hand edits), the phase 6 media store and thumbnail groundwork ·
**Gate:** none · **Est:** a weekend

## Goal

A row is not always complete after its first pass: a page answered 503 once, a picture was lost on a
re-read (issue [#154](https://github.com/AutumnsGrove/Harbor/issues/154)), a note has no picture, or
the person wants to drop a screenshot or photo into the library. This phase gives the item page two
explicit force actions — **Fetch page again** and **Summarize again** — and lets a picture be added
from the composer (as an image item, or joining a link) or attached to an existing item's gallery,
without undo­ing hand edits.

## Scope

In:

1. **Fetch again.** `POST /api/items/{id}/fetch` queues any live item (ready, failed, walled or dead)
   for a full re-read: fetch, extract, model and embedding. It clears the wall/dead/no-text markers
   and the failure budget, and leaves queued/enriching work alone. Hand-edited fields keep their
   `edited_fields` protection. Local image items (`image.v1`, no page yet) refuse both force
   actions with 422, and the pipeline itself never overwrites their marker.
2. **Summarize again.** `POST /api/items/{id}/summarize` re-runs the model over the text already
   stored on the row when there is any (no network fetch); with no stored text it fetches first. It
   also clears the markers so a failed row can be fixed in place.
3. **Covers stick (#154).** A re-read whose page carries no `og:image` keeps the previous `og_json`
   image/cover, so a Raindrop import's cover is not erased by the first successful retry.
4. **Add images.** The composer accepts up to 10 PNG/JPEG/GIF/WebP images (25 MB each, 50 MP cap):
   - `POST /api/items/upload` (multipart): without a URL it creates a ready `image` item titled from
     the first filename (`prompt_version='image.v1'`, `kind_source='manual'`); with a URL it creates
     or merges that link and attaches the images.
   - `POST /api/items/{id}/media` (multipart): adds images to an existing item's gallery. If the item
     has no cover, the first image becomes its custom cover (`cover_key='media:<sha>'`).
   - `GET /api/media/<sha>` serves the original with Range and immutable caching; `/thumb` serves a
     ≤1600 px JPEG. Item detail carries `media[]`; `GET /api/items/{id}/cover` serves media-ref
     covers.
5. **UI.** The composer gets **Add images**; the item page gets a **Pictures** gallery with **Add
   images**, and **Fetch page again** / **Summarize again** in a **Read again** group. The force
   buttons show status while the queue runs and refresh the item when it settles.

Out: vision/OCR description or tags for uploaded images (phase 6), mirroring locally uploaded media
to R2 (phase 6 owns the mirror loop), HEIC/AVIF/SVG (415 with the allowed formats named), removing an
individual gallery image from the UI, and archive/backup changes beyond the media directory export
already copies.

## Design

- **One queue, one column.** Migration `0008_item_actions` adds `items.queue_mode TEXT NOT NULL DEFAULT ''`
  (`fetch` or `summarize`). It is set by `ForceItem`, read by the enrichment loop, and cleared when the
  pass ends (success, failure, unreadable) and by every ordinary requeue path (link edit, retry,
  bulk refresh, relative-cover/unenriched/failed queues) so a stale mode can never outlive a new link.
- **Fetch vs summarize.** Fetch always calls the network. Summarize rebuilds an `extract.Result` from
  `content_text`/`content_md`/`og_json`/`details_json`; if there is no stored text it falls back to
  the normal fetch. Both then run classify, write and embed through the same pipeline.
- **Covers.** `preserveCoverJSON` copies the old `image` or `cover` into fresh metadata when the new
  page has neither; a page's new image always replaces the old one.
- **Image storage.** Originals live in the existing content-addressed `data/media/<sha[:2]>/<sha>`
  store (hash while streaming, temp → fsync → rename); thumbnails are derived beside them and can be
  regenerated. The DB gains no new table: the existing `media` rows carry filename, type, dimensions,
  sha and local path; the item's custom cover points at `media:<sha>`.
- **Image items are not notes.** A local image item is `kind='image'`, `state='ready'` and
  `prompt_version='image.v1'`, so `harbor enrich` does not file it as a note; the vision pass from
  phase 6 can pick these rows up later.
- **Limits.** 10 images per request, 25 MB per blob (streamed cap), 50 MP decode ceiling, and only
  formats Go can decode to a thumbnail (PNG, JPEG, GIF, WebP). A refused upload removes only a blob
  it created; a failed page or model call never deletes stored images.

## Tests first

- Store: `ForceItem` queues ready/failed/walled/dead rows with the right mode, clears markers and
  resets attempts; leaves queued work alone; refuses deleted/missing rows; the queue mode is cleared
  when work ends.
- Store: `preserveCoverJSON` keeps an old cover/image when the new metadata has neither and lets a
  new image win; `ApplyEnrichment` keeps an imported cover.
- Enrich: Summarize reuses stored text without fetching, fetches when text is missing, Fetch always
  fetches, and a re-read with no page image keeps the imported cover.
- HTTP: force endpoints queue and report 404/405/409; upload creates an image item with media,
  thumbnail and cover; attach dedupes and joins a gallery; cover serves a media ref; non-images are
  415, oversize is 413, no-image is 400; media serves original, Range, immutable headers and thumb.
- Web: phones/desktop have the composer **Add images** (image upload), the item page **Add images**
  gallery and the two force buttons (polling to the refreshed row); the existing edit/band tests stay
  green.

## Build-time decisions (2026-12-18)

- `queue_mode` in `items` (migration 0008) instead of overloading `priority` or a new queue table.
- Summarize prefers stored text; it is allowed to fetch when there is none (the user confirmed both
  buttons are for incomplete/failed data).
- Local image items are `ready` with `prompt_version='image.v1'`; no vision call yet.
- Media refs use the existing cover store namespace as `media:<sha>`; originals and thumbnails are
  served from `/api/media/` with `private, immutable` caching; PNG/JPEG/GIF/WebP only for now.
- A first picture on a cover-less item becomes its cover; later pictures are gallery attachments.

## Exit criteria

Automated: all store/enrich/http/web tests above green; `make check` green.

Demo on the potato after deploy:

1. On a failed or walled item press **Fetch page again**; it becomes ready with a summary and tags
   while any hand-edited title/date/summary stay untouched.
2. Press **Summarize again** on a ready item; the summary rewrites (no page fetch when text is
   stored) and an imported cover survives a re-read of a page with no `og:image` (#154).
3. Save a screenshot from the composer: an `image` item appears with its thumbnail, opens with the
   picture in the gallery, and `/api/media/<sha>` serves the original.
4. Attach a second image to an existing item; the gallery shows both and the card keeps its cover.
5. Open a phone-size viewport: the composer and item page controls sit within the layout, and the
   pictures are legible.

## Risks

- **Image uploads are not backed up to R2 yet.** They live on the potato until phase 6's mirror loop;
  `harbor backup` still snapshots the DB rows, and `export --include-media` copies the directory.
- **Row bytes grow.** Summarize again re-reads stored text and can spend a model call per tap; the
  UI disables the buttons while the row is queued/enriching and polls for the answer.
- **Gallery rows are idempotent per item+sha.** Attaching the same bytes twice is one row, not a
  duplicate; removing gallery items is deliberately not in this phase.
