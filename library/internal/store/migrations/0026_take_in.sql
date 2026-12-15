-- Songs taken in from a linked server as files (docs/plans/own-library.md,
-- "Taking music in from other servers"): one row per song asked for, kept
-- after it is done so the tools page can list what came and what failed.
CREATE TABLE take_in (
    id          TEXT    PRIMARY KEY,
    -- one request (an artist, an album, some songs)
    batch       TEXT    NOT NULL,
    library_id  INTEGER NOT NULL REFERENCES library (id) ON DELETE CASCADE,
    -- the administrator who asked: connect fetches with their linked server
    user_id     TEXT    NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    -- connect's key of the linked server, and its name to show
    server      TEXT    NOT NULL,
    server_name TEXT    NOT NULL DEFAULT '',
    -- the song as the server describes it (store.TakeInSong, JSON)
    song        TEXT    NOT NULL,
    -- waiting, writing, done, there, failed, stopped
    state       TEXT    NOT NULL,
    tries       INTEGER NOT NULL DEFAULT 0,
    detail      TEXT    NOT NULL DEFAULT '',
    -- while writing: the file being written, removed if the library stops
    -- before it is in place; then where it went, relative to the library
    path        TEXT    NOT NULL DEFAULT '',
    -- while writing: where the file is being moved, so a library stopped
    -- right after the move finds it there instead of fetching it again
    target      TEXT    NOT NULL DEFAULT '',
    -- the file's own tags as matched (store.MoveInSong, JSON): a file taken
    -- in counts as there before a scan has read it
    placed      TEXT    NOT NULL DEFAULT '',
    -- Unix milliseconds; a song tried again goes to the end of the queue
    added_at    INTEGER NOT NULL,
    done_at     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX take_in_state ON take_in (state, added_at);
