-- Smart playlists: their rules (Navidrome's JSON, kept as it came; NULL
-- for a playlist of chosen songs) and when their songs were last worked
-- out from them, in Unix milliseconds. Their songs are kept in
-- playlist_song like any playlist's, so every query reads them alike.

ALTER TABLE playlist ADD COLUMN rules TEXT;
ALTER TABLE playlist ADD COLUMN evaluated_at INTEGER;
