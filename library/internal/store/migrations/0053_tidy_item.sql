-- What the steps for tidying up (Tools > Tags & files) have found: albums,
-- artists or songs, by the step that found them. One that is no longer found
-- was put right.
CREATE TABLE tidy_item (
    step    TEXT NOT NULL,
    -- no reference: an album or a song may be gone for a while
    item_id TEXT NOT NULL,
    -- '' found, 'left' as it is by an administrator, 'done' for an artist sorted
    state   TEXT NOT NULL DEFAULT '',
    -- for one left: what it lacked then, a JSON list. Lacking something else
    -- it is asked about again.
    lacked  TEXT NOT NULL DEFAULT '[]',
    PRIMARY KEY (step, item_id)
);
