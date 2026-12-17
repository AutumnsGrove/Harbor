-- 0006: the eight painted cover feels (phase 15, plans/15-something-to-look-at.md).
--
-- '' means the seeded fallback draws. A stored key is the feel question's pick,
-- or a person's choice on the item page; enrichment never overwrites it.
ALTER TABLE items ADD COLUMN cover_feel TEXT NOT NULL DEFAULT '';
