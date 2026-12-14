-- Whether an account may use Subsonic's download (downloadRole), per
-- account where Navidrome has one switch for the server. Every account
-- there is keeps what it had.
ALTER TABLE user ADD COLUMN can_download INTEGER NOT NULL DEFAULT 1;
