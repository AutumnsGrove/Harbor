-- 0010: the link checker's comparison baseline (phase 11, plans/11).
--
-- items.content_text is owned by enrichment; the checker compares each fetched
-- page's extracted text against the last text it actually observed here, so a
-- page that changed once is re-rendered once rather than on every 7-day recheck.
ALTER TABLE items ADD COLUMN last_text_hash TEXT NOT NULL DEFAULT '';
