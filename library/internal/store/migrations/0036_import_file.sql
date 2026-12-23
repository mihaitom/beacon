-- Files of the import folder on their way into a library, and those that
-- stayed behind although they are in it (internal/importing).
CREATE TABLE import_file (
    -- below the import folder, as the disk writes it
    path       TEXT    PRIMARY KEY,
    -- the original as it was read
    size       INTEGER NOT NULL,
    mtime_ns   INTEGER NOT NULL,
    library_id INTEGER NOT NULL REFERENCES library (id) ON DELETE CASCADE,
    -- 'placing': its album is being put in place, and taken back after a
    -- stop. 'placed': all of the album is, only the originals are left to
    -- remove. 'kept': the original stays, and is not offered again as long
    -- as it is the same.
    state      TEXT    NOT NULL CHECK (state IN ('placing', 'placed', 'kept')),
    -- where it went, below the library, and what lies there
    to_path    TEXT    NOT NULL,
    to_size    INTEGER NOT NULL,
    to_sha256  TEXT    NOT NULL
);
CREATE INDEX import_file_library ON import_file (library_id);
