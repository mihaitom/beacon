-- Another kind of duplicates: sound, the same audio under other names. A CHECK
-- cannot be changed, so both tables are made anew. The songs' one first: on
-- dropping the groups theirs would go with them.
CREATE TABLE duplicate_group_new (
    id        TEXT    PRIMARY KEY,
    -- the search's order: by kind, then as found
    position  INTEGER NOT NULL,
    kind      TEXT    NOT NULL CHECK (kind IN ('exact', 'audio', 'tags', 'sound')),
    suggested TEXT    NOT NULL
);
INSERT INTO duplicate_group_new (id, position, kind, suggested)
    SELECT id, position, kind, suggested FROM duplicate_group;

CREATE TABLE duplicate_song_new (
    group_id TEXT    NOT NULL REFERENCES duplicate_group_new (id) ON DELETE CASCADE,
    song_id  TEXT    NOT NULL,
    position INTEGER NOT NULL,
    PRIMARY KEY (group_id, song_id)
);
INSERT INTO duplicate_song_new (group_id, song_id, position)
    SELECT group_id, song_id, position FROM duplicate_song;

DROP TABLE duplicate_song;
DROP TABLE duplicate_group;
ALTER TABLE duplicate_group_new RENAME TO duplicate_group;
ALTER TABLE duplicate_song_new RENAME TO duplicate_song;
CREATE INDEX duplicate_song_by_song ON duplicate_song (song_id);
