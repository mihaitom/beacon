-- Settings an administrator changes; a key not here has its default.
CREATE TABLE setting (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

-- What Deezer and ListenBrainz said about an artist (internal/similar).
-- similar is a JSON list of {"name", "mbid"}, most similar first.
CREATE TABLE artist_info (
    artist_id  TEXT    PRIMARY KEY REFERENCES artist (id) ON DELETE CASCADE,
    deezer_id  INTEGER NOT NULL DEFAULT 0,
    image_url  TEXT    NOT NULL DEFAULT '',
    similar    TEXT    NOT NULL DEFAULT '[]',
    fetched_at INTEGER NOT NULL
);
