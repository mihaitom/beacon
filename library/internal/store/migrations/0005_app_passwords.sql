-- Generated passwords: one per sign-in to Beacon, and one per other app.
-- The account password is only ever used to get one of these (see
-- docs/plans/own-library.md, "Accounts and passwords"). A token login
-- (md5 of password and salt) needs the password itself, so it is kept
-- sealed with the key in the data folder, never as a hash.

CREATE TABLE app_password (
    id           TEXT    PRIMARY KEY,
    user_id      TEXT    NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    kind         TEXT    NOT NULL CHECK (kind IN ('sign_in', 'app')),
    name         TEXT    NOT NULL,
    -- nonce and AES-GCM ciphertext, base64
    sealed       TEXT    NOT NULL,
    created_at   INTEGER NOT NULL,
    -- Unix seconds; 0 for never
    last_used_at INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX app_password_user ON app_password (user_id);
