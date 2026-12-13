-- The code that sets up the first account, or a new password for an
-- administrator who lost theirs (docs/plans/own-library.md, "The first
-- account"). One at a time; only its hash is kept.

CREATE TABLE setup_code (
    id         INTEGER PRIMARY KEY CHECK (id = 1),
    kind       TEXT    NOT NULL CHECK (kind IN ('first', 'reset')),
    code_hash  TEXT    NOT NULL,
    -- Unix seconds; 0 for never
    expires_at INTEGER NOT NULL DEFAULT 0
);
