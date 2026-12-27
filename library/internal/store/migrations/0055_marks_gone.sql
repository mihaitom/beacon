-- Albums and artists whose songs all moved on, with what the accounts had
-- said about them, so that one which comes back, by an undo for example, is
-- what it was (internal/store/marksgone.go). Takes the place of album_gone,
-- which knew only albums that became part of another.
CREATE TABLE mark_gone (
    item_type  TEXT    NOT NULL CHECK (item_type IN ('album', 'artist')),
    item_id    TEXT    NOT NULL,
    -- An album's; an artist is every library's.
    library_id INTEGER REFERENCES library (id) ON DELETE CASCADE,
    key        TEXT    NOT NULL,
    -- What its marks went to, '' for nothing.
    into_id    TEXT    NOT NULL,
    gone_at    INTEGER NOT NULL,
    PRIMARY KEY (item_type, item_id)
);
CREATE UNIQUE INDEX mark_gone_by_key ON mark_gone (item_type, coalesce(library_id, 0), key);

-- What each account had said about it, and about the other one before.
CREATE TABLE mark_gone_by (
    item_type  TEXT    NOT NULL,
    item_id    TEXT    NOT NULL,
    user_id    TEXT    NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    starred_at INTEGER,
    rating     INTEGER NOT NULL,
    play_count INTEGER NOT NULL,
    played_at  INTEGER,
    into_starred_at INTEGER,
    into_rating     INTEGER NOT NULL,
    into_played_at  INTEGER,
    PRIMARY KEY (item_type, item_id, user_id),
    FOREIGN KEY (item_type, item_id) REFERENCES mark_gone (item_type, item_id) ON DELETE CASCADE
);

INSERT INTO mark_gone (item_type, item_id, library_id, key, into_id, gone_at)
    SELECT 'album', album_id, library_id, key, into_id, gone_at FROM album_gone;
INSERT INTO mark_gone_by (item_type, item_id, user_id, starred_at, rating, play_count, played_at,
        into_starred_at, into_rating, into_played_at)
    SELECT 'album', album_id, user_id, starred_at, rating, play_count, played_at,
        into_starred_at, into_rating, into_played_at FROM album_gone_mark;
DROP TABLE album_gone_mark;
DROP TABLE album_gone;

-- The songs that left an album or artist, also one that is still there: it
-- may lose the rest later, and is then judged by all of them.
CREATE TABLE mark_left (
    item_type TEXT    NOT NULL CHECK (item_type IN ('album', 'artist')),
    item_id   TEXT    NOT NULL,
    song_id   TEXT    NOT NULL REFERENCES song (id) ON DELETE CASCADE,
    -- The artist credited in its place, '' where that cannot be told. An
    -- album's songs say themselves where they are.
    into_id   TEXT    NOT NULL DEFAULT '',
    left_at   INTEGER NOT NULL,
    PRIMARY KEY (item_type, item_id, song_id)
) WITHOUT ROWID;
CREATE INDEX mark_left_by_song ON mark_left (song_id);
CREATE INDEX mark_left_by_time ON mark_left (left_at);
