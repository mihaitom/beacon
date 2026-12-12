-- The file state (its mtime) each kind of measurement last ran on, so a
-- song with no tempo to be sure of, or too short for a loudness, is not
-- decoded again on every run. A file changed since counts as not measured.

ALTER TABLE song ADD COLUMN loudness_checked_mtime INTEGER NOT NULL DEFAULT 0;
ALTER TABLE song ADD COLUMN tempo_checked_mtime    INTEGER NOT NULL DEFAULT 0;
