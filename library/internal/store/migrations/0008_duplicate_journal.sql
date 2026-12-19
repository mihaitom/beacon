-- What makes resolving a duplicate safe to cut short.
--
-- duplicate_move: a copy's file about to be moved, written before the move
-- and removed in the transaction that carries its history. A row left at
-- the start is a decision that never committed: its file goes back.
CREATE TABLE duplicate_move (
    song_id   TEXT    PRIMARY KEY,
    from_path TEXT    NOT NULL,
    to_path   TEXT    NOT NULL
);

-- duplicate_resolution: a decision whose plays connect has not carried
-- yet. connect asks for these and acknowledges each once it has, so a lost
-- answer costs a later pass, never the plays.
CREATE TABLE duplicate_resolution (
    id            TEXT    PRIMARY KEY,
    kept_id       TEXT    NOT NULL,
    kept_album_id TEXT    NOT NULL,
    title         TEXT    NOT NULL,
    artist        TEXT    NOT NULL,
    album         TEXT    NOT NULL,
    duration      REAL    NOT NULL,
    -- the songs moved away, a JSON list
    moved         TEXT    NOT NULL,
    created_at    INTEGER NOT NULL
);
