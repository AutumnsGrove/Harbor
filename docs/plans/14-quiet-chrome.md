# Phase 14 — Quiet chrome: a shelf for Spaces, a hazard that waits

**Status:** ◐ built and deployed 2026-12-18 (`r490.427b826`, #141 and #148); the read-only phone and desktop walk ran on the real library — the mutating group-editing walk and the Space pick/filter flow on the potato remain · **Design refs:** [§7](../design.md#7-data-model-sketch--open-in-details),
[§9](../design.md#9-ui-sveltekit-embedded), [§13](../design.md#13-decisions-log) ·
**Depends on:** phase 3 (the failure list), phase 9 (Spaces), phase 10 (the search pill) ·
**Gate:** none · **Est:** a weekend

## Goal

The library opens on items, not chrome. On a phone the Home screen currently stacks three header rows,
a six-row Space chip cloud and a ~500 px amber attention panel before the first card — the first save is
about 1,500 px down the page. This phase takes the navigation out of the feed and puts it where a list
belongs:

- **Spaces become a list screen on the phone** and a **floating sidebar drawer on the desktop**, both
  rendered by one component. Rows carry a per-Space icon and a count, under **group headings the user
  names, creates, reorders and deletes in the UI**. Icons are picked per Space from a curated set in the
  Space editor.
- **The attention panel leaves the feed.** Failures get a dedicated **Needs attention** page (Retry and
  Dismiss per row, Retry all / Dismiss all) behind a **hazard button that exists only while undismissed
  failures do** — zero failures and the button vanishes entirely. Dismissal persists server-side; a
  retry or a new failure clears it.
- **The floating band finishes its shape.** On the phone it reads Talk to Harbor · search · plus. On the
  desktop the search pill leaves the bottom band for a centred glass pill in the top bar, the save plus
  stays bottom-right, and the bottom-left slot is reserved for Talk to Harbor (issue
  [#127](https://github.com/AutumnsGrove/Harbor/issues/127) — this phase does not ship its button; no
  dead controls).

Raindrop is the structural reference (a Spaces list screen on mobile, a sidebar on desktop, user-named
groups with per-row icons). The *look* stays Harbor's: one face, three colour jobs — magenta acts, amber
waits, teal is healthy — so Space icons are quiet stroke icons, not a wall of emoji.

## What's built today

- `+page.svelte` renders the Space chip cloud (one chip per Space, wrapped) above the feed, plus the
  amber `failed.slice(0, 3)` panel inline. Its "Not now" is a component-local `attentionDismissed`
  boolean, so it returns on every reload, and it hides the whole panel rather than one row.
- `GET /api/attention` returns up to 50 failed items, undismissed and unpaged; `POST
  /api/items/{id}/retry` is the only action.
- `spaces` have `name`, `kind`, `rule_json` — no icon and no group.
- `SearchBar.svelte` is a fixed bottom-centre pill at every width; the plus FAB is fixed bottom-right at
  every width. Both render on Home only.
- `+layout.svelte`'s header carries the wordmark and a `Library | Settings` tab pair; the phone Home
  title ("Library · 1,481 items") is a separate toolbar row in `+page.svelte`.
- The mockup still shows the old shape in places (kind/filter chip rows, a read-later dock button, a
  callout on Home); this branch brings it to the new one so the walkthrough and the plan agree.

## Scope

In: the Spaces list screen and desktop sidebar drawer (one shared component); editable group names and
membership, group create / delete / reorder, per-Space icon picked in the editor; the Needs attention
page, per-row dismiss with persistence, Retry all / Dismiss all, the vanishing hazard button and the
Settings row; the collapsed Home header; desktop search pill in the top bar; the Talk to Harbor slot
reserved in the mockup and band layout.

Out: any Talk to Harbor behaviour (issue #127 owns it); custom per-Space colours or uploaded images
(icons come from the curated set); drag-and-drop reordering (up/down buttons in edit mode); nesting
Spaces inside Spaces; tag-manager changes; bulk-action changes; any change to what counts as a failure
or to the retry budget.

## Deliverables

```
server/internal/store/migrations/00NN_quiet_chrome.sql  space_groups; spaces.icon, spaces.group_id;
                                                        items.attention_dismissed_at; a default group
                                                        holding existing Spaces
server/internal/store/spaces.go                         groups CRUD + order; group delete moves members
                                                        in one transaction; icon on Space writes
server/internal/store/items.go                          undismissed failed query + total; dismiss,
                                                        dismiss-all; clear the column on retry and on a
                                                        new failure transition
server/internal/httpapi/spaces.go items.go              /api/space-groups; icon/group on Space writes;
                                                        /api/attention shape; dismiss routes
web/src/routes/spaces/+page.svelte                      the Spaces list screen: Everything, groups,
                                                        edit mode, shared list component
web/src/routes/settings/spaces/+page.svelte             icon picker + group select added to the editor
web/src/routes/needs-attention/+page.svelte             the page
web/src/routes/+page.svelte                             chips + inline panel removed; collapsed heading;
                                                        Space title; Select in the heading
web/src/routes/+layout.svelte                           one-row top bar: sidebar toggle, wordmark,
                                                        hazard, Settings; tab pair removed
web/src/lib/components/SpaceList.svelte                 the one grouped-list component (screen + drawer)
web/src/lib/components/SidebarDrawer.svelte             floating, closed by default
web/src/lib/components/AttentionButton.svelte           hazard + count; renders nothing at zero
web/src/lib/components/Icon.svelte                      curated Space icon set added (inline paths, no
                                                        runtime)
web/src/lib/components/SearchBar.svelte                 top-bar pill on desktop, bottom pill on phone
web/src/lib/api.ts                                      Space icon/group fields, groups, attention routes
```

## Design

### Navigation — the shelf

**Phone Home** has one bar: a circular `‹` button (aria-label "Spaces") that opens `/spaces`, the active
Space's name centred ("Everything" when unfiltered), then the hazard button when it exists and the
select button. The old brand row, `Library | Settings` tabs, the title row and the chips are all gone;
Settings moves to a gear on the Spaces screen's top-left (matching the mobile reference's gear). The
phone's other screens keep their existing back-button headers.

**Desktop** keeps one top bar: a sidebar toggle button on the far left (aria-pressed), the wordmark, the
search pill centred, the hazard button when it exists, and the Settings gear. The sidebar is a floating
rounded panel over the left edge of the grid — not a reflowing column — **closed on every load**, toggled
from that button, and closed by Escape, a click outside, or picking a Space. It renders the same
`SpaceList` as the phone screen (edit mode belongs to the screen only). A "Manage spaces" link at its
foot opens the screen.

**The Spaces list** is one column, capped at a comfortable reading width:

- An "Everything" row first, with the whole-library count.
- One section per group, in the group's order. A header row with a disclosure chevron and the group name;
  a `+` at the right opens the editor with a new Space already in that group. A collapsed group
  remembers its state for the session.
- Inside, a rounded panel of rows: icon tile, Space name, right-aligned dim tabular count, hairline
  separators inset past the icon. Tapping a row activates the Space and returns to Home with filters
  cleared.
- **Edit mode** (a pencil toggle on the screen, "Done" while active): group names become inline inputs
  (rename takes effect on save/blur), each group header gains up/down reorder buttons and a delete
  button, a "+ New group" button sits at the bottom, and Space rows open the editor on tap with an
  ellipsis menu (Edit Space, Move to group …, Delete Space). Deleting a group moves its Spaces to the
  first remaining group after a confirmation that says so; it never deletes a Space.
- **The Space editor** gains two fields above the rule: a **Group** select and an **Icon** picker (a grid
  of the curated set, pressed state on the current one), plus a live one-row preview of how the Space
  will look in the list. Both are saved through the existing Space endpoints.

**Home** after the move, on desktop: a heading row with the Space's icon and name, its count and, for
`auto`/`saved` Spaces, the rule text and an "Edit rule" link; Select sits at the right. On the phone the
title lives in the bar and there is no big heading. There are no chips on Home, and the AI suggestion
banner lives only on the Spaces screen. The kind/tag/source/date filters stay inside the search panel,
where they already are in the app; the mockup shows them above the feed only while a query or filter is
active, as a stand-in for the panel.

### Groups and icons — the data

```sql
ALTER TABLE spaces ADD COLUMN icon TEXT NOT NULL DEFAULT '';           -- curated key, '' = folder
ALTER TABLE spaces ADD COLUMN group_id TEXT REFERENCES space_groups(id) ON DELETE SET NULL;
CREATE TABLE space_groups (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  position   INTEGER NOT NULL DEFAULT 0,                               -- list order
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
ALTER TABLE items ADD COLUMN attention_dismissed_at DATETIME;          -- NULL = shows in Needs attention
```

The migration creates one default group ("Spaces") and puts every existing Space in it, so the list
opens populated and the name is Autumn's to change. Groups are ordered by `position`, then
`created_at`; "move up/down" swaps positions in one transaction. A group's name is text the person
typed: trim, collapse whitespace, cap at 60 characters, allow empty? — no, an empty name reverts to the
previous one (decision recorded in the plan's build-time list).

**Endpoints.** `GET /api/spaces` returns `{spaces, groups}` in one answer so the list screen and the
drawer make one call; `POST`/`PATCH /api/spaces` accept `icon` and `group_id`, rejecting a `group_id`
that does not exist. `POST /api/space-groups` creates, `PATCH /api/space-groups/{id}` accepts `name`
and/or `position`, `DELETE /api/space-groups/{id}` moves its Spaces to the first remaining group (position
order) and deletes the group in one transaction — never the Spaces; if it was the only group, its Spaces
become ungrouped (`group_id` NULL) and the UI ports that state as an "Ungrouped" section that is only
shown when non-empty. **Icons** are stored as a short key matching `^[a-z0-9-]{1,32}$`; unknown keys are
accepted and render the fallback folder icon, so the curated list can grow without a server change and
a bad value can never break the client. The list itself is inline Lucide paths in `Icon.svelte`, like the
rest of the shell — no icon runtime, no request.

### The hazard and Needs attention

**One row of truth.** A failed item is "waiting" while `state = 'failed'` and `attention_dismissed_at IS
NULL`. `GET /api/attention?limit=N` returns `{items, total}` where `total` counts all undismissed failures
and `items` is capped (default 100, max 200). `POST /api/items/{id}/attention/dismiss` sets the column;
`POST /api/attention/dismiss-all` sets it for every undismissed failure; `POST /api/attention/retry-all`
re-queues them (cap 200 and say so in the toast when it bites) and `POST /api/items/{id}/retry` re-queues
one. **Retrying clears the dismissal**, and so does any write that moves an item into `failed` — a new
failure is never born dismissed. Dismissal hides an item from the list and the badge only; the row stays
failed and the item page still shows what went wrong.

**The button.** `AttentionButton` renders a hazard-sign icon button with a small count bubble when
`total > 0`, and `null` when it is 0 — nothing to look at, nothing to nag. It sits in the Home top bar on
the phone, in the desktop top bar (whether or not the drawer is open), and as a Settings row that is
always present but shows a count pill only when there is one. Tapping it routes to `/needs-attention`.

**The page.** Heading "Needs attention"; the lead reuses the honest sentence — the saves are safe, only
the title, summary and tags are missing. One panel, `N waiting` at the top with Retry all and Dismiss all
when there is more than one. Each row: the save's title, its URL dim, then a quiet meta line (what
happened in the user's words, how many tries, when, which door), and two buttons — Retry and Dismiss.
Errors stay human: no pipeline names, no Go text on the canvas. Empty state says nothing needs attention
and that the hazard disappears too; a hint says a dismissed save stays in the library. The feed never
renders failures inline again, and the "new saves are not arriving right now" note folds into the same
attention family rather than floating above the cards.

### The floating band and the search pill

- **Phone Home:** three items in the bottom band — a round sparkle button for Talk to Harbor at the left
  (the slot only; its behaviour is #127), the search pill in the middle (as built), the magenta save FAB
  at the right (as built).
- **Desktop Home:** the search pill leaves the bottom band for a **centred glass pill in the top bar**,
  the same shape as the phone pill but slimmer; its results panel drops below the pill instead of rising
  above it. The save FAB stays bottom-right; the bottom-left slot is kept clear for the Talk to Harbor
  pill so #127 can drop in without moving anything. `/` still focuses the search input; Escape clears it.
- On the phone the band already exists; the change is the added left slot and the layout rule that keeps
  three items from crowding at 320 px. On desktop the band's pill is a component prop/variant, not a
  second copy of the search logic.

### Mockup deltas (this branch)

- `design/mockup/` is updated with the grouped Spaces list (editable group names, reorder, delete, add),
  the icon picker + group field in the editor, the sidebar drawer, the collapsed Home header + title,
  the desktop top-bar search pill, the hazard button (visible only while failures are undismissed), the
  reworked Needs attention page with Retry all / Dismiss all, the phone bottom band with the sparkle
  slot, and sample failures and groups so the walkthrough has something to click.
- The mockup's suggestion banner moves off Home to the Spaces screen; its kind/filter chip rows are only
  shown while a query or filter is active; the old "All spaces" sheet and read-later dock button are
  removed with the chip cloud.

## Tests first

1. **Migration:** on a fixture database at phase 9's shape, `00NN` adds the table and columns, puts every
   existing Space in the default group, leaves `icon` empty and `attention_dismissed_at` NULL, and keeps
   every rule and count intact. Running the migration twice is not possible by construction (forward
   only) — assert `schema_migrations` records it once.
2. **Groups store (table tests):** create, rename (trim/collapse, 60-char cap, empty rejected), reorder
   (a swap is one transaction and leaves a dense 0..n-1 order), delete a middle group → its Spaces move
   to the first remaining group and none are lost or deleted; delete the only group → Spaces become
   ungrouped; concurrent reorder + delete serialises without leaving duplicate positions.
3. **Space writes:** `PATCH /api/spaces/{id}` with `group_id` of a missing group is a 4xx and changes
   nothing; with a valid group it moves the Space; `icon` accepts a valid key, rejects a key failing the
   charset/length rule, and an accepted unknown key is softened to the fallback on read? — no: stored as
   sent, rendered as the folder fallback; assert the store round-trips what was written.
4. **Attention queries:** undismissed failed items only; `total` counts all undismissed failures even
   when `items` is capped; dismissal is idempotent; `retry` clears the dismissal; a write that moves a
   formerly dismissed item into `failed` clears it too (a new failure is never born dismissed); dismissing
   does not change `state`, `last_error` or any other column; dismiss-all touches only undismissed
   failures; retry-all caps at 200 and reports how many it left (or rejects with the count — decide:
   cap and report the remainder).
5. **`rapid` properties:** dismissing any subset of failures leaves the undismissed set equal to the
   failures minus the dismissed ids; retrying and failing again always makes the item visible; group
   delete never changes `spaces` membership counts other than `group_id`, and never loses a Space.
6. **Fuzz targets:** `FuzzSpaceGroupPatch` and `FuzzSpacePatch` (arbitrary JSON for the group and icon
   fields never 500 and never change columns the body did not name); `FuzzAttentionPath` rejects unknown
   ids cleanly.
7. **Web unit (vitest):** `SpaceList` renders Everything first, then groups in order, counts as written;
   collapsing hides a group; edit mode renames a group and calls the API once on commit, not per
   keystroke; moving a Space calls the patch with the target group; deleting a group asks first and
   names where its Spaces go; `AttentionButton` renders nothing at `total === 0` and shows the count and
   routes at `> 0`; the icon picker's pressed state matches the Space's icon and an unknown icon key
   renders the folder fallback.
8. **Playwright functional, phone viewport:** `/` renders no Space chip row and no "still need reading"
   text; the top bar's first button opens `/spaces`; the list shows groups + counts; picking a Space
   returns to `/` with the title in the bar and only matching items; the hazard is absent when the API
   reports zero and present when it reports failures; `/needs-attention` lists failures and Dismiss
   removes one row and decrements the badge; parent-level links are focusable in order and show the
   focus ring.
9. **Playwright functional, desktop viewport:** the sidebar drawer is closed on load, the top-left toggle
   opens it (`aria-pressed`), Escape and a click outside close it, and picking a Space closes it; the
   search pill renders in the top bar and `/` focuses it; the save plus is still bottom-right; the
   desktop band exposes the reserved left slot without a live Talk to Harbor button until #127 lands.
10. **The fold:** a functional assertion (no screenshots — the house rule) that on a phone viewport with
    a six-row Space set the first card's bounding box top is inside the viewport after the failure list
    is non-empty: i.e. neither chips nor the attention panel exist above it. This is the regression this
    phase exists for.

## Tasks

- [ ] Migration `00NN`: `space_groups`, `spaces.icon`, `spaces.group_id`, `items.attention_dismissed_at`;
      default group "Spaces" holding existing Spaces; migration test on a phase-9 fixture.
- [ ] Store: groups CRUD + order + transactional delete-moves; Space icon/group fields; attention
      undismissed query with `total`; dismiss / dismiss-all; clear the dismissal on retry and on entering
      `failed`; retry-all with its cap. Table tests + `rapid` properties + the two fuzz targets.
- [ ] HTTP: `/api/space-groups`; `icon` + `group_id` on Space writes; `/api/attention` `{items,total}` +
      `limit`; `POST /api/items/{id}/attention/dismiss`; `POST /api/attention/dismiss-all` and
      `retry-all`. Update `api.ts` types.
- [ ] `SpaceList.svelte` + `SidebarDrawer.svelte`: one component for the list, Everything row, collapsible
      groups, counts, row pick → Home. Drawer: floating, closed by default, toggle button,
      Escape/outside-click/pick close. Edit mode only on the screen: inline group rename, reorder
      up/down, delete group with confirmation and destination, "+ New group", row editor link + ellipsis
      menu (Edit, Move to group, Delete).
- [ ] Spaces screen `/spaces`: phone top bar (gear left → Settings, edit toggle + new Space right), big
      heading, the list, AI suggestion banner moved here from Home. Desktop: crumb + heading + buttons.
- [ ] Space editor: Group select + Icon picker (curated set added to `Icon.svelte` as inline paths, no
      runtime) + live row preview; both persisted.
- [ ] `AttentionButton.svelte` + `/needs-attention`: page with Retry all / Dismiss all and per-row
      Retry/Dismiss; settings row always present with a count pill only when there is one; hazard in the
      phone Home bar and the desktop top bar, rendering nothing at zero. Copy says what happened in the
      person's words. Remove the inline panel and its "Not now" state from `+page.svelte`; fold the
      "new saves are not arriving" note into the attention family.
- [ ] Home header collapse: `+page.svelte` chips + toolbar title row removed; phone bar (Spaces button,
      Space title, hazard, select) and desktop heading row (icon + name, count, rule text + Edit rule,
      Select); `+layout.svelte` top bar (toggle, wordmark, hazard, Settings) with the `Library | Settings`
      tabs removed; Settings reachable on the phone through the Spaces screen gear.
- [ ] `SearchBar.svelte`: phone bottom pill unchanged; desktop pill centred in the top bar with its
      results panel below it; keep `/`, Escape and `?q=` sync. Save FAB stays bottom-right both widths.
      Reserve the band's left slot; ship no inactive Talk to Harbor button (it is #127's).
- [ ] Update the mockup to match (list screen, drawer, icon picker, hazard, attention page, band, phone
      top bar, desktop search pill, sample groups + failures), `design/mockup/README.md`, `design.md`
      §7/§9 and a new dated entry in §13.
- [ ] Run the exit demo on the potato, phone and desktop.

## Exit criteria

Automated: group delete never loses a Space; dismissal/retry/new-failure rules green (table + `rapid`);
fuzz targets green; the attention button renders nothing at zero (vitest); Playwright finds no chips
row and no inline attention panel on Home and the first card inside the phone viewport; `make check`
green.

Demo (on the real library, on the phone and a desktop browser):

1. Open the phone Home: the grid starts at the fold. The bar is `‹ Everything ⚠ 6 ✓`; the chip cloud is
   gone.
2. Tap `‹`: the Spaces list opens, grouped, with icons and counts. Rename a group, reorder two, create
   "Inbox" and move a Space into it, delete an empty group. Settings still opens from the gear.
3. Pick a Space: Home returns with its name in the bar and only its items; "Everything" restores the
   library. Open the editor: change an icon and a group and see the row preview follow; Save and check
   the list.
4. Desktop: the sidebar is closed on load; the top-left button opens it; Escape closes it; picking a
   Space filters and closes it; the search pill is in the top bar and `/` focuses it; the save plus is
   still bottom-right.
5. On the phone tap the hazard: Needs attention lists the failures. Dismiss three — the badge drops by
   three. Dismiss all — the button is gone from the bar, the Settings row shows no count, and after a
   reload it is still gone. Retry the one dismissed save from its item page and it reappears if it fails
   again.
6. `GET /api/spaces` returns groups + spaces; `GET /api/attention` reports `total` 0.

## What actually happened (2026-12-18)

Deployed `427b826` to the potato (`r490.427b826`; 1,482 items) and walked the live app read-only, so no
groups, Spaces or dismissals were changed on the real library:

- **API.** `GET /api/spaces` answers 25 Spaces in one `Spaces` group (position 0), none ungrouped — the
  0005 migration seeded the default group over every existing Space. `GET /api/attention` answers
  `{items: 21, total: 21}`.
- **Phone Home (390×844).** `.homebar` present with title `Everything`, hazard reading 21; no
  `.space-chips`, no inline `.attention` panel; the first card sits at y=64, inside the fold. The
  bar's first button opens `/spaces`: 26 rows (Everything + 25 Spaces) under the `Spaces` group, gear
  left, Edit and New Space right.
- **Needs attention.** `/needs-attention` lists all 21 rows with `21 saves waiting`, Retry all and
  Dismiss all; the Settings row is always present and shows the count pill.
- **Desktop (1440×950).** Heading row `Everything`, drawer closed on load, the toggle opens it (26
  rows), Escape closes it; the search pill sits at y=12 in the top bar; the save plus stays bottom-right.
- **Still to do on the box:** the edit-mode group walk (rename / reorder / create / delete), picking a
  Space from the drawer and the Spaces screen (the Playwright specs cover both against a stub API),
  and the dismiss/retry lifecycle on real failures. Talk to Harbor remains parked on #127.

Noted in passing (pre-existing, not this phase): the production CSP `style-src 'self'` blocks Svelte's
inline style attributes (`--cols-mobile`, the wordmark's font-size, a card's `--ratio`), so those
declarations are logged as violations in the browser console on the live box.

## Risks

- **One list component, two shells.** The drawer and the screen must not fork behaviour; edit mode is the
  screen's prop, not a second renderer. Keep the pick/close contract in one place.
- **Group delete is the data-loss path of this phase.** Moving members is part of the delete transaction
  and the `rapid` property owns it; `ON DELETE SET NULL` is the safety net, never the plan.
- **Dismissal and re-failure.** A save that is dismissed, retried and fails again must come back; a save
  that is fixed must not stay hidden. Clearing the column on retry and on the `failed` transition is the
  rule, and `rapid` covers both.
- **The phone bar gets crowded** with four controls plus a title at 320 px. The title truncates; the two
  right-hand icons are one 8 px-gapped cluster; check at 320 px.
- **Moving the desktop search pill changes its panel anchor** (above the pill today, below the pill in
  the top bar). Keep `/` focus, Escape, the `save this URL` bar and the `?q=` sync working, and keep the
  pill from overlapping the sidebar toggle or covering the hazard.
- **Counts and ordering.** Space counts are read-time from the store (already); groups order by
  `position`; a stale count after a bulk action outside the Space would look like a bug — the library
  already refreshes after mutations, and the drawer reads the same response.
- **No dead controls.** The bottom-left slot stays empty on the real app until #127 ships; the mockup's
  sparkle opens a placeholder sheet that says so.

## Build-time decisions to record

- The migration's default group name ("Spaces") and that group delete moves members to the first
  remaining group (or ungroups when it was the only one).
- Space icon keys: free string, charset-validated, unknown renders the folder fallback; the curated set
  lives in `Icon.svelte`.
- Attention list cap (default 100, max 200) and retry-all cap (200, reporting the remainder); the
  badge uses `total`, not the page length.
- The sidebar is closed on every load, is not remembered across reloads, and closes on pick, Escape and
  a click outside.
- Desktop search lives in the top bar; the phone's search stays in the bottom band; the bottom band's
  left slot is reserved for #127 and ships no inactive button.
- Group name rules: trim, collapse whitespace, 60-character cap, empty name reverts to the previous one.
