-- The first schema. What cannot be recomputed from the files lives here
-- too from the start (users, libraries, the ids everything hangs on), so
-- it is migrated, never rebuilt.

CREATE TABLE library (
    id           INTEGER PRIMARY KEY,
    name         TEXT    NOT NULL,
    path         TEXT    NOT NULL UNIQUE,
    last_scan_at INTEGER NOT NULL DEFAULT 0,
    -- tags.ReadVersion the files were last read with in full
    read_version INTEGER NOT NULL DEFAULT 0,
    created_at   INTEGER NOT NULL
);

CREATE TABLE user (
    id            TEXT    PRIMARY KEY,
    username      TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    password_hash TEXT    NOT NULL DEFAULT '',
    is_admin      INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL
);

CREATE TABLE user_library (
    user_id    TEXT    NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    library_id INTEGER NOT NULL REFERENCES library (id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, library_id)
);

-- An artist is one across libraries. key is its MusicBrainz id, or its
-- folded name where it has none.
CREATE TABLE artist (
    id            TEXT    PRIMARY KEY,
    key           TEXT    NOT NULL UNIQUE,
    name          TEXT    NOT NULL,
    sort_name     TEXT    NOT NULL DEFAULT '',
    order_name    TEXT    NOT NULL,
    mbz_artist_id TEXT    NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL
);

-- An album belongs to one library. key is its MusicBrainz release id, or
-- album artist + name + version, folded.
CREATE TABLE album (
    id                   TEXT    PRIMARY KEY,
    library_id           INTEGER NOT NULL REFERENCES library (id) ON DELETE CASCADE,
    key                  TEXT    NOT NULL,
    name                 TEXT    NOT NULL,
    sort_name            TEXT    NOT NULL DEFAULT '',
    order_name           TEXT    NOT NULL,
    album_artist         TEXT    NOT NULL DEFAULT '',
    order_album_artist   TEXT    NOT NULL DEFAULT '',
    version              TEXT    NOT NULL DEFAULT '',
    compilation          INTEGER NOT NULL DEFAULT 0,
    mbz_album_id         TEXT    NOT NULL DEFAULT '',
    mbz_release_group_id TEXT    NOT NULL DEFAULT '',
    year                 INTEGER NOT NULL DEFAULT 0,
    original_year        INTEGER NOT NULL DEFAULT 0,
    release_year         INTEGER NOT NULL DEFAULT 0,
    original_date        TEXT    NOT NULL DEFAULT '',
    release_date         TEXT    NOT NULL DEFAULT '',
    genre                TEXT    NOT NULL DEFAULT '',
    release_types        TEXT    NOT NULL DEFAULT '[]',
    labels               TEXT    NOT NULL DEFAULT '[]',
    moods                TEXT    NOT NULL DEFAULT '[]',
    explicit_status      TEXT    NOT NULL DEFAULT '',
    song_count           INTEGER NOT NULL DEFAULT 0,
    duration             REAL    NOT NULL DEFAULT 0,
    size                 INTEGER NOT NULL DEFAULT 0,
    -- Where the cover comes from: an image file (relative path) or the
    -- picture embedded in one of its songs. cover_version changes with
    -- either, and is part of the cover's id, so every cache on the way asks
    -- for the new one by itself.
    cover_path           TEXT    NOT NULL DEFAULT '',
    cover_song_id        TEXT    NOT NULL DEFAULT '',
    cover_version        TEXT    NOT NULL DEFAULT '',
    missing              INTEGER NOT NULL DEFAULT 0,
    created_at           INTEGER NOT NULL,
    updated_at           INTEGER NOT NULL,
    UNIQUE (library_id, key)
);

CREATE INDEX album_order ON album (missing, order_name);
CREATE INDEX album_created ON album (missing, created_at);

CREATE TABLE album_artist (
    album_id  TEXT    NOT NULL REFERENCES album (id) ON DELETE CASCADE,
    artist_id TEXT    NOT NULL REFERENCES artist (id) ON DELETE CASCADE,
    position  INTEGER NOT NULL,
    PRIMARY KEY (album_id, artist_id)
);

CREATE INDEX album_artist_by_artist ON album_artist (artist_id);

-- A song's id is random and assigned once: it survives a renamed folder and
-- a fixed typo (see scanner/match.go). The tag fields the grouping reads
-- are kept as the file has them, so albums and artists can be recomputed
-- without reading a file again.
CREATE TABLE song (
    id                   TEXT    PRIMARY KEY,
    library_id           INTEGER NOT NULL REFERENCES library (id) ON DELETE CASCADE,
    path                 TEXT    NOT NULL,
    missing              INTEGER NOT NULL DEFAULT 0,
    missing_since        INTEGER NOT NULL DEFAULT 0,
    mtime                INTEGER NOT NULL,
    size                 INTEGER NOT NULL,
    album_id             TEXT    NOT NULL DEFAULT '',

    title                TEXT    NOT NULL,
    sort_title           TEXT    NOT NULL DEFAULT '',
    order_title          TEXT    NOT NULL,
    artist               TEXT    NOT NULL DEFAULT '',
    artists              TEXT    NOT NULL DEFAULT '[]',
    album                TEXT    NOT NULL DEFAULT '',
    sort_album           TEXT    NOT NULL DEFAULT '',
    album_artist         TEXT    NOT NULL DEFAULT '',
    album_artists        TEXT    NOT NULL DEFAULT '[]',
    album_version        TEXT    NOT NULL DEFAULT '',
    track                INTEGER NOT NULL DEFAULT 0,
    disc                 INTEGER NOT NULL DEFAULT 0,
    disc_subtitle        TEXT    NOT NULL DEFAULT '',
    year                 INTEGER NOT NULL DEFAULT 0,
    date                 TEXT    NOT NULL DEFAULT '',
    original_year        INTEGER NOT NULL DEFAULT 0,
    original_date        TEXT    NOT NULL DEFAULT '',
    release_year         INTEGER NOT NULL DEFAULT 0,
    release_date         TEXT    NOT NULL DEFAULT '',
    genres               TEXT    NOT NULL DEFAULT '[]',
    compilation          INTEGER NOT NULL DEFAULT 0,
    comment              TEXT    NOT NULL DEFAULT '',
    lyrics               TEXT    NOT NULL DEFAULT '',
    bpm                  INTEGER NOT NULL DEFAULT 0,
    isrc                 TEXT    NOT NULL DEFAULT '[]',
    labels               TEXT    NOT NULL DEFAULT '[]',
    release_types        TEXT    NOT NULL DEFAULT '[]',
    moods                TEXT    NOT NULL DEFAULT '[]',
    explicit_status      TEXT    NOT NULL DEFAULT '',
    mbz_release_track_id TEXT    NOT NULL DEFAULT '',
    mbz_recording_id     TEXT    NOT NULL DEFAULT '',
    mbz_album_id         TEXT    NOT NULL DEFAULT '',
    mbz_release_group_id TEXT    NOT NULL DEFAULT '',
    rg_track_gain        REAL,
    rg_track_peak        REAL,
    rg_album_gain        REAL,
    rg_album_peak        REAL,

    duration             REAL    NOT NULL DEFAULT 0,
    bitrate              INTEGER NOT NULL DEFAULT 0,
    sample_rate          INTEGER NOT NULL DEFAULT 0,
    bit_depth            INTEGER NOT NULL DEFAULT 0,
    channels             INTEGER NOT NULL DEFAULT 0,
    suffix               TEXT    NOT NULL DEFAULT '',
    has_picture          INTEGER NOT NULL DEFAULT 0,

    created_at           INTEGER NOT NULL,
    updated_at           INTEGER NOT NULL,
    UNIQUE (library_id, path)
);

CREATE INDEX song_album ON song (album_id, missing);
CREATE INDEX song_order ON song (missing, order_title);
CREATE INDEX song_release_track ON song (mbz_release_track_id) WHERE mbz_release_track_id != '';

CREATE TABLE song_artist (
    song_id   TEXT    NOT NULL REFERENCES song (id) ON DELETE CASCADE,
    artist_id TEXT    NOT NULL REFERENCES artist (id) ON DELETE CASCADE,
    position  INTEGER NOT NULL,
    PRIMARY KEY (song_id, artist_id)
);

CREATE INDEX song_artist_by_artist ON song_artist (artist_id);

CREATE TABLE genre (
    id   INTEGER PRIMARY KEY,
    name TEXT    NOT NULL UNIQUE COLLATE NOCASE
);

CREATE TABLE song_genre (
    song_id  TEXT    NOT NULL REFERENCES song (id) ON DELETE CASCADE,
    genre_id INTEGER NOT NULL REFERENCES genre (id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    PRIMARY KEY (song_id, genre_id)
);

CREATE INDEX song_genre_by_genre ON song_genre (genre_id);

-- Full-text search, kept by the scanner (rowid = the row's own rowid).
-- remove_diacritics so "bjork" finds Björk.
CREATE VIRTUAL TABLE song_fts USING fts5 (
    title, artist, album,
    content = '', contentless_delete = 1,
    tokenize = 'unicode61 remove_diacritics 2'
);
CREATE VIRTUAL TABLE album_fts USING fts5 (
    name, artist,
    content = '', contentless_delete = 1,
    tokenize = 'unicode61 remove_diacritics 2'
);
CREATE VIRTUAL TABLE artist_fts USING fts5 (
    name,
    content = '', contentless_delete = 1,
    tokenize = 'unicode61 remove_diacritics 2'
);
