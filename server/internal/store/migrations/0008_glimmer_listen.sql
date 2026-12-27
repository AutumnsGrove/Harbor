-- 0008: the reader's Listen control.
--
-- One link row per item remembers which Glimmer document holds the item's
-- normalised reader text. text_hash is Harbor's anchor.TextHash of that text:
-- when a re-extraction changes the text the hash no longer matches and the next
-- Listen resolves the new document. Glimmer owns the narration; this row is
-- only the remembered association, so losing it costs one idempotent request.
CREATE TABLE glimmer_links (
  item_id    TEXT PRIMARY KEY REFERENCES items(id) ON DELETE CASCADE,
  doc_id     TEXT NOT NULL,
  text_hash  TEXT NOT NULL,
  updated_at DATETIME NOT NULL
);
