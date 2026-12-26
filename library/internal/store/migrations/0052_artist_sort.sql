-- The songs of one artist being put onto the albums they belong on
-- (internal/sorting). One run at a time, kept until it is discarded.
CREATE TABLE artist_sort (
    id         TEXT    PRIMARY KEY,
    created_at INTEGER NOT NULL,
    -- JSON: the artist, the options, what is under way
    shown      TEXT    NOT NULL
);
CREATE TABLE artist_sort_song (
    -- no reference: a scan may take the song away meanwhile
    song_id  TEXT    PRIMARY KEY,
    position INTEGER NOT NULL,
    -- JSON: the song as the page shows it
    shown    TEXT    NOT NULL
);
