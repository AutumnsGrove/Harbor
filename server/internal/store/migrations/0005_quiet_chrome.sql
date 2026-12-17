-- 0005: the shelf and the quiet hazard (phase 14, plans/14-quiet-chrome.md).
--
-- Space groups are the headings on the Spaces list and the desktop drawer, named
-- by the person. A Space carries an icon key ('' = folder fallback). A failed
-- save can be dismissed from Needs attention without changing its state.
CREATE TABLE space_groups (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  position   INTEGER NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

ALTER TABLE spaces ADD COLUMN icon TEXT NOT NULL DEFAULT '';
ALTER TABLE spaces ADD COLUMN group_id TEXT REFERENCES space_groups(id) ON DELETE SET NULL;
ALTER TABLE items ADD COLUMN attention_dismissed_at DATETIME;

-- Every existing Space lands in one default group so the shelf opens populated;
-- the name is the owner's to change.
INSERT INTO space_groups (id, name, position) VALUES ('spaces', 'Spaces', 0);
UPDATE spaces SET group_id = 'spaces';
