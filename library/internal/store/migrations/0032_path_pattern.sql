-- How a library's files are named (internal/naming), '' for the default.
ALTER TABLE library ADD COLUMN path_pattern TEXT NOT NULL DEFAULT '';

-- A change is of 'tags', or of 'paths': files moved to where the pattern
-- puts them. For those a file's path is where it was and to_path where it
-- went, a song's as well as those beside it (a cover, lyrics); '' for one
-- an undo left where it is.
ALTER TABLE tag_change ADD COLUMN what TEXT NOT NULL DEFAULT 'tags';
ALTER TABLE tag_change_file ADD COLUMN to_path TEXT NOT NULL DEFAULT '';
