-- What an album is found by besides its name and album artist: its sort
-- name, version and every artist its songs credit, as Navidrome finds a
-- guest's albums. Kept to tell when album_fts needs writing again; the
-- re-read that tags.ReadVersion 2 brings fills it in.
ALTER TABLE album ADD COLUMN search_text TEXT NOT NULL DEFAULT '';
