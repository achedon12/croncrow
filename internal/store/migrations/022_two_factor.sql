-- Two-factor authentication (0.5.0) for accounts that sign in with a
-- password: a TOTP app, passkeys (WebAuthn) and one-time recovery codes.
-- Accounts that sign in through single sign-on rely on their identity
-- provider's own second factor.

-- totp_secret is the base32 secret once confirmed, totp_pending the one
-- being set up (until a first code proves the app has it), and
-- totp_last_step the last time step accepted, so a code is never accepted
-- twice.
ALTER TABLE users ADD COLUMN totp_secret TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN totp_pending TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;

-- Only the SHA-256 of each recovery code is kept; a used code stays with
-- its used_at so the count of the remaining ones is honest.
CREATE TABLE recovery_codes (
    id        INTEGER PRIMARY KEY,
    user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash TEXT NOT NULL,
    used_at   INTEGER
);
CREATE INDEX recovery_codes_user ON recovery_codes (user_id);

-- A passkey: the credential id and COSE public key the authenticator gave
-- at registration, and its signature counter.
CREATE TABLE passkeys (
    id            INTEGER PRIMARY KEY,
    user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    credential_id BLOB NOT NULL UNIQUE,
    public_key    BLOB NOT NULL,
    sign_count    INTEGER NOT NULL DEFAULT 0,
    name          TEXT NOT NULL,
    created_at    INTEGER NOT NULL,
    last_used_at  INTEGER
);
CREATE INDEX passkeys_user ON passkeys (user_id);

-- How a session was opened: 'password' (after any second factor), 'sso'
-- or 'setup'. Sessions opened before 0.5.0 have ''.
ALTER TABLE sessions ADD COLUMN method TEXT NOT NULL DEFAULT '';
