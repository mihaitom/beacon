-- What the administrator wants done with a song that sounds like another one,
-- until it is written: JSON the page made, '' for nothing chosen.
ALTER TABLE sound_check ADD COLUMN choice TEXT NOT NULL DEFAULT '';
