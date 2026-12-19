-- Songs an administrator deleted, and the files Beacon put aside: moved
-- into the library's .beacon-deleted/ or .beacon-duplicates/ first, gone
-- only 30 days later.
--
-- song.deleted_at: when the song was deleted (Unix seconds), 0 for any
-- other. A deleted song is missing too, so it drops out of everything,
-- but it is listed apart from the missing ones and can be put back.
ALTER TABLE song ADD COLUMN deleted_at INTEGER NOT NULL DEFAULT 0;

-- trash_move: a file about to be moved into the trash or back out of it,
-- written before the move and removed in the transaction that records it.
-- A row left at the start is a change that never committed: its file goes
-- back to from_path.
CREATE TABLE trash_move (
    from_path TEXT PRIMARY KEY,
    to_path   TEXT NOT NULL
);

-- trash_file: a file moved aside, where it lies now (path) and where it
-- was. Emptying deletes these files and no others. batch is one deletion
-- or one duplicate decision; song_id is the song the file belongs to, its
-- own file (main) or one beside it with its name (an .lrc), '' for what
-- was left in a folder that went whole (a cover).
CREATE TABLE trash_file (
    path       TEXT    PRIMARY KEY,
    from_path  TEXT    NOT NULL,
    library_id INTEGER NOT NULL REFERENCES library (id) ON DELETE CASCADE,
    kind       TEXT    NOT NULL, -- deleted, duplicate
    batch      TEXT    NOT NULL,
    song_id    TEXT    NOT NULL DEFAULT '',
    main       INTEGER NOT NULL DEFAULT 0,
    moved_at   INTEGER NOT NULL
);

CREATE INDEX trash_file_song ON trash_file (song_id) WHERE song_id != '';
CREATE INDEX trash_file_moved ON trash_file (kind, moved_at);
