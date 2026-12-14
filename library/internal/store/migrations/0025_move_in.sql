-- The last moving in from another server, per account: what was taken
-- and what was not found there, kept to be looked at again afterwards.
CREATE TABLE move_in (
    user_id TEXT    PRIMARY KEY REFERENCES user (id) ON DELETE CASCADE,
    -- the report as JSON (store.MoveInReport)
    report  TEXT    NOT NULL,
    -- Unix milliseconds
    done_at INTEGER NOT NULL
);
