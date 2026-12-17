-- Hard-delete cleanup that has to outlive the request that started it (phase 9).
-- A purge commits the row deletion and the local path / R2 key in one
-- transaction; the files are removed afterwards and the row is only cleared
-- when the removal actually succeeded, so a failed or cancelled cleanup is
-- retried on the next purge pass instead of leaking the object forever.
CREATE TABLE cleanup_queue (
  kind       TEXT NOT NULL,              -- local|r2
  ref        TEXT NOT NULL,              -- local_path or r2 key
  created_at TEXT NOT NULL,
  PRIMARY KEY (kind, ref)
);
