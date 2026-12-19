-- What the last search took in: the libraries (a JSON array of ids, empty
-- for all) and whether copies were compared only within each one.
ALTER TABLE duplicate_search ADD COLUMN libraries TEXT NOT NULL DEFAULT '[]';
ALTER TABLE duplicate_search ADD COLUMN within INTEGER NOT NULL DEFAULT 0;
