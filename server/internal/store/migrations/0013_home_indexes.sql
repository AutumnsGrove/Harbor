-- 0013: the home screen without the article text.
--
-- A row keeps its columns in table order and spills past one page into a chain,
-- so reading anything declared after content_text (state, deleted_at, every
-- column a later ALTER adds) walks the whole article first. On a real library
-- that made each count on the home screen a read of the entire table: 160 MB,
-- several seconds from the potato's disk. These three indexes answer Home on
-- their own. They hold no new facts and can be dropped and rebuilt.

-- Counts and Needs attention.
CREATE INDEX items_live_state ON items(state, saved_at, attention_dismissed_at) WHERE deleted_at IS NULL;

-- Recently deleted, and what a Space's count leaves out.
CREATE INDEX items_deleted ON items(saved_at, id) WHERE deleted_at IS NOT NULL;

-- A card: every column except content_text, content_md and transcript_text.
-- cardColumns (store/cards.go) reads it, and a column added to items has to be
-- added here (drop and recreate in the new migration) before a card can show it.
CREATE INDEX items_card ON items(
	seq, id, url, url_original, title, note, kind, kind_source, summary,
	details_json, og_json, tags_text, source, import_ref,
	state, priority, attempts, next_attempt_at, last_error, prompt_version,
	extract_version, extract_error, enriched_at, transcript_state,
	transcript_lang, transcript_fetched_at, link_status, last_checked_at, deleted_at,
	created_at, saved_at, updated_at, attention_dismissed_at, cover_feel,
	edited_fields, cover_source, cover_key, queue_mode, last_text_hash, paywalled
);
