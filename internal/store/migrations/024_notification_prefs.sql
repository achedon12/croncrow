-- Personal notification preferences (0.5.0): each account chooses what it
-- gets by email at its own address and through its browsers' web push, by
-- tag and severity, with quiet hours. Without a row, an account gets no
-- personal email and every web push its channels send, as before.
--
-- Personal email goes only to the account's own address once it has been
-- confirmed with a link sent to it (email_verified holds the confirmed
-- address, lower case): an account cannot make the server mail anyone else.
CREATE TABLE notification_prefs (
    user_id        INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    email          INTEGER NOT NULL DEFAULT 0,
    email_verified TEXT NOT NULL DEFAULT '',
    tags           TEXT NOT NULL DEFAULT '',
    severities     TEXT NOT NULL DEFAULT 'critical,warning,info',
    quiet_start    TEXT NOT NULL DEFAULT '',
    quiet_end      TEXT NOT NULL DEFAULT '',
    quiet_timezone TEXT NOT NULL DEFAULT '',
    quiet_critical INTEGER NOT NULL DEFAULT 1,
    updated_at     INTEGER NOT NULL
);

-- Confirmation links of personal email addresses: single use, short-lived,
-- only the hash of the token is kept.
CREATE TABLE email_verifications (
    token_hash TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    address    TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    used_at    INTEGER
);
CREATE INDEX email_verifications_user ON email_verifications (user_id, created_at);

-- Changes of account emails, to limit them (each new address may get
-- confirmation links).
CREATE TABLE email_changes (
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    changed_at INTEGER NOT NULL
);
CREATE INDEX email_changes_user ON email_changes (user_id, changed_at);
CREATE INDEX email_verifications_address ON email_verifications (address, created_at);
