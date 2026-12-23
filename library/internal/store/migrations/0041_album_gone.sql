-- Albums that became part of another one, so that one which comes back, by an
-- undo for example, is what it was (internal/store/albumgone.go).
CREATE TABLE album_gone (
    album_id   TEXT    PRIMARY KEY,
    library_id INTEGER NOT NULL REFERENCES library (id) ON DELETE CASCADE,
    key        TEXT    NOT NULL,
    into_id    TEXT    NOT NULL,
    gone_at    INTEGER NOT NULL,
    UNIQUE (library_id, key)
);

-- What each account had said about it, and about the other one before.
CREATE TABLE album_gone_mark (
    album_id    TEXT    NOT NULL REFERENCES album_gone (album_id) ON DELETE CASCADE,
    user_id     TEXT    NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    starred_at  INTEGER,
    rating      INTEGER NOT NULL,
    play_count  INTEGER NOT NULL,
    played_at   INTEGER,
    into_starred_at INTEGER,
    into_rating     INTEGER NOT NULL,
    into_played_at  INTEGER,
    PRIMARY KEY (album_id, user_id)
);
