-- A number as vinyl has it, "A1" or "B", which track cannot hold: "" for all
-- others. Known once a file is read again, which tags.ReadVersion sees to.
ALTER TABLE song ADD COLUMN track_side TEXT NOT NULL DEFAULT '';
