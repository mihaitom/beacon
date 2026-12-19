-- Where an account's plays are scrobbled to: ListenBrainz, or another
-- service that speaks its API (Maloja, Koito, ...). Each play an account
-- makes from then on waits in scrobble_queue until its service took it,
-- so a service that is away, or a token that stopped working, costs a
-- later delivery, never the play.

CREATE TABLE scrobble_target (
    id            TEXT    PRIMARY KEY,
    user_id       TEXT    NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    kind          TEXT    NOT NULL CHECK (kind IN ('listenbrainz', 'custom')),
    -- the API's root, below which /1/submit-listens is
    url           TEXT    NOT NULL,
    -- the token, sealed with the key in the data folder (as app passwords)
    sealed_token  TEXT    NOT NULL,
    -- the account name the service answered the token with
    remote_user   TEXT    NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    -- Unix seconds; 0 for never
    last_sent_at  INTEGER NOT NULL DEFAULT 0,
    -- why the last delivery failed ('' after one that worked), and when
    last_error    TEXT    NOT NULL DEFAULT '',
    last_error_at INTEGER NOT NULL DEFAULT 0,
    UNIQUE (user_id, url)
);

CREATE TABLE scrobble_queue (
    target_id TEXT NOT NULL REFERENCES scrobble_target (id) ON DELETE CASCADE,
    play_id   TEXT NOT NULL REFERENCES play (id) ON DELETE CASCADE,
    PRIMARY KEY (target_id, play_id)
);
