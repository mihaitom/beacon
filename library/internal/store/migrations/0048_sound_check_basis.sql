-- What else a verdict was reached with, so that it falls when that changes,
-- and which file it was that could not be read.
ALTER TABLE sound_check ADD COLUMN artists   TEXT    NOT NULL DEFAULT '';
ALTER TABLE sound_check ADD COLUMN recording TEXT    NOT NULL DEFAULT '';
ALTER TABLE sound_check ADD COLUMN mtime     INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sound_check ADD COLUMN size      INTEGER NOT NULL DEFAULT 0;
UPDATE sound_check SET (artists, recording, mtime, size) =
    (SELECT artists, mbz_recording_id, mtime, size FROM song WHERE id = song_id);
