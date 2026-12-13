-- The rest of what connect keeps of a play, taken from the kept copy: its
-- cover as the API names it ("al-<album>_<version>", never the album id),
-- its first artist, its first genre.
ALTER TABLE duplicate_resolution ADD COLUMN cover_art_id TEXT NOT NULL DEFAULT '';
ALTER TABLE duplicate_resolution ADD COLUMN artist_id    TEXT NOT NULL DEFAULT '';
ALTER TABLE duplicate_resolution ADD COLUMN genre        TEXT NOT NULL DEFAULT '';
