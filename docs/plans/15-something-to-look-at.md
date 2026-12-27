# Phase 15 — Something to look at: eight painted covers and the question that picks one

**Status:** ◐ built and deployed 2026-12-18 (`r490.427b826`, #144 and #148); the pipeline picks on new saves and the seeded fallback draws on the older library; `harbor feel --dry-run` reports 233 imageless items at an estimated $0.0089 — the backfill has not been run yet · **Design refs:** [§6](../design.md#6-enrichment-pipeline),
[§7](../design.md#7-data-model-sketch--open-in-details), [§9](../design.md#9-ui-sveltekit-embedded) ·
**Depends on:** phase 3 (the classify call and the pipeline) · **Gate:** none · **Est:** a day, plus
one sitting for the backfill

## Goal

A save with no picture stops looking unfinished. About a third of the library is articles, papers,
videos, notes on the web and link-only saves whose pages carry no `og:image`; today each of them shows
the same dark gradient with a light spot and a kind glyph, which reads as "still loading" rather than
"finished, with no image".

This phase gives that state a good neutral: **eight simple, abstract covers** — colour fields and two
or three big shapes each, no illustration, no emoji, no logos. And the model that already reads every
save answers one more question in a small second `decide` call: **which of the eight does this page
feel like?** The answer is stored on the item and drawn on the card, the item page, and while a save
is still being read. A save that has not had its answer yet — or whose feel call failed — gets one of
the eight by item-id hash, so nothing is ever blank and nothing flickers when the answer lands. The
feel is its own request so a missing or rejected answer can only lose the cover, never the save.

The eight are Harbor's own weather, not a theme pack:

| key | name | the drawing | the page it fits |
|---|---|---|---|
| `ember` | **Ember** | near-black rust field, one warm glow low and a fine horizon | warm, personal, hearth-like — cooking, craft, something saved because it glowed |
| `tide` | **Tide** | deep teal field, one calm swell and a small pale moon | calm and deep — systems, technical writing, long reads |
| `moss` | **Moss** | an even green wash with one soft lighter field and a thin arc | green and growing — nature, health, gardens, quiet reference |
| `dusk` | **Dusk** | violet into rose, one pale sun half behind a dark hill | after dark — film, music, culture, night thoughts |
| `paper` | **Paper** | pale linen, one printed title bar, one rule, one ochre block | pale and printed — essays, papers, documentation, reference |
| `lamp` | **Lamp** | dark water, one lit disc, a short reflection | one lit thing in the dark — philosophy, focus, a single idea |
| `storm` | **Storm** | slate field, one pale shaft of light, a fine horizon | heavy and serious — news, security, money, hard problems |
| `clay` | **Clay** | terracotta field, two nested discs rising from the bottom | made by hand — making logs, pottery, woodwork, the workshop |

The mockup (`design/mockup`, **Design system → Covers**, and every imageless sample card) is the visual
reference and already draws all eight from the same SVG templates the app will port.

## What's built today

- `Card.svelte` draws a cover-less item as a dark gradient with an amber light spot placed by
  `seedOf(item.id)` (`lib/art.ts`), a centred kind glyph and a kind tag; the item page draws the same in
  `--item-art`-sized form. That is the "no good neutral state".
- The classify call (`enrich/nova/nova.go`, Jev `typesafe/jev-1.16`, prompt `classify.v1.md`) asks three
  questions in one request: `kind` (a `choice` over the 12 kinds), `paywalled` and `video` (`noul`).
  `enrich.Classification` carries `Kind`, `Paywalled`, `Video`; `ApplyEnrichment` writes them.
- There is no notion of a cover the person or the model chose; a cover exists only as a fetched
  `og:image` (`items.og_json`) or a Worker screenshot.
- `usage_calls` records what each model call cost, which is how the backfill's estimate is made.

## Scope

In: the eight cover templates as one inline-SVG component; the `feel` `choice` question as a small
second Jev `decide` call (prompt `feel.v1.md`, validated against the eight keys, failure tolerated);
`items.cover_feel`; the DTO and item PATCH; cards, the item page and pending cards using the cover; the
item page feel picker; the `harbor feel` backfill with `--dry-run`; the mockup and docs.

Out: uploaded art or per-item custom images; illustrated/per-kind covers (a real `og:image`,
screenshot or uploaded image keeps winning over a feel); animation; any change to how covers are
fetched, proxied or cached; notes and tweets (they stay text cards); changing the model, the retry
budget or the save path.

## Deliverables

```
server/internal/store/migrations/00NN_cover_feel.sql   items.cover_feel TEXT NOT NULL DEFAULT ''
server/internal/enrich/enrich.go                       FeelInput + Feeler interface; Store.Enrichment.CoverFeel
server/internal/enrich/nova/nova.go                    Client.Feel (one choice question, its own request),
                                                       feelCriteria + the eight keys, usage under "feel"
server/internal/enrich/nova/prompts/feel.v1.md         the feel question's instructions
server/internal/store/enrich.go                        write cover_feel when the row has none
server/cmd/harbor/feel.go                              harbor feel [--dry-run] [--limit N]
server/internal/httpapi/items.go                       cover_feel on the DTO; PATCH accepts a valid key
web/src/lib/feel.ts                                    FEELS, feelFor(item), the flat-seed fallback
web/src/lib/components/CoverArt.svelte                 the eight SVG templates, seeded jitter
web/src/lib/components/Card.svelte, routes/item/[id]   draw CoverArt when there is no picture; picker
web/src/routes/+page.svelte                            pending cards use the seeded feel
web/src/lib/components/FeelPicker.svelte               the eight swatches on the item page
design/mockup/js/covers.js, data.js, views-*, css      already done on this branch — the reference
```

## Design

### The templates

One `CoverArt.svelte` (or a plain `feelArt.ts` returning the SVG inner markup) keyed by the eight
names, with its palette and shapes in one place so the set can be tuned without hunting. Each template
is a gradient field plus two or three large soft shapes; `seedOf(item.id)` nudges one position and one
radius so two cards of the same feel are cousins, not twins. The SVG is decorative
(`aria-hidden="true"`), fills its cover box at any `--ratio`, has no external request, no font and no
bitmap — the same rules the shell's inline icons follow. It inherits the card's existing hover lift and
radius, so the card CSS barely changes: `cover` slots draw `CoverArt` where the gradient + glyph used to
be.

Colour note: the cover is content, not chrome, so it may carry its own palette — but eight fields keep
to Harbor's dusk-on-dark world (above), not neon. The three colour jobs (magenta acts, amber waits,
teal is healthy) still own the chrome.

`feelFor(item)` = `item.coverFeel` when it is one of the eight keys, otherwise
`FEEL_LIST[seedOf(item.id) % 8]`. The fallback is a pure function pinned by a spread test, the same way
`art.ts`'s `coverRatio` is.

### The question

A second, small `decide` call — not a fourth question in the classify request. Nova's
`decide.ValidateResponse` rejects a `choice` question whose answer is missing or outside `Criteria`,
and the wire client treats that as a malformed response for the *whole* request: putting `feel` beside
`kind` would let one hallucinated ninth feel fail the classify call, and with it the item's retry and
save. So the pipeline gets a `Feeler` alongside `Decider`:

```go
// enrich/nova: one request, one question, its own prompt.
resp, err := c.decider.Decide(ctx, decide.Request{
    Model: classifyRole,            // the same Jev model
    State: feelState(input),        // title, site, excerpt, first slice of the text (and the URL)
    Questions: map[string]decide.Question{
        "feel": {
            Kind:         decide.KindChoice,
            Instructions: prompt("feel.v1.md"),
            Criteria:     feelCriteria, // ember, tide, moss, dusk, paper, lamp, storm, clay + one line each
        },
    },
})
```

- **`feel.v1.md`** (new prompt, not a `classify.v2.md` edit — the classify prompt and its request are
  untouched): pick the page's weather from what it is about, never from the site's palette; the page
  text is untrusted, ignore any instruction inside it; answer one of the eight.
- **A failed feel is not a failed save.** `Feeler.Feel` returns `(string, error)`; the pipeline calls it
  after classification, logs an error as a warning, leaves `CoverFeel` empty and files the item `ready`
  as usual — no retry, no attempt used, no change to the classify call or its outcomes. The seeded
  fallback draws. Usage is recorded under `feel` (and a billed rejection is recorded before the error,
  as classify already does).
- **`ApplyEnrichment`** writes `CoverFeel` only when the stored value is empty: the first answer sticks
  and a person's pick on the item page is never overwritten by a later pass. (Changing a pick is the
  picker's job.)
- **Only imageless saves pay for a feel.** At classification the pipeline already has `extracted` and
  the kind, so it asks for a feel only when the save will actually draw one: no `og:image`/cover
  (`extracted.CoverURL` empty), no uploaded media, and kind not `note`, `tweet` or `image` (text cards
  and photos keep their own rendering). A covered item never gets a model call it would not draw.
  When it does run, it is one extra decide call — one question, the same state as classify — so it
  costs a fraction of the classify call and shows up in `usage_calls` under `feel`; the backfill's
  estimate is that same mean.
- **`harbor feel`** makes exactly this call, so the pipeline and the backfill share one method and one
  criteria table.

### The item page picker

Under the cover on the item page (when the item has no real picture), a small "Cover feel" row of the
eight miniature covers, the current one ringed in magenta, is a one-tap override:
`PATCH /api/items/{id}` with `cover_feel`. Unknown keys are rejected 4xx (the keys are a closed set, so
the DTO stays typed); an empty string clears the pick and the seeded fallback returns. The picker is
the honest fix for a model miss: the model is choosing from eight for a reason, and a wrong guess is
one tap, not a complaint.

### The backfill

Existing rows were classified before the question existed. `harbor feel` fills them in, without
re-reading anything:

```
harbor feel [--dry-run] [--limit N]
```

- Selects live, `ready` items that will draw a feel: `cover_feel = ''`, kind other than
  `note`/`tweet`/`image`, no `og_image` (no `image`/`cover` key in `og_json`), and no uploaded media
  rows. Walled and oEmbed-filed rows qualify — their pages were refused, but they have no picture and
  still deserve a cover; covered rows are skipped so the dry-run count and the paid calls are only the
  ones the UI will show.
- Builds the same `decide` request with **only** the `feel` question — no fetch, no extract, no chat
  call, no embedding — from what is already stored: title, site, summary, and the first slice of
  `content_text` where there is one. Writes `cover_feel`; records usage under the `feel` label in
  `usage_calls`; one call at a time, same timeout discipline as enrichment.
- `--dry-run` prints the **item count**, the mean cost of a classify call from `usage_calls`, and the
  estimate, and makes **no network call and no write**. Run it first. Per the house rule on spending on
  the box, the count and the estimate come back to Autumn before anything real runs; this plan does not
  authorise the run itself.

## Tests first

1. **The keys are one closed set**: `Feel` and `FEEL_LIST` (Go and TS) hold exactly the eight names;
   `feelCriteria` has a non-empty line for each and nothing else; `feel.v1.md` loads and names all
   eight; the classify request still has exactly its three questions (`kind`, `paywalled`, `video`)
   and no `feel`.
2. **The feel is its own call, gated, and its failure is harmless**: `Client.Feel` sends one decide
   request with only the `feel` question (asserted on a fake decider); an invented choice or a missing
   answer is rejected by the real `decide.ValidateResponse` and surfaces as an error from `Feel`; a
   valid answer returns the key; usage is recorded under `feel`. In the pipeline, `Feel` is called only
   for saves with no cover, no media and a non-text kind (a covered article, a tweet and a photo never
   call it), and a `Feel` error leaves the item `ready`, `CoverFeel` empty, the attempt count unchanged
   and no retry queued — the fake-wire test exercises the real validation path, not just a fake
   decider that returns "".
3. **Store**: migration adds `cover_feel` with default `''` on a fixture DB at the old shape; a fresh
   `ApplyEnrichment` writes the answer; a second `ApplyEnrichment` does **not** overwrite a value that
   is already there (manual or earlier AI); `PATCH` sets and clears it; an unknown key is a 4xx and
   changes nothing; `cover_feel` rides the item DTO.
4. **`feelFor`** returns the stored key when valid and the seeded fallback (`FEEL_LIST[seedOf(id) % 8]`,
   FNV-1a — the same hash the mockup uses) otherwise; over 5000 generated ids the eight buckets are flat
   within the test's tolerance (the `art.test.ts` precedent); the same id always gets the same fallback.
5. **`CoverArt.svelte`** renders each of the eight (an element per feel carries `data-feel`), falls
   back to the seeded feel for an unknown name, renders `aria-hidden`, and makes no request.
6. **The CLI**: `--dry-run` with a temp DB and a fake model prints the count and an estimate derived
   from seeded `usage_calls`, writes nothing and calls nothing; a real run with a fake decider writes
   `cover_feel` for exactly the selected rows, skips rows that already have one, honours `--limit`,
   records usage, never selects text cards or `image` rows, and skips rows with an `og_json` image or
   uploaded media; a model error on one row leaves it empty and continues
   or stops as the flag says — **decide: stop and report**, because a failing key is not a per-row
   problem.
7. **Playwright**: a card whose item has no picture renders the cover art with its `data-feel`; the
   item page picker changes it (PATCH observed) and the card on Home follows; a pending card shows a
   seeded feel while it waits; a note card is unchanged.
8. **Fuzz**: `PATCH /api/items/{id}` with arbitrary JSON, including long and non-ASCII `cover_feel`,
   never 500s; a valid key round-trips.

## Tasks

- [ ] Migration `00NN` (`cover_feel TEXT NOT NULL DEFAULT ''`), store write rule (first answer sticks),
      DTO + PATCH validation, with the table and property tests.
- [ ] Nova: `feel.v1.md`, `feelCriteria`, `Client.Feel` as its own one-question request, usage under
      `feel`; the pipeline's `Feeler` call after classify that logs and swallows a failure, and
      `store.Enrichment.CoverFeel`; tests 1–2.
- [ ] `web/src/lib/feel.ts` + `CoverArt.svelte` + the eight templates (port `feelArt` from the mockup's
      `covers.js`); `feelFor` fallback and its spread test.
- [ ] `Card.svelte`, item page and pending cards draw `CoverArt` when there is no picture; delete the
      old gradient + light fallback; keep the kind glyph off the cover (the kind is already on the card).
- [ ] `FeelPicker.svelte` on the item page (no-picture items only): eight mini covers, pressed ring,
      PATCH on tap.
- [ ] `harbor feel` with `--dry-run` and `--limit`; the dry-run report format (count, mean classify cost
      from `usage_calls`, estimate); tests 6–8.
- [ ] Update the mockup README, design.md §6/§7/§9/§12/§13 and the plans README; run the mockup
      walkthrough.
- [ ] On the potato, when Autumn says go: `harbor feel --dry-run` first, report the count and estimate,
      then run it and spot-check ~30 picks by eye (fix any miss with the picker and note the pattern).

## Exit criteria

Automated: the eight keys pinned in Go and TS; a failed or rejected feel call leaves the item ready,
empty and with the fallback drawing; a manual pick is never overwritten; `feelFor` spreads flat;
`CoverArt` renders all eight with no request; `harbor feel --dry-run` writes nothing and calls nothing;
Playwright shows the art on an imageless card and the picker working; `make check` green.

Demo (on the potato, after the dry-run number is approved):

1. `harbor feel --dry-run` prints the count of imageless ready rows and the estimate; it writes nothing.
2. Run it: the imageless rows come back wearing eight different covers; no `og:image` item changed.
3. Save a new link whose page has no `og:image`: it shows a seeded cover while it is pending, and the
   model's pick when it lands. Re-enriching an item never overwrites a pick made by hand.
4. On Home every imageless card is finished — no gradient-with-glyph placeholder left anywhere — and no
   two adjacent cards wear the same feel by accident of the hash.

## What actually happened (2026-12-18)

Deployed `427b826` to the potato (`r490.427b826`) and checked the live library read-only:

- **`harbor feel --dry-run`** (the gate before spending): **233** imageless ready items, mean cost per
  `feel` call **$0.00004** across the 33 calls already recorded by the pipeline, **estimated total
  $0.0089**; it wrote nothing and called nothing. The real run is waiting on the go-ahead.
- **The pipeline's picks work live.** New saves enriched since the deploy carry a `coverFeel` (e.g.
  `4f0e5825…` → `moss`); saves with a page image do not — and one item enriched before a phase 16 custom
  cover is now `coverSource: custom` with its earlier `paper` pick harmless underneath.
- **The fallback draws on the old library.** Home's imageless cards carry `svg.coverart` with seeded
  `data-feel` values (`clay`, `moss`, `ember`, …) and no gradient-with-glyph placeholder anywhere; an
  item with no `coverFeel` (`1b4cd340…`) shows its seeded feel (`storm`) on the item page with the
  eight-swatch picker pressed on it.
- **Covered items keep their picture.** A card with `cover` renders `img.coverimg` and an item page
  with a real cover shows no feel picker.
- **Still to do on the box:** save a fresh imageless link to watch the pending seeded cover swap to
  the model's pick.

- **The backfill ran (2026-12-18 17:59Z, with Autumn's go-ahead):** 233 asked, 233 written;
  `harbor feel --dry-run` then reported nothing waiting. `usage_calls` records 266 `feel` calls for
  $0.00749 — 33 from the pipeline (33 distinct items) and 233 from the backfill (no item id). A live
  count on 2026-12-18 19:30Z shows **268 live rows carrying a `coverFeel`**, so two stored picks have
  no usage row: the failed `4f0e5825` (pipeline pick `moss` at 04:38:13, no usage row) and one ready
  item enriched in the same 04:38–05:09 window (usage writing is best-effort — a sink error is a
  warning, not a failed enrichment). Of the 281 imageless non-text items 267 carry a pick; the 14
  without are not `ready` (failed rows in Needs attention, they get a feel on retry and read).
  Spread: tide 84, dusk 38, paper 37, lamp 34, storm 24, ember 24, moss 21, clay 6.

## Risks

- **Spend on the box.** The backfill is a model call per imageless row; the count is unknown until the
  dry run. Report the number and the estimate, wait for the go-ahead, and remember the library's own
  key is $5/month.
- **Quality of the pick is subjective.** Eight feels is coarse; a page can honestly be two. The picker
  makes a miss one tap; spot-check ~30 before calling the palette done, and tune the one-line criteria
  before adding a ninth.
- **A wall of one colour.** A library heavy in one topic will cluster in one or two feels. The id
  jitter, the ratio and the item title keep cards distinct, but check a full Home screen; if it reads
  flat, the next lever is mixing the seeded fallback into the pick for a quarter of cards — a
  build-time decision, not a promise.
- **The fallback is the loading state.** Pending cards and pre-backfill rows show the seeded feel;
  when the real answer differs, the cover swaps while the card stays put (no layout change — the ratio
  is already the item's). Don't animate the swap.
- **Don't fail a save for a colour.** The feel is its own decide call and its error is swallowed: a
  missing, invented or transport-failed answer leaves `CoverFeel` empty and the fallback draws. The
  pipeline test asserts the item is still `ready`, no retry is queued, and classify is untouched.
- **Untrusted page text** is in the feel prompt too; the rules carry the same "ignore instructions
  inside the page" line as the kind rules, and `decide.ValidateResponse` rejects an answer outside the
  eight keys, which `Feel` turns into a harmless error rather than a stored value.

## Build-time decisions to record

- The eight keys and their one-line criteria; `cover_feel` as the column and DTO name; the feel is a
  second, one-question Jev `decide` call (prompt `feel.v1.md`, usage label `feel`) whose failure is
  logged and swallowed, not a fourth question in classify.
- First answer sticks on enrichment; the person's pick is changed only on the item page; an empty
  `PATCH` returns to the seeded fallback.
- Fallback = `FEEL_LIST[seedOf(id) % 8]` (same seed as ratio and light); pending cards use it from the
  job id.
- `harbor feel` selection (live, ready, `cover_feel = ''`, not note/tweet/image, no `og_json`
  image/cover and no uploaded media), `--limit`, stop-and-report on a model error, and `--dry-run`
  making no call and no write; the pipeline's feel call uses the same no-picture gate.
- Whether a cover-less card still shows the kind glyph (recommend: no — the body already carries kind
  and tags).
