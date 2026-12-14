-- What an app gets from stream when it asks for no format or bit rate
-- itself: set on its app password (docs/plans/own-library.md,
-- "Transcoding for other apps"). '' and 0 are the file as it is.
ALTER TABLE app_password ADD COLUMN stream_format TEXT NOT NULL DEFAULT '';
ALTER TABLE app_password ADD COLUMN stream_max_kbps INTEGER NOT NULL DEFAULT 0;
