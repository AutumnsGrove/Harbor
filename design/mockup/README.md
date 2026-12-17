# Harbor mockup

A clickable, dependency-free mockup of the whole product, with invented sample data. It is the
reference for the SvelteKit app: tokens, components, every screen, and every state the design doc
promises.

Open `index.html` in a browser (no build step; fonts and the Lucide icon script load from the web).
The page header switches between **Desktop** and **Phone**, turns the **soft amber** role on and off,
and the left index jumps to any screen. The app itself is responsive: under 720 px wide it becomes the
phone layout, whatever the frame.

```
design/
  directions.html        the three directions that were explored
  mockup/
    index.html           page shell: screen index, device switch, amber switch
    css/tokens.css       colour, type, radius, motion  → web/src/app.css
    css/components.css   buttons, chips, tags, forms, panels, menus, toasts
    css/screens.css      layouts for every screen, plus the .app.phone overrides
    js/data.js           sample items, kinds, Spaces, tokens, backups, status
    js/covers.js         stand-in cover art (real items use og:image / screenshots / uploads)
    js/ui.js             helpers, markdown, rule engine, overlays, action dispatch
    js/views-*.js        library, item + reader + archive, spaces + tags, settings
    js/main.js           hash router, resize, search, keyboard shortcuts
```

## Screens and routes

Routes are plain hashes so they survive a shared link.

| Route | Screen | Build step it belongs to (design.md §12) |
|---|---|---|
| `#home` | The grid, and one bar: on the phone the top bar carries ‹ Spaces, the active Space's name, the hazard (only while failures wait) and Select, with the bottom band Talk to Harbor · search · plus; on the desktop a heading row, the floating band's Talk to Harbor slot and Save, and the search pill in the top bar. Kind and tag/source/date filters appear only while a query or filter is active. Pending cards, masonry, bulk select | 2, 3, 9, 10, 14 |
| `#first-run` | Empty library: Import or paste a first link | 5 |
| `#attention` | Needs attention: failed saves with Retry and Dismiss per row, Retry all / Dismiss all; dismissing the last one removes the hazard from the bar | 3, 14 |
| `#item-<id>` | One layout per kind (all 12), editable title/kind/note/tags, related, provenance | 3, 6, 7 |
| `#reader-<id>` | Reader with select-to-highlight, four colours, annotations, detached highlights | 8 |
| `#archive-<id>` | Sandboxed archive (iframe `sandbox=""`), screenshot, PDF on demand | 11 |
| `#spaces`, `#space-new`, `#space-edit-<id>` | The Spaces list (Everything first, then user-named groups with collapse, reorder and delete; **Edit list** turns names into inputs and rows into editor links), AI suggestion, the Space editor with icon picker, group select and rule editor with live preview. On desktop the top-left button opens the same list as a floating drawer; it is closed on every load. | 9, 14 |
| `#tags` | Tag manager: rename, merge (leaves aliases), delete | 9 |
| `#prefs` | Settings hub with the update flow (check, update, health check, rollback note) | 0 |
| `#doors` | Public-door tokens (Telegram, iOS Shortcut): rotate, revoke; the tailnet-only quick-save/share pages are shown separately with no token | 4 |
| `#import` | Raindrop CSV and Netscape HTML, progress and summary | 5 |
| `#deleted` | Recently deleted, 30-day purge | 9 |
| `#data` | Export, storage, backups, restore (CLI only) | 12 |
| `#status` | Queue, mirror, backup, disk, link check | 12 |
| `#shortcuts`, `#system` | Shortcut list, design system | |

The composer is a modal on desktop and a sheet on phone (`n`, or the Save button). It detects an
already-saved link and says it will merge. Everything mutates in memory only; **Reset sample data**
reloads.

## Rules the mockup encodes

- Magenta marks what you can act on. Amber marks what is waiting on you. Teal marks healthy. Nothing
  else is coloured. `data-amber="off"` on `<html>` folds amber into magenta to prove the UI reads without it.
- **Home is the items.** No Space chips, no failure panel, no suggestion banner above the grid. The
  active Space's name is Home's title. Space icons are quiet stroke icons (the curated set is the picker
  in the editor), because the three colour jobs rule above out a wall of coloured glyphs.
- **Spaces are a list, not a cloud.** A second screen on the phone (the `‹` in the grid's top-left,
  with Settings behind the gear on that screen) and a floating drawer on the desktop (top-left button,
  closed on load, closed by Escape, a click outside or picking a Space). Edit mode on the screen renames,
  reorders and deletes groups (Spaces move, never delete) and creates new ones; the drawer is navigation
  only. One component renders both.
- **Failures wait behind a hazard.** The hazard button exists only while there are undismissed failures:
  zero failures, no button anywhere on the bar. Dismiss is per save (persisted server-side in the app);
  a retry or a new failure brings it back. Settings always carries the row, with a count pill only when
  there is one.
- **The floating band.** Phone: Talk to Harbor (slot) · search · plus. Desktop: search pill floats in the
  top bar, the plus stays bottom-right and the bottom-left slot is kept for Talk to Harbor. The sparkle
  button in this mockup opens a placeholder sheet that says its flow is issue #127; no dead button ships
  in the real app.
- **Covers: eight feels.** A save with no picture — or one still being read (pending cards take one by
  job-id hash) — wears one of eight simple abstract covers, `ember`, `tide`, `moss`, `dusk`, `paper`,
  `lamp`, `storm`, `clay` (phase 15). A Jev `feel` question picks which one the page feels like; the item
  page carries the same eight as a swatch picker so a wrong guess is one tap. Design system → **Covers,
  eight feels** shows all eight; the imageless sample cards and the item page draw them from
  `covers.js`'s `feelArt`.
- One face, no borders, details on hover (desktop) or always visible (phone).
- A save never fails: pending, needs-attention and dead-link states are first-class.
- Destructive actions are confirmed and undoable; delete moves to Recently deleted.
- Restore is a CLI command, never a button.
- Every control is keyboard reachable and shows a magenta focus ring; motion stops under
  `prefers-reduced-motion`.

## Porting notes

- `feelArt` in `js/covers.js` is the reference for the app's `CoverArt.svelte`: eight inline-SVG
  templates keyed by `ember|tide|moss|dusk|paper|lamp|storm|clay`; the item id (FNV-1a, `art.ts`'s
  `seedOf`) nudges a position and a radius so two cards of one feel differ. The model's choice lives in
  `items.cover_feel`, picked by the `feel` question in its own one-question decide call (`feel.v1.md`,
  whose failure is swallowed — the fallback draws) and
  changable on the item page; empty or unknown falls back to `FEEL_LIST[seedOf(id) % 8]`.

- `tokens.css` becomes the app's root CSS variables unchanged.
- `V.<name>` views map to SvelteKit routes (`/`, `/item/[id]`, `/reader/[id]`, `/spaces`,
  `/needs-attention`, `/settings/*`). `Space` rows carry `ic` (icon key, fallback `folder`) and `g`
  (group id); groups are `S.spaceGroups` (id, n) in array order. On the real store that is
  `spaces.icon`, `spaces.group_id` and a `space_groups` table; failure dismissal is an
  `items.attention_dismissed_at` column. The drawer's open state is session-only and starts closed.
- `ruleTest` in `js/ui.js` is the reference for the Space rule vocabulary:
  `{tags_all, tags_any, kinds, sources, within_days, after, before, text, similar_to_item}`, fields
  ANDed, lists ORed. The mockup uses the same field names as `design.md`/H3; its `similar_to_item`
  match is still a shared-tag stand-in, not the real cosine.
- The search ranking, enrichment and sync are intentionally absent; this is the interface only.
