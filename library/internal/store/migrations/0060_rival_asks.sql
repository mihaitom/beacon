-- Whether there is anything to decide about a song with another file's tags
-- (rival_for in 0058). Until that is looked up, all are asked about.
ALTER TABLE sound_check ADD COLUMN rival_asks INTEGER NOT NULL DEFAULT 1;
