-- The pictures besides the cover that a change took out with it, or an undo put
-- back: a list of {id, type, description}, id as in cover_before.
ALTER TABLE tag_change_file ADD COLUMN cover_more TEXT NOT NULL DEFAULT '[]';
