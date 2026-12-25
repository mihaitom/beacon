-- Whether the run listens to the songs too (internal/tagbulk): '' for not,
-- 'known' to go by the AcoustIDs the files have, 'all' to hear each anew.
ALTER TABLE tag_bulk ADD COLUMN listen TEXT NOT NULL DEFAULT '';
