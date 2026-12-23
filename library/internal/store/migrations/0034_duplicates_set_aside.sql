-- The song of a resolved duplicate is where its file went, so that its old
-- path is free for the copy kept. Those resolved earlier are known as long
-- as their file is in the trash.
UPDATE OR IGNORE song SET path = '.beacon-duplicates/' || path
WHERE missing = 1 AND deleted_at = 0 AND path NOT LIKE '.beacon-duplicates/%'
    AND id IN (SELECT song_id FROM trash_file WHERE kind = 'duplicate' AND main = 1);
