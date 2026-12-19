-- What each account played: a count and the latest play per song and
-- album, as Navidrome keeps them, and every play itself. The log is what
-- the counts can be rebuilt from, and the outbox of plays other apps made
-- for Beacon's play history, which hears of Beacon's own from Beacon.

ALTER TABLE annotation ADD COLUMN play_count INTEGER NOT NULL DEFAULT 0;
-- Unix milliseconds of the latest play; NULL before the first
ALTER TABLE annotation ADD COLUMN played_at INTEGER;

CREATE TABLE play (
    id          TEXT    PRIMARY KEY,
    user_id     TEXT    NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    song_id     TEXT    NOT NULL,
    -- Unix milliseconds, as the app reported it
    played_at   INTEGER NOT NULL,
    -- the app (Subsonic's c)
    client      TEXT    NOT NULL DEFAULT '',
    -- 1 until Beacon's play history (connect) has it
    for_connect INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX play_user ON play (user_id, played_at);
CREATE INDEX play_for_connect ON play (played_at) WHERE for_connect = 1;
