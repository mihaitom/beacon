-- Songs whose tags name one recording and that do not sound the same
-- (internal/store/soundrivals.go): how much of the shorter was found in the
-- longer, from 0 to 1, or -1 where that cannot be told. For as long as both
-- are what they were then.
CREATE TABLE sound_rival (
    song_id        TEXT NOT NULL REFERENCES song (id) ON DELETE CASCADE,
    other_id       TEXT NOT NULL REFERENCES song (id) ON DELETE CASCADE,
    acoustid       TEXT NOT NULL,
    other_acoustid TEXT NOT NULL,
    likeness       REAL NOT NULL,
    PRIMARY KEY (song_id, other_id)
) WITHOUT ROWID;
CREATE INDEX sound_rival_other ON sound_rival (other_id);

-- The recording a song's tags name although it is another file's, or may be,
-- and whether that is sure. '' for none.
ALTER TABLE sound_check ADD COLUMN rival_for TEXT NOT NULL DEFAULT '';
ALTER TABLE sound_check ADD COLUMN rival_sure INTEGER NOT NULL DEFAULT 0;
