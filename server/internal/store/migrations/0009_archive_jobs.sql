-- 0009: the archive render queue (phase 11, plans/11).
--
-- One job per item. New saves and re-saves queue with scheduled=0 (priority);
-- the library backfill and the link checker's re-renders queue with scheduled=1
-- and share the Worker's 450 s/day scheduled browser budget, so scheduled work
-- never blocks a new save. The archive bytes live in R2; the `archives` row is
-- written when a render returns and stays the authoritative record.
CREATE TABLE archive_jobs (
  item_id         TEXT PRIMARY KEY REFERENCES items(id) ON DELETE CASCADE,
  state           TEXT NOT NULL DEFAULT 'queued', -- queued|done|parked
  attempts        INTEGER NOT NULL DEFAULT 0,
  next_attempt_at DATETIME,
  scheduled       INTEGER NOT NULL DEFAULT 0,
  generation      INTEGER NOT NULL DEFAULT 0, -- bumped on every requeue; guards in-flight results
  last_error      TEXT NOT NULL DEFAULT '',
  created_at      DATETIME NOT NULL,
  updated_at      DATETIME NOT NULL
);

CREATE INDEX archive_jobs_due ON archive_jobs(state, next_attempt_at);

-- Per-kind sizes let a partial retry merge the new artifact without losing the
-- bytes of a key kept from an earlier attempt; `archives.bytes` is their sum.
ALTER TABLE archives ADD COLUMN html_bytes INTEGER NOT NULL DEFAULT 0;
ALTER TABLE archives ADD COLUMN screenshot_bytes INTEGER NOT NULL DEFAULT 0;
ALTER TABLE archives ADD COLUMN pdf_bytes INTEGER NOT NULL DEFAULT 0;

-- Which artifacts this archive cycle has produced. A requeued job resets both,
-- so completion never inherits the previous archive's keys after a re-save,
-- URL edit or re-archive; a partial retry within the same cycle keeps them.
ALTER TABLE archive_jobs ADD COLUMN html_rendered INTEGER NOT NULL DEFAULT 0;
ALTER TABLE archive_jobs ADD COLUMN screenshot_rendered INTEGER NOT NULL DEFAULT 0;
