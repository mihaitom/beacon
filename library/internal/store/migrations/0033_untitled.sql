-- Whether a file has no title, so that the one shown is made from its name:
-- a path must not be made from that again. Known once a file is read again,
-- which tags.ReadVersion sees to.
ALTER TABLE song ADD COLUMN untitled INTEGER NOT NULL DEFAULT 0;
