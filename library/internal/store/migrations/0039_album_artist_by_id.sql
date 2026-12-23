-- Which of a song's artists the album artist's first MusicBrainz id belongs
-- to, "" where it does not say (tags.MainArtist). Known once a file is read
-- again, which tags.ReadVersion sees to.
ALTER TABLE song ADD COLUMN album_artist_by_id TEXT NOT NULL DEFAULT '';
