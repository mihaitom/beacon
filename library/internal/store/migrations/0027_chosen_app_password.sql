-- An app password its account chose itself, instead of one Beacon made.
-- It is no OpenSubsonic apiKey: a key comes without a user name, so a
-- password short enough to remember would be guessed across all accounts
-- at once. Its key_hash stays NULL, and HashKeys leaves it so.
ALTER TABLE app_password ADD COLUMN chosen INTEGER NOT NULL DEFAULT 0;
