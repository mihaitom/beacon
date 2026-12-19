-- Subsonic bookmarks: a position in a song, one per account and song,
-- a new one replacing the old, for other apps that keep a place in a
-- long song. Beacon keeps its own place in the queue.
CREATE TABLE bookmark (
    user_id    TEXT    NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    song_id    TEXT    NOT NULL,
    -- milliseconds into the song
    position   INTEGER NOT NULL,
    comment    TEXT    NOT NULL DEFAULT '',
    -- the app that set it (c)
    changed_by TEXT    NOT NULL DEFAULT '',
    -- Unix milliseconds
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, song_id)
);

CREATE INDEX bookmark_song ON bookmark (song_id);
