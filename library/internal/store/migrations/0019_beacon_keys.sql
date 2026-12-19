-- A password connect made for a paired Beacon (a device key): an app to
-- the library, so its plays reach the history, but Beacon transcodes for
-- itself and must get the file. connect names them "Beacon key: ...".
ALTER TABLE app_password ADD COLUMN for_beacon INTEGER NOT NULL DEFAULT 0;
UPDATE app_password SET for_beacon = 1, stream_format = '', stream_max_kbps = 0
	WHERE kind = 'app' AND name LIKE 'Beacon key: %';
