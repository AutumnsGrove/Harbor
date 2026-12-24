-- 0011: the classifier's paywall flag (phase 11 badge, phase 15 classification).
--
-- Nova's classify answer already carries `paywalled`; the item page and card
-- badge it now that phase 11 shows paywalls as amber badges, not errors.
ALTER TABLE items ADD COLUMN paywalled INTEGER NOT NULL DEFAULT 0;
