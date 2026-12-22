-- Who made an artist's picture and under which licence, as JSON, where it is
-- from Wikimedia Commons (connect's core/commons.py). Artists without a
-- picture are asked about again now that there is another place to look.
ALTER TABLE artist_fanart ADD COLUMN credit TEXT NOT NULL DEFAULT '';
UPDATE artist_fanart SET fetched_at = 0 WHERE image_url = '';
