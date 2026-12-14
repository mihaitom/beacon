-- An OpenSubsonic apiKey is a generated password sent without a user
-- name. key_hash (SHA-256, hex) finds its row without opening every
-- sealed password of every account; the password stays unreadable from
-- it. Filled at the start for the passwords made before (HashKeys).
ALTER TABLE app_password ADD COLUMN key_hash TEXT;

CREATE UNIQUE INDEX app_password_key ON app_password (key_hash) WHERE key_hash IS NOT NULL;
