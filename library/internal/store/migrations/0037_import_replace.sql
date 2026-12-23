-- A song taken in from the import folder in place of an old one: once a scan
-- has read it, the old one's history goes to it and its file is set aside.
CREATE TABLE import_replace (
    library_id  INTEGER NOT NULL REFERENCES library (id) ON DELETE CASCADE,
    path        TEXT    NOT NULL, -- the new song's, as stored
    old_song_id TEXT    NOT NULL,
    PRIMARY KEY (library_id, path)
);
