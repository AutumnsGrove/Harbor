# Phase 18 — The notebook export: Harbor's half of the shared markdown shape

**Status:** ✅ built and deployed 2026-12-30 — PRs #199 (the export), #200 (reader markdown only), #201 (titles fit the door); live on `r637.6cec16d` ·
**Design refs:** ink's `docs/EXPORT.md` (the shared shape) and `docs/INGEST.md` (the door), ink D41/D122 ·
**Depends on:** phase 12a (`harbor export`, `store.ExportLibrary`) ·
**Gate:** none · **Est:** a day

## Goal

Harbor's library is hers, and the notebook (Inky Letters) is where her writing lives. This phase adds
the one adapter ink's `docs/EXPORT.md` asks every app for: the library rendered as **one markdown note
per item** under `Literature/Harbor/` (things read, listened to or watched) or
`Saved/<kind-slug>/` (everything else), in the shared frontmatter and marked-section shape, so the
notebook's ingest door can take it the way it took Glimmer's books. Harbor keeps its own export
contract as it is; the notebook shape is a second format on the same command.

## Scope

In:

1. **A pure renderer, `server/internal/notebook`.** `Notes(library)` turns the rows from
   `store.ExportLibrary` into notes — path, title, body, metadata, exact file bytes. No SQL, no
   network, no clock (the caller passes the time). Deterministic: items in `seq` order, so two
   exports of an unchanged library are byte-identical.
2. **Folders and paths.** `Literature/Harbor/<slug>.md` for `article`, `book`, `paper`, `podcast`,
   `video`, `movie`; `Saved/<kind-slug>/<slug>.md` for every other kind, where the slug is the kind
   with runs outside `a-z0-9` collapsed to `-`, at most 40 characters, `other` when nothing is left.
   The file stem is a slug of the title (at most 80 characters, `untitled` when nothing is left);
   within a folder a stem that collides with an earlier item appends the first eight characters of
   the id, then the whole id, case-insensitively. `seq` never changes, so a path is stable once
   assigned and stays the item's identity at the door.
3. **Frontmatter** in the shared fixed order — `title`, `aliases`, `created`, `updated`, `tags`
   (canonical names, sorted), `source_app: harbor`, `source_id` (the item's uuid), `source_url` (the
   canonical URL; absent for a note), `kind`, `deleted` (`true` only when soft-deleted),
   `export_version: 1` — then Harbor's own key, `harbor_saved_at`. Strings double-quoted, lists
   inline, exactly as the door composes them.
4. **Marked sections**, only the non-empty ones, in this order: `summary` (the model's), `notes`
   (her own note on the item), `content` (the reader's markdown only — never the extracted text,
   which for a video page is raw page script), `highlights` (each quote as a blockquote, an `<!-- hl id=… color=… -->` comment, and the
   annotation paragraph when there is one; `stale=true` on a detached mark). Any line inside a
   section that would read as a marker has its `<` written `&lt;` so it renders the same and never
   breaks the block.
5. **The 1 MiB note cap.** The door refuses a composed note over 1 MiB. When a note would exceed it
   — a handful of very long articles — the note is written without its `content` section rather
   than with its text mangled.
6. **`WriteDir(dir, notes, appVersion, now)`.** A new or empty directory only; a staging directory
   beside it renamed into place only when every file is written; `manifest.json` with each file's
   bytes and sha256, the app version and the export time. The same guarantees as phase 12a's export.
7. **`Push(ctx, client, baseURL, token, notes)`.** One `POST /api/ingest` per note with `path`,
   `title`, `body` and `metadata`, `Authorization: Bearer` from `HARBOR_INGEST_TOKEN` (the token
   minted for harbor in the notebook, `ink ingest-token mint harbor`), URL from `HARBOR_INGEST_URL`
   (default `http://127.0.0.1:8902`). A 401 stops the run; a 409 leaves the note untouched and is
   reported per item. The token is never printed, logged or put in an error.
8. **CLI.** `--format notebook` on `harbor export`; `--push` sends the same notes without writing
   files (`--out` is then optional); both together does both. `docs/export.md` gains the format and
   the two env names.

Out: transcripts, media and archive blobs (v1 of the shared shape is text only), Spaces (the door
has no vocabulary for them yet), and any change to `library.json`, `markdown/`, `bookmarks.html` or
the existing `--format` values. Push is an explicit flag: the no-network guarantee holds for every
file the export writes, and the push half is the one call that needs the notebook.

## Design

- **One renderer, two outputs.** The pushed note and the staged file are the same bytes, as in
  Glimmer's `internal/notebook`. The local frontmatter renderer mirrors the door's composition
  order so the staged tree opens the way the vault does.
- **Ownership stays hers.** Only the marked regions Harbor writes can be replaced on a re-send;
  text around them and frontmatter keys Harbor does not own are hers. If she edited a marked region
  in the notebook since the last send, the door answers 409 and nothing is written.
- **Path is identity.** A re-export of a changed item sends the same path (slug of the title and the
  id are both stable; a retitle moves the path, and the door treats the new path as a new note,
  which is the shared contract's own rule — the id in the frontmatter is the identity).
- **Escaping is the only transform on her words.** Text is never reflowed, linked or trimmed beyond
  the empty-section rule.

## Tests first

1. Golden notes: an article under `Literature/Harbor/`, a recipe under `Saved/recipe/`, a deleted
   note with no URL, a video with highlights (one detached, one with an annotation) — full bytes.
2. Fuzz/rapid: a **regression test proving `<!-- /app -->` and `<!-- app:harbor … -->` in item text are
   escaped** and the marker invariant holds under random quoting; missing URL, soft-deleted item,
   empty title.
3. Slug, kind-slug and collision cases (two same titles in one folder, a title that collides only
   case-insensitively, a title with no ASCII, a kind with no usable characters).
4. The size rule: a note over the cap drops `content` and keeps the rest.
5. `WriteDir`: refuses a non-empty directory; writes a manifest whose sha256 matches; leaves nothing
   behind when a write fails mid-way; the manifest never lists itself.
6. `Push` against `httptest`: created/updated/unchanged reported per item; 409 reported and the run
   continues; 401 stops the run and the rest are reported as not attempted; no token in any output.
7. CLI: `--format notebook` writes the same files as `WriteDir`; `--push` without `--out` is
   accepted; neither `--out` nor `--push` is refused.

## Tasks

- [x] `server/internal/notebook`: notes, frontmatter, sections, slugs, size rule, with tests.
- [x] `WriteDir` + `Push`, with tests.
- [x] `harbor export --format notebook` and `--push` in `server/cmd/harbor/export.go`.
- [x] `docs/export.md`: the notebook format and its two env names; `docs/plans/README.md` row.
- [x] `docs/open-questions.md` Q1–Q6: the calls and why.
- [x] Deploy, wire the token, stage an export, push the real library (ink's and homelab's docs updated
      as built).

## Exit demo

Ran on the potato 2026-12-30 from a snapshot copy of `pre-update.db` in `~/harbor-nb-stage/`:
`harbor export --out /out/nb --format notebook` rendered 1,500 notes (18.1 MiB, largest 1,028,688 bytes
under the door's 1 MiB cap; 936 with `content`, 1,295 `summary`, 383 `notes`, 98 `highlights`, no
extracted-text fallback). `harbor export --format notebook --push` (a one-off `docker run --network
host --env-file ~/Harbor/.env`) first created 1,496 and was refused 4 `title_too_long` (#201); after that
deploy 4 were `created` and 1,496 `unchanged`, and a third run answered all 1,500 `unchanged`. The vault
holds 1,265 notes under `Literature/Harbor/` and 235 under `Saved/` (product 211, image 11, recipe 5,
tweet 3, place 3, note 2), attributed `ingest:harbor`. The token is `HARBOR_INGEST_TOKEN` in
`~/Harbor/.env` beside `HARBOR_INGEST_URL=http://127.0.0.1:8902`.

## Risks

- **The door's 1 MiB cap** drops the `content` section of any note it would push over 1 MiB; the note
  still carries summary, notes and highlights. One or two items in the live library are affected.
- **Volume.** 1,500 notes is a bigger first push than Glimmer's six; the door takes one request per
  note, so a run is ~1,500 requests on loopback. A snapshot is used, so Harbor's live DB is read-only.
- **Two copies of the frontmatter rules** (Harbor's renderer and the door's composer) can drift;
  the golden test cites ink's `docs/EXPORT.md` and the door answers `unchanged` on a re-send only
  when they agree.
