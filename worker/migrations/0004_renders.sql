-- Phase 11: Worker-rendered archive bytes written straight to R2 (design.md §11).
--
-- The potato's SQLite `archives` table is the authoritative per-item record.
-- These rows are transient: each is the proof that a key under `archives/` was
-- written by this Worker, so `/presign` can sign it and the orphan sweep can
-- keep it. One row per artifact key; a re-render of the same item+kind updates
-- the row because the key scheme is fixed (`archives/<item-id>/<kind>`).
CREATE TABLE renders (
  r2_key     TEXT PRIMARY KEY,              -- archives/<item-id>/<html|screenshot|pdf>
  item_id    TEXT NOT NULL,
  kind       TEXT NOT NULL CHECK (kind IN ('html', 'screenshot', 'pdf')),
  url        TEXT NOT NULL,
  sha256     TEXT NOT NULL,                 -- hex digest of the bytes in R2
  bytes      INTEGER NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE INDEX renders_item ON renders(item_id);

-- Browser time spent per UTC day, in milliseconds, from the Worker's own
-- session launch-to-close timing (S4: 2.9–4.9 s per page). `total_ms` is every
-- render; `scheduled_ms` is the link-checker/backfill share, which stops at
-- 75% of the free plan's 600 s allowance (450 s) so the rest is headroom for
-- new saves. Those renders are never blocked by the scheduled line.
CREATE TABLE browser_usage (
  day          TEXT PRIMARY KEY,            -- YYYY-MM-DD (UTC)
  scheduled_ms INTEGER NOT NULL DEFAULT 0,
  total_ms     INTEGER NOT NULL DEFAULT 0,
  updated_at   INTEGER NOT NULL
);
