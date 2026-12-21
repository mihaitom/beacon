-- An artist's picture from Fanart.tv, for those Deezer has none of
-- (internal/similar). image_url is empty when Fanart.tv has none either.
-- Apart from artist_info, whose lookups go on without it and the other
-- way round.
CREATE TABLE artist_fanart (
    artist_id  TEXT    PRIMARY KEY REFERENCES artist (id) ON DELETE CASCADE,
    image_url  TEXT    NOT NULL DEFAULT '',
    fetched_at INTEGER NOT NULL
);
