# Phase 13 — The browser extension

**Status:** planned (post-v1) · **Issue:** [#129](https://github.com/AutumnsGrove/Harbor/issues/129) ·
**Design refs:** [§4](../design.md#worker-api-and-token-scopes-settled-2026-11-04),
[§5](../design.md#5-save-path), [§13](../design.md#13-decisions-log) (reopened) ·
**Depends on:** phase 4 (doors) for saving, phase 8 (highlights table) for highlight capture ·
**Gate:** none · **Est:** a half day for slice E1, an evening for each of E2 and E3

## Goal

Every surface she browses on is a capture zone. The extension makes the browser one: save the page or
a note without leaving the tab, select text to keep it as a highlight, and see highlights painted on
the page when she comes back — the Raindrop gesture, on her own server.

**Zen is the target browser.** It is Firefox underneath — same WebExtension APIs, same AMO catalogue —
so the extension is written once as a Firefox extension and tested in Zen. Safari on macOS is the same
folder through `xcrun safari-web-extension-packager`; Safari on iOS is a separate decision (below).

This reopens a v1 non-goal ([design §13](../design.md#13-decisions-log)). The original objection was
"Manifest V3 + store review + breaking on Chrome updates"; a one-person, self-distributed extension
drops the store review but not the API churn, so the code is kept as small and as boring as possible.

## Scope

**In:**

- **E1 — Save from the browser.** Popup with the current tab's URL and title prefilled and a note
  field; toolbar button and keyboard shortcut; context menu **Save to Harbor** on a page or a link.
  A new `extension` door token. No new Worker route, no new contract field.
- **E2 — Highlight capture.** Select text → colour → **Save highlight** (context menu and `Alt+X`,
  Raindrop's Firefox shortcut). Saves the page if it isn't saved yet, and attaches the highlight to
  it.
- **E3 — Highlights on revisit.** The extension remembers your highlights per URL and paints them on
  the page when you open it again. Local to the browser: **no request to Harbor.**
- **E4 — Safari on macOS** (only if E1–E3 earn it). Same folder through the packager, wrapped in a Mac
  app.

**Out:**

- **Any read from Harbor.** No public read path, ever (invariant 5, design §4). The extension cannot
  ask what Harbor knows; anything it shows on a page it stored itself.
- **Syncing highlights between devices.** They reach Harbor through the door (E2) and are readable
  there in the reader (phase 8); repainting another device's browser is not in scope.
- **Safari on iOS.** It has to ship inside an iOS app, testing on a device needs the Apple Developer
  Program ($99/yr), and iOS Safari extensions have no context menus and no `webRequest`. The share
  sheet already covers saving on the phone. Decide it as its own piece of work if the Mac one is loved.
- **A Chrome build or a public store listing.** AMO unlisted signing is enough for one user.
- **Reader-side changes.** Phase 8 owns the reader, its highlight UI and re-anchoring.

## Decisions recorded by this plan

**Two halves, deliberately split.** Raindrop's extension does two jobs: it captures highlights, and it
repaints them on revisit. Only capture needs the server. Repaint keeps a URL → highlights map in
`browser.storage.local` and never calls Harbor — so the write-only Worker stays write-only.

**Its own door token: `extension`.** Same shape as `shortcut`: scope `door` (append-only), stored in
extension storage, created/rotated/revoked in **Settings → Sources and tokens**. Adding it is one value
in `worker/src/admin.ts` `DOORS`, the `Source` enums on both sides, and the label map in
`server/internal/httpapi/doors.go`. The `source` column has no CHECK constraint, so no migration.

**Highlights ride in `/save`, not a new route.** A highlight is a save with a `highlights` array
(`quote`, `prefix`, `suffix`, `ordinal`, `color`, optional `note`). `contracts/save.schema.json` gains
the field; `POST /save` carries it in the job's existing `payload_json`; `contracts/job.schema.json`
exposes it to the potato; the ingest stage inserts into the highlights table. The anchor fields are the
same vocabulary as phase 8's anchor (§8) so a page highlight resolves in the reader by the same rules —
`prefix`, `suffix` and `ordinal` are what a DOM selection can produce, and `text_hash` is stamped later
when Harbor reads the article, since the extension cannot know Harbor's extraction version. A highlight
on a page that isn't saved yet saves the page too: one job, link + highlight. On a page already saved,
the merge rule appends the highlight.

**Permissions are asked in layers.** E1 asks for `activeTab` + host permission for the Worker origin
only. E3 adds the broad "access data on websites" grant, which is the same one Raindrop asks for, and
only when she turns highlight repainting on.

**Zen signing and loading.** Zen installs from AMO like Firefox and can also take unsigned add-ons
with `xpinstall.signatures.required = false`, though sideloading through the profile folder has open
bugs upstream. Default path: **AMO unlisted signing** (`web-ext sign --channel=unlisted`), installed
through the normal add-on flow; `about:debugging` temporary load while developing. The extension uses
`background.scripts` in its manifest, not a service worker — Zen does not run MV3 service workers.

## Deliverables

```
extension/                        the Firefox/Zen extension, Manifest V3, no build step
  manifest.json                    gecko id, permissions, action, options, background.scripts
  background.js                    context menu, POST /save, notifications, repaint toggle
  popup.html/.js/.css              url + title + note, colour picker, save
  options.html/.js                 Worker URL + door token (storage.local), repaint on/off
  content.js                       E2 selection + colour toolbar; E3 repaint from storage
  anchor.js                        quote/prefix/suffix/ordinal from a DOM range (shared with E3)
  test/                            vitest for anchor + payload, fake fetch for /save
worker/src/admin.ts                DOORS += 'extension'
worker/src/types.ts                Source += 'extension'
worker/src/index.ts                enqueueLink carries highlights into payload_json
contracts/save.schema.json         optional highlights array (E2)
contracts/job.schema.json          source enum + highlights (E2)
server/internal/model/enums.go     SourceExtension (E2: ingest maps highlights)
server/internal/httpapi/doors.go   "Browser extension" label
web/src/lib/api.ts                 ItemSource += 'extension'
docs/extension.md                  install, signing, token, what each button does
```

## Tests first

1. `anchor.js`: selection → `{quote, prefix, suffix, ordinal}` on synthetic DOMs — forward and backward
   selection, selection spanning an existing highlight, single word, selection at the start/end of text.
   Same normalisation the reader uses (whitespace collapsed, NFC, smart quotes folded).
2. Payload: link only; note only; link + note; link + highlight; an over-length note or quote is
   refused client-side before the request (the schema caps note at 65536).
3. `POST /save` with `{ "highlights": [...] }`: valid → queued and the job carries them; unknown fields
   still pass; oversize body still 400; a door token without scope `door` still 401 (`worker/test`).
4. `doorSource('extension')` maps and the router walk still passes with the new route untouched.
5. Ingest: a job with highlights creates the item and the highlight rows in one transaction; re-saving
   the same link appends; a highlight with no quote is rejected by validation, not by a crash.
6. Repaint: stored highlights for a URL are painted on a synthetic document; a quote no longer on the
   page is simply not painted (no wrong span — the phase 8 rule).

## Tasks

- [ ] E1: manifest, popup, background save, context menu, notifications, options page, `extension`
      door + enums, `docs/extension.md`.
- [ ] E1: sign unlisted on AMO, install in Zen, save a page and a note, see both as source
      *Browser extension*; break the token and see the error instead of a false success.
- [ ] E2: contract change to `save.schema.json` and `job.schema.json`, Worker pass-through, potato
      ingest into the highlights table, selection toolbar and `Alt+X`.
- [ ] E2: save a highlight on an unsaved page and on a saved page; open the item and see the quote.
- [ ] E3: content script repaint from `storage.local`, on/off switch, toolbar badge count.
- [ ] E4: `xcrun safari-web-extension-packager` on the same folder; test in Safari on the Mac.

## Exit demo

With Zen closed and reopened, select a sentence on a page she has never saved, press `Alt+X`, pick a
colour. The page is saved with the highlight and lands in Harbor with source *Browser extension*.
Reopen the page later: the sentence is painted. Turn off the tailnet and confirm both saving (through
the Worker) and repainting still work.

## Risks

- **The door token lives in browser storage in plaintext**, like the Shortcut's. Accepted: append-only,
  revocable in Settings, one token per browser.
- **API churn.** Firefox and Safari both move extension APIs. Keeping the extension to popup +
  background + content script + storage, with no build step, is the mitigation.
- **Highlights stored twice** — in Harbor's table (E2) and locally (E3) — can disagree if one is
  deleted. E3 is the only reader of the local copy; Harbor is the record. A later "clear local
  highlights" in options is the escape hatch.
