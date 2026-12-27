-- Songs an administrator left where they are, though a sorting would have them
-- on this release (internal/sorting). Not asked about again by a later one.
CREATE TABLE sort_left (
    -- no reference: a song may be gone for a while
    song_id TEXT NOT NULL,
    release TEXT NOT NULL,
    PRIMARY KEY (song_id, release)
);
