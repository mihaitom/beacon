-- Songs an administrator said are not duplicates of each other, as pairs
-- (song_a < song_b): a search leaves out a group whose copies are all
-- apart, until a copy that is not joins it.

CREATE TABLE duplicate_apart (
    song_a TEXT NOT NULL,
    song_b TEXT NOT NULL,
    PRIMARY KEY (song_a, song_b),
    CHECK (song_a < song_b)
);
