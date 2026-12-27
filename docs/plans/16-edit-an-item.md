# Phase 16 — Edit an item: fix the date, the picture, the name and the link

**Status:** ◐ built and deployed 2026-12-18; the exit demo ran on the real library. Its one failed criterion — a restored imported cover vanished when the re-read page had no `og:image` ([#154](https://github.com/AutumnsGrove/Harbor/issues/154)) — is fixed in [#158](https://github.com/AutumnsGrove/Harbor/pull/158), deployed 2026-12-18 (`r494.504c18a`); the demo re-run on the potato is outstanding · **Design refs:**
[§7](../design.md#7-data-model-sketch--open-in-details), [§9](../design.md#9-ui-sveltekit-embedded) ·
**Depends on:** phase 3 (the item row), phase 9 (tags and bulk actions), phase 15 (the cover feel) ·
**Gate:** none · **Est:** a weekend

## Goal

A saved item can be corrected. design.md says every field is editable, but today only the title, the
note, the kind, the tags, Read later and the painted cover feel are, and only from the item page. The
**date**, the **picture** and the **link** cannot be changed at all, the summary is read-only, and a
rename is easy to miss (an unlabelled textarea whose Save button appears only after you type).

This phase makes the item's own fields the person's to fix, and makes a fix stick.

## What's built today

- `PATCH /api/items/{id}` accepts `title`, `note`, `summary`, `kind`, `readLater`, `tags` and
  `coverFeel` (`server/internal/httpapi/items.go`, `store.ItemPatch`).
- The item page edits title, note and kind with a dirty-gated **Save changes**, tags and Read later
  inline, and shows the feel picker only when there is no page image.
- `GET /api/items/{id}/cover` serves the page's `og:image` from the cover store; there is no way to
  replace or remove it.
- `created_at` and `saved_at` are set by the save path and by import; no route writes them after.

## Scope

In:

1. **Date.** Edit `created_at` (the original date) and `saved_at` (what the grid sorts on). Re-saving
   still bumps `saved_at` and keeps `created_at`; an edit by hand wins over both.
2. **Picture.** Replace the cover with an uploaded image or a pasted image URL; remove the page image
   (the painted cover shows instead); put the page's own image back. Stored through the cover store,
   not in `harbor.db`.
3. **Rename and the rest.** A visible edit control for the title on the item page, a quick rename
   from a card, and editable summary and link. Site and author join them if the page shows them.
4. **Edits stick.** Any field the person has edited is never overwritten by enrichment, a retry
   (**Try again**, `harbor enrich --refile-failed`), re-save or merge.
5. **Reproduce "can't rename" first.** By the code the title is editable, so confirm on the potato
   whether rename is broken or only hidden. A real break is fixed before the rest.

Out: highlight anchors, merging items, bulk date editing, undo history for edits.

## Design

- **Dates.** `PATCH` takes `createdAt` and `savedAt` as RFC 3339. Reject unparseable values and
  dates in the future. Keep `created_at <= saved_at` by moving the other when a person sets one past
  it, and say so in the response rather than failing. `updated_at` moves on every edit.
- **Picture.** A new `PUT /api/items/{id}/cover` takes an image body (type-sniffed, size-capped, the
  same limits as the cover fetcher) or `{ "url": ... }` which Harbor fetches itself through the
  existing guarded fetcher. `DELETE` clears the page image. A `cover_source` of `custom`, `page` or `none`
  is stored on the item so the grid knows whether the cover is the person's, the page's, or the
  painted fallback. No new table: one column and the existing cover store key.
- **Sticky edits.** Record which fields were hand-edited (one small `edited_fields` set on the item)
  and have enrichment and re-save skip those. The rule is one function with one table-driven test,
  not a check scattered through the pipeline.
- **UI.** The title gets a pencil and an Edit state; Save is always present while editing. Cards get
  a menu entry **Rename**. The cover on the item page gets **Change picture**, **Use the page's
  picture** and **Remove**. Copy says what the person gets; it never names the pipeline or the
  column (CLAUDE.md, #107).

## Tests first

- Store: patching `createdAt`/`savedAt` moves the grid order and leaves the other clock alone;
  future dates and `created_at > saved_at` are handled as above.
- Sticky edits: for each editable field, enrich or retry after an edit leaves the edit in place.
  Property: the order of edit and enrichment does not change the final edited fields.
- Cover: wrong type, oversize, unreachable URL and private-address URL are rejected; replace, remove
  and restore each leave a servable `/cover` or a clean 404 and the painted fallback.
- Web: rename from a card and from the item page; dirty and clean states; failure keeps the typed
  text and shows the reason.

## Tasks

1. Reproduce rename on the potato; note the result on #149.
2. `ItemPatch` + `PATCH` for `createdAt`, `savedAt`, `url`, plus tests.
3. Sticky-edit rule and its test; wire enrichment, retry, re-save and merge through it.
4. Cover `PUT`/`DELETE`, the `cover_source` column (forward-only migration; `items.source` already means save provenance), and cover-store writes.
5. Item page: title edit control, date fields, **Change picture**, summary and link editing.
6. Card menu **Rename**; bulk bar is unchanged.
7. Update design.md: §9 and the mockup; §5 (Re-saving is a merge), §7 and the §13 clock summary, where "re-save bumps `saved_at`" gains the exception that a hand-edited date stays, and the edited-fields set is documented; and make the "every field editable" line true.

## Exit criteria

On the real library: rename an item from its card; fix an imported item's date and watch it move;
swap a cover for an uploaded image, then restore the page's own; press **Try again** on it and run `harbor enrich --refile-failed`, and see none of
it undone. `make check` is green.

## What actually happened (2026-12-18)

Deployed `7e8a590` to the potato (`r483.7e8a590`) and ran the demo on the real library with
`25411e56-3b57-4225-9305-6d5a084200f5` ("Making friends at the gym", imported, failed on a 522):

- **Rename.** Fixing its saved date (2026-05-04 → 2026-12-17 23:35 EST) put the card on the first
  page; **Rename** in the card menu changed the title to "Making Friends at the Gym" and the title
  pencil works too. Rename was hidden before, not broken; noted on #149.
- **Date.** The card moved to the top of the grid (shown as saved 3m ago); the original date stayed
  2026-05-04 and `edited_fields` recorded `savedAt`.
- **Picture.** **Change picture** accepted an uploaded PNG (`cover_source = custom`), and **Use the
  page's picture** returned the original 59 KB PNG (`cover_source = page`). The original picture came
  from Raindrop's `cover` in `og_json`, not from an `og:image` on the page — the page has none, so
  when **Try again** re-read it, `og_json` became `{}` and the page's own picture vanished. The
  original image was re-uploaded as a custom cover so the library keeps it. **This exit criterion did
  not pass**; tracked in [#154](https://github.com/AutumnsGrove/Harbor/issues/154).
- **Edits stick.** **Retry** in Needs attention succeeded: the model wrote a summary and AI tags
  while the title and saved date stayed as edited. `harbor enrich --refile-failed` reported 146
  parked rows, re-queued 146, and left this item alone. The original picture was re-uploaded as a
  custom cover afterward; that cover mark sticks, but the restored page picture itself did not
  survive the retry.

`make check` green on main (CI run 50224086413, including fuzz and e2e).

**#154 fixed after the demo** (#158, deployed `r494.504c18a`): `ApplyEnrichment` now keeps the row's
stored `og_json` picture (`image` or `cover`) when a pass finds none of its own, and a new page image
still replaces it whole; the pipeline skips the cover-feel call for a row whose stored picture is kept.
Tests: a store table test (preserve, replace, non-JSON) and a pipeline repro of the gym item. The
exit criterion is re-run on the potato with the next walk.

## Risks

- **A date set far in the past floods or buries the grid.** The grid already sorts on `saved_at`;
  editing it is the person's choice, and the item page says which date they are changing.
- **Uploads grow the cover store.** Same size cap as fetched covers; replaced objects are removed.
- **Sticky edits hide a better summary.** A **Reset to the model's version** on a field clears its
  edited mark and lets the next pass run.

## Later change: no rename on cards

The card menu's **Rename** was removed. It held only that one action, which is too rare to earn a
control on every card. Renaming is done from the item page; the card steps above are the record of
what was built and demoed at the time.
