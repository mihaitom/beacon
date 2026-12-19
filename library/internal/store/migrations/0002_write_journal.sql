-- Writes into music files in progress (tagwrite.JournalEntry): the bytes
-- a write in place replaces, or the copy a write by rename makes. A row
-- left over after a crash is finished at the next start.

CREATE TABLE write_journal (
    id          INTEGER PRIMARY KEY,
    path        TEXT    NOT NULL,
    -- tagwrite.EncodeRuns: offset, old and new bytes of each stretch
    runs        BLOB,
    temp_path   TEXT    NOT NULL DEFAULT ''
);
