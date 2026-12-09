-- Phase 4: Telegram retries a webhook until it sees a 200, so the same update can
-- arrive twice. One row per update_id the owner has sent; the unique key is what
-- turns the second delivery into a no-op (docs/plans/04-doors.md, "Dedupe").
--
-- Only the owner's updates are ever recorded here: a stranger's message must not
-- cause a D1 write, so this table cannot be grown by anyone but the owner.
-- The row and its job are inserted in one batch, so a failed job insert cannot
-- leave behind an update id that would make Telegram's retry look like a duplicate.

CREATE TABLE telegram_updates (
  update_id   INTEGER PRIMARY KEY,
  received_at INTEGER NOT NULL
);

CREATE INDEX telegram_updates_old ON telegram_updates(received_at);
