-- Phase 11 churn guard (plans/11): the normalised content hash of each
-- rendered HTML archive. Per-render volatile tokens (mermaid diagram ids,
-- CSP nonces, long numeric id suffixes) are masked before hashing, so an
-- unchanged page with generated ids does not look changed on every render.
ALTER TABLE renders ADD COLUMN content_hash TEXT NOT NULL DEFAULT '';
