-- What the accounts keep: favourites and ratings, playlists, the play
-- queue, and the radio stations everyone shares. Songs, albums and artists
-- are named by the library's ids, which survive moving and re-tagging; a
-- song gone missing keeps its marks for when it comes back.

CREATE TABLE annotation (
    user_id    TEXT    NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    item_type  TEXT    NOT NULL CHECK (item_type IN ('song', 'album', 'artist')),
    item_id    TEXT    NOT NULL,
    -- Unix milliseconds; NULL when not a favourite
    starred_at INTEGER,
    -- 1 to 5; 0 for none
    rating     INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, item_type, item_id)
);

CREATE TABLE playlist (
    id         TEXT    PRIMARY KEY,
    owner_id   TEXT    NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    name       TEXT    NOT NULL,
    comment    TEXT    NOT NULL DEFAULT '',
    public     INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE playlist_song (
    playlist_id TEXT    NOT NULL REFERENCES playlist (id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,
    song_id     TEXT    NOT NULL,
    PRIMARY KEY (playlist_id, position)
);

CREATE TABLE play_queue (
    user_id    TEXT    PRIMARY KEY REFERENCES user (id) ON DELETE CASCADE,
    -- the current song's position in the queue
    current    INTEGER NOT NULL,
    -- milliseconds into it
    position   INTEGER NOT NULL,
    -- the client that saved it (Subsonic's c)
    changed_by TEXT    NOT NULL DEFAULT '',
    -- Unix milliseconds
    changed_at INTEGER NOT NULL
);

CREATE TABLE play_queue_song (
    user_id  TEXT    NOT NULL REFERENCES play_queue (user_id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    song_id  TEXT    NOT NULL,
    PRIMARY KEY (user_id, position)
);

CREATE TABLE radio_station (
    id           TEXT    PRIMARY KEY,
    name         TEXT    NOT NULL,
    stream_url   TEXT    NOT NULL,
    homepage_url TEXT    NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL
);
