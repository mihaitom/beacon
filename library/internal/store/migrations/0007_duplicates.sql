-- What the last duplicate search found, kept until the next one replaces
-- it: groups of songs, each with the copy the search would keep. Nothing
-- is moved by a search; resolving a group does that, one at a time.

CREATE TABLE duplicate_group (
    id        TEXT    PRIMARY KEY,
    -- the search's order: by kind, then as found
    position  INTEGER NOT NULL,
    -- exact (the same file), audio (the same recording), tags (the same
    -- artist, title and length)
    kind      TEXT    NOT NULL CHECK (kind IN ('exact', 'audio', 'tags')),
    suggested TEXT    NOT NULL
);

CREATE TABLE duplicate_song (
    group_id TEXT    NOT NULL REFERENCES duplicate_group (id) ON DELETE CASCADE,
    song_id  TEXT    NOT NULL,
    position INTEGER NOT NULL,
    PRIMARY KEY (group_id, song_id)
);

CREATE INDEX duplicate_song_by_song ON duplicate_song (song_id);

-- When the last search ended; no row before the first.
CREATE TABLE duplicate_search (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    finished_at INTEGER NOT NULL
);
