-- MusicBrainz' few words on which artist of a name one is ("American singer"),
-- '' where it has none. Only asked about artists who share their name.
CREATE TABLE artist_note (
    artist_id TEXT    PRIMARY KEY REFERENCES artist (id) ON DELETE CASCADE,
    note      TEXT    NOT NULL DEFAULT '',
    ask_at    INTEGER NOT NULL
);
