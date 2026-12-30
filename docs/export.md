# The export contract

`harbor export --out DIR` writes the library as files that outlive the application
([plans/12a](plans/12-durability.md)). This file is the contract: field names here are the format, and a
restore reads them.

```bash
harbor export --out ./harbor-export-20261122                  # every format
harbor export --out ./harbor-export-20261122 --include-media   # plus media/<sha256>
harbor export --out ./harbor-export-20261122 --format json     # the restorable copy only
```

`--format` takes `all` (default), `json`, `markdown`, `netscape`, `notebook`, or a comma-separated
list. `md` and `html` are accepted as aliases. `notebook` is its own tree with its own manifest, so it
is given alone (see [The notebook export](#the-notebook-export---format-notebook)); `--push` sends
that format to the notebook's ingest door and needs nothing else.

**Guarantees**, in the order they matter:

1. **No network.** No Worker, no R2, no model. It reads SQLite and, with `--include-media`, the media
   directory. An export that needs anything else is not an export.
2. **Everything.** Soft-deleted items are included: "Recently deleted" is still the library.
   Embeddings are not: they are regenerated from text, and exporting them would imply they are the
   copy worth keeping.
3. **Deterministic.** Two exports of an unchanged library are byte-identical — stable ordering
   (item `seq`, tag name, `space` id, request order for highlights, `sha256` for media), fixed
   timestamps from the database, no wall-clock except `exported_at`. A diff between two exports means
   the library changed.
4. **Verified.** `manifest.json` carries the byte count and sha256 of every other file. The manifest
   never lists itself. A media blob that does not hash to its own content address fails the export,
   because copying it would put corrupt bytes under a name the manifest then vouches for.
5. **New copy only.** `--out` must be a new or empty directory. Exporting on top of yesterday's copy
   would leave neither version intact. The one directory it will not write into is the current one
   (`.`): the export has to replace its destination, and replacing the directory a shell is sitting in
   would leave that shell in a deleted inode, so it says so instead.
6. **All or nothing.** The export is built in a staging directory beside the destination and renamed
   into place only when every file is written. A failure — a missing or corrupt blob, a full disk —
   leaves nothing behind, so the retry into the same `--out` is never refused for debris.

## What is written

```
DIR/
  library.json              every item, its tags, Spaces, highlights, media rows
  markdown/0001-slug.md     one file per item, readable in any editor
  bookmarks.html            Netscape: importable into any browser or tool
  manifest.json             counts, per-file bytes and sha256, app and schema version
  media/<sha256>            originals by content address, when --include-media
```

The numeric prefix is the item's position in the export, so two items with the same title never
collide and no slug has to be invented twice. A title with no ASCII letters or digits (or none at all)
becomes `untitled`.

`manifest.json`:

| Field | Meaning |
|---|---|
| `export_version` | the contract version; adding fields keeps it, renaming bumps it |
| `app_version` | the Harbor build that wrote it (`r<count>.<sha>`) |
| `schema_version` | the highest applied migration, so a restore can refuse a file it cannot read |
| `exported_at` | RFC 3339 UTC |
| `counts` | items, tags, spaces, highlights, media |
| `files` | `path` (slash-separated, relative to `DIR`), `bytes`, `sha256` |

`library.json`:

| Field | Meaning |
|---|---|
| `export_version`, `app_version`, `schema_version`, `exported_at`, `counts` | as above |
| `spaces[]` | `id`, `slug` (system Spaces only), `name`, `kind` (`auto`/`saved`/`manual`), `rule` (raw JSON), `created_at` |
| `items[].id` | the public id (a UUID); the key a restore matches on |
| `items[].url` | the canonical URL, `null` for a note |
| `items[].url_original` | exactly what was saved, before canonicalisation |
| `items[].title`, `note`, `summary` | the owner's and the model's words, as stored |
| `items[].kind`, `kind_source` | one of the twelve kinds; `manual` once the owner has edited it |
| `items[].source`, `import_ref` | where the save came from; the Raindrop id or bookmark path, for re-import |
| `items[].created_at`, `saved_at`, `updated_at`, `deleted_at` | three clocks, RFC 3339 UTC; `deleted_at` present only when soft-deleted |
| `items[].tags[]` | canonical tag names, sorted |
| `items[].spaces[]` | `id` and `name` per Space. A restore matches on the **id**: `spaces.name` is not unique in the schema, so two Spaces called "Recipes" would otherwise be indistinguishable; the name is there so the file reads without joining |
| `items[].details`, `og` | raw JSON from extraction and JSON-LD (`{ }` when empty) |
| `items[].content_text`, `content_md` | the extracted text and the reader's Markdown |
| `items[].transcript` | `text`, `lang`, `state`; absent for items without one |
| `items[].highlights[]` | `id`, `quote`, `note`, `color`, `anchor` (raw JSON), `detached`, `created_at` |
| `items[].media[]` | `id`, `kind`, `filename`, `content_type`, `bytes`, `sha256`, `width`, `height`, `path` (relative to `data/media`) |

Empty arrays are written as `[]`, never `null`, so a consumer does not need to distinguish them.

## Changing it

- **Adding** a field is backwards-compatible: keep `export_version`.
- **Renaming or removing** one is a breaking change: bump `export_version`, and say in
  [plans/12](plans/12-durability.md) what a reader of the old version should do.
- The golden files in `server/internal/export/testdata/golden/` are the test. Regenerate with
  `go test ./server/internal/export -update` and **read the diff** before committing it — a golden
  that changes without a matching code change is a bug, not an update.

## Markdown

One file per item:

- **Front-matter** between `---` lines. Keys: `title`, `url` (absent for a note), `url_original`,
  `kind`, `kind_source`, `source`, `created_at`, `saved_at`, `updated_at`, `deleted_at` (only when
  soft-deleted), `tags`, `spaces`. Values are **JSON scalars**, which are also valid YAML scalars —
  one escaping rule for quotes, colons, newlines and unicode, rather than a hand-rolled YAML writer
  that gets them wrong.
- **Body**: the title as `#`, the summary as a blockquote, `## Note`, `## Content` (the reader's
  Markdown, falling back to extracted text), `## Transcript` when there is one, `## Highlights` with
  each quote as a blockquote and its annotation as the paragraph beneath, and `## Media` with
  relative `../media/<sha256>` references so the tree opens as a folder.

## bookmarks.html

Netscape's format, which every browser imports and phase 5's importer reads. It carries **live items
with a URL only**: a note has no bookmark, and a soft-deleted item is not something to hand a browser.
`library.json` is the complete copy; this file is the readable one.

- `<DT><A HREF ADD_DATE TAGS>` per item; `ADD_DATE` is `saved_at` in unix seconds.
- Folders come from the item's **first manual Space**; everything else sits at the top level.
- Titles, URLs, tags and folder names are HTML-escaped.

## The notebook export (`--format notebook`)

Harbor's half of the shared markdown shape the notebook (Inky Letters) takes at `POST /api/ingest`
(ink's `docs/EXPORT.md` and `docs/INGEST.md`; [plans/18](plans/18-the-notebook-export.md)). It is a
separate format with its own tree and its own `manifest.json`, so it is given alone (`--format
notebook`) and is not part of `all`.

```bash
harbor export --out ./nb --format notebook            # write the notes and manifest.json (no network)
harbor export --format notebook --push                # send every item to the ingest door
harbor export --out ./nb --format notebook --push     # both, the same rendered notes
```

- **One note per item**, `Literature/Harbor/<slug>.md` for things read, listened to or watched
  (`article`, `book`, `paper`, `podcast`, `video`, `movie`) and `Saved/<kind-slug>/<slug>.md` for
  every other kind (the slug at most 40 characters, `other` when nothing is left). The file stem is a
  slug of the title (at most 80 characters, `untitled` when nothing is left); a name that collides
  inside a folder appends the item's short id. Items are ordered by `seq`, so two exports of an
  unchanged library are byte-identical.
- **Title**: the item's title with whitespace and control characters collapsed to single spaces, at most
  200 characters (the ingest door's cap), `Untitled` when nothing is left.
- **Frontmatter** in the shared fixed key order — `title`, `aliases`, `created`, `updated`, `tags`,
  `source_app` (`harbor`), `source_id`, `source_url` (when the item has a link), `kind`, `deleted`,
  `export_version` — then `harbor_saved_at`. Soft-deleted items are included with `deleted: true`.
- **Marked sections** the notebook may replace, and nothing else: `summary`, `notes` (the item's
  note), `content` (the reader's markdown only — never the extracted text, which for a video page is
  raw page script) and `highlights`
  (quote blockquotes with their `hl` id/colour comment; a detached mark carries `stale=true`). An
  empty section is left out; a line of a page's words that would read as a marker is written with
  `&lt;!--`. Text outside the markers and frontmatter keys Harbor does not own are the notebook's.
- **The 1 MiB cap.** A note that would exceed the ingest door's cap is written without its `content`
  section rather than truncated or refused.
- **`--push`** posts each note to `HARBOR_INGEST_URL` (default `http://127.0.0.1:8902`) with
  `Authorization: Bearer $HARBOR_INGEST_TOKEN`, the token minted for harbor in the notebook
  (`ink ingest-token mint harbor`). It lives in `~/Harbor/.env`; it is never printed, logged or put
  in an error. A 409 (a marked section edited in the notebook) is reported per item and the run
  continues; a 401 stops the run. No other export format ever touches the network.

The manifest lists each note's bytes and sha256, the app version and the export time, as in every
other format.

## Not here yet

The export → import round-trip (`plans/12` test 2) needs the importer phase 5 builds, so it lands
there, reading this Netscape file and `library.json`. Until then the contract is held by the golden
tree and the manifest.
