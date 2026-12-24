-- 0043 left out the attempts of the run there is that failed: its albums do
-- not name them. They wrote no file, and are known by name and time.
UPDATE tag_change SET batch = (SELECT id FROM tag_bulk LIMIT 1)
WHERE batch = '' AND kind = 'save' AND state = 'failed'
    AND created_at >= (SELECT created_at FROM tag_bulk LIMIT 1)
    AND name IN (SELECT json_extract(shown, '$.name') FROM tag_bulk_album)
    AND NOT EXISTS (SELECT 1 FROM tag_change_file f WHERE f.change_id = tag_change.id);
