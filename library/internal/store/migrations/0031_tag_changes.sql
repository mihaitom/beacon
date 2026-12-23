-- What was changed in files' tags by hand or from MusicBrainz, so it can be
-- undone for 30 days (internal/tagging). Measured values are not in here.
CREATE TABLE tag_change (
    id         TEXT    PRIMARY KEY,
    -- 'save' or 'undo'; an undo names the change it took back
    kind       TEXT    NOT NULL CHECK (kind IN ('save', 'undo')),
    target_id  TEXT    REFERENCES tag_change (id) ON DELETE SET NULL,
    -- the album's or song's name, as it was shown when saving
    name       TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    state      TEXT    NOT NULL CHECK (state IN ('running', 'done', 'partial', 'failed')),
    error      TEXT    NOT NULL DEFAULT '',
    detail     TEXT    NOT NULL DEFAULT '',
    undone     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX tag_change_created ON tag_change (created_at);

-- One file of a change. A song is found again by its id, wherever it has
-- moved; an album folder's image has none and is found by its path.
CREATE TABLE tag_change_file (
    change_id    TEXT    NOT NULL REFERENCES tag_change (id) ON DELETE CASCADE,
    position     INTEGER NOT NULL,
    song_id      TEXT    REFERENCES song (id) ON DELETE SET NULL,
    library_id   INTEGER NOT NULL REFERENCES library (id) ON DELETE CASCADE,
    path         TEXT    NOT NULL,
    title        TEXT    NOT NULL DEFAULT '',
    -- JSON: TagLib key -> values, only the keys that changed
    before       TEXT    NOT NULL DEFAULT '{}',
    after        TEXT    NOT NULL DEFAULT '{}',
    -- the picture's SHA-256 in tag-covers/, '' for none
    cover        INTEGER NOT NULL DEFAULT 0,
    cover_before TEXT    NOT NULL DEFAULT '',
    cover_after  TEXT    NOT NULL DEFAULT '',
    -- JSON list: what an undo left alone, changed since by someone else
    skipped      TEXT    NOT NULL DEFAULT '[]',
    written      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (change_id, position)
);
CREATE INDEX tag_change_file_song ON tag_change_file (song_id);
CREATE INDEX tag_change_file_library ON tag_change_file (library_id);
