-- The one run of matching many albums at once: what was found for each and
-- what became of it (internal/tagbulk). Kept until discarded or replaced.
CREATE TABLE tag_bulk (
    id         TEXT    PRIMARY KEY,
    created_at INTEGER NOT NULL,
    -- 0 once stopped by hand
    searching  INTEGER NOT NULL
);
CREATE TABLE tag_bulk_album (
    -- no reference: a scan may take the album away meanwhile
    album_id TEXT    PRIMARY KEY,
    position INTEGER NOT NULL,
    -- JSON: the album as the page shows it, and what is under way
    shown    TEXT    NOT NULL,
    -- gzipped JSON: the release, and the values to write by song
    found    BLOB
);
