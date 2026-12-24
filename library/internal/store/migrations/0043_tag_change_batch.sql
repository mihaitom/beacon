-- The run of many albums (tag_bulk) a change was made by, '' for one made
-- singly: the history shows a run as one entry. Not a reference, as the run
-- is forgotten before its changes are.
ALTER TABLE tag_change ADD COLUMN batch TEXT NOT NULL DEFAULT '';
CREATE INDEX tag_change_batch ON tag_change (batch);
-- What the run there is has written so far.
UPDATE tag_change SET batch = (SELECT id FROM tag_bulk LIMIT 1)
WHERE EXISTS (SELECT 1 FROM tag_bulk) AND id IN (
    SELECT json_extract(shown, '$.changeId') FROM tag_bulk_album
    UNION SELECT e.value FROM tag_bulk_album a, json_each(a.shown, '$.earlier') e);
