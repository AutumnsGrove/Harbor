-- 0007: edit any field of a saved item (phase 16, plans/16-edit-an-item.md).
--
-- edited_fields is the set of fields a person has changed by hand, comma
-- separated and sorted; enrichment and re-save skip them (store/edited.go).
-- cover_source says whose picture the card wears: '' or 'page' is the page's own
-- og:image, 'custom' is cover_key (an uploaded image or a pasted URL, held in
-- the cover store), 'none' is the painted fallback.
ALTER TABLE items ADD COLUMN edited_fields TEXT NOT NULL DEFAULT '';
ALTER TABLE items ADD COLUMN cover_source TEXT NOT NULL DEFAULT '';
ALTER TABLE items ADD COLUMN cover_key TEXT NOT NULL DEFAULT '';
