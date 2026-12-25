-- What each song sounds like, against what its tags say
-- (internal/soundcheck). Held against the tags and the length it was judged
-- with, not the file's time: measuring the loudness writes into every file
-- and changes neither.
CREATE TABLE sound_check (
    song_id      TEXT    PRIMARY KEY REFERENCES song (id) ON DELETE CASCADE,
    title        TEXT    NOT NULL,
    artist       TEXT    NOT NULL,
    duration     REAL    NOT NULL,
    -- same, other, unknown, unsure or unreadable
    verdict      TEXT    NOT NULL,
    heard_title  TEXT    NOT NULL DEFAULT '',
    heard_artist TEXT    NOT NULL DEFAULT '',
    -- the administrator says the tags are right
    accepted     INTEGER NOT NULL DEFAULT 0,
    -- to be heard anew
    again        INTEGER NOT NULL DEFAULT 0,
    checked_at   INTEGER NOT NULL
);

-- There while a check runs, so that a restart goes on with it.
CREATE TABLE sound_check_run (
    id INTEGER PRIMARY KEY CHECK (id = 1)
);
