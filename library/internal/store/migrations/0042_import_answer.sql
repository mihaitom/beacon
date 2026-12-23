-- What MusicBrainz answered about the albums of the import folder, so that a
-- restart does not ask about thousands of them again
-- (internal/importing/answers.go).
CREATE TABLE import_answer (
    -- stands for the albums asked about and their files
    key      TEXT    PRIMARY KEY,
    -- JSON: the ids of parts asked about together, null for one album
    parts    TEXT    NOT NULL,
    -- gzipped JSON, NULL where nothing was found
    match    BLOB,
    asked_at INTEGER NOT NULL
);
