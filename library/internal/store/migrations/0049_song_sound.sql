-- What AcoustID knows each song's sound as (internal/store/sound.go), so that
-- a song heard once need not be heard again to match it, and its id can go
-- into the tags. For as long as the song has the length it was heard with.
CREATE TABLE song_sound (
    song_id  TEXT    PRIMARY KEY REFERENCES song (id) ON DELETE CASCADE,
    duration REAL    NOT NULL,
    acoustid TEXT    NOT NULL,
    sure     INTEGER NOT NULL,
    -- the recordings filed under it, as connect tells them
    songs    TEXT    NOT NULL,
    heard_at INTEGER NOT NULL
);

-- The checks so far kept only their verdicts, which hold until the songs are
-- heard once more.
UPDATE sound_check SET again = 1 WHERE verdict IN ('same', 'other', 'unsure');
