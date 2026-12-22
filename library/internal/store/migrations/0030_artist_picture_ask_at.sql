-- When to ask for an artist's picture again: how long an answer holds
-- depends on what it was, and a question nobody answered waits as well.
ALTER TABLE artist_fanart ADD COLUMN ask_at INTEGER NOT NULL DEFAULT 0;
UPDATE artist_fanart SET ask_at = fetched_at + CASE WHEN image_url = '' THEN 7 ELSE 30 END * 86400
    WHERE fetched_at != 0;
