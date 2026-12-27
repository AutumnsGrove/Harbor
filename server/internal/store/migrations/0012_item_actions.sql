-- Phase 17: an explicit fetch/summarize from the item page carries its mode to
-- the enrichment loop; '' is the ordinary read.
ALTER TABLE items ADD COLUMN queue_mode TEXT NOT NULL DEFAULT '';
