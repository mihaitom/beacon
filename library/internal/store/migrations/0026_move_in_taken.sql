-- What an account has already taken over from each server it moved in from,
-- as that server counted it then: moving in again brings only what is new
-- there since, and the stats know which of its plays are counted here.
CREATE TABLE move_in_source (
    user_id TEXT    NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    -- connect's key for the linked server
    server  TEXT    NOT NULL,
    -- Unix milliseconds, the last time
    done_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, server)
);

CREATE TABLE move_in_taken (
    user_id    TEXT    NOT NULL,
    server     TEXT    NOT NULL,
    kind       TEXT    NOT NULL CHECK (kind IN ('song', 'album', 'artist', 'playlist', 'bookmark')),
    -- its id on that server; a bookmark's is its song's
    ref        TEXT    NOT NULL,
    -- what it became here
    item_id    TEXT    NOT NULL,
    plays      INTEGER NOT NULL DEFAULT 0,
    starred    INTEGER NOT NULL DEFAULT 0,
    rating     INTEGER NOT NULL DEFAULT 0,
    -- a bookmark's last change there, Unix milliseconds
    changed_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, server, kind, ref),
    FOREIGN KEY (user_id, server) REFERENCES move_in_source (user_id, server) ON DELETE CASCADE
);

-- The reports kept so far have another shape.
DELETE FROM move_in;
