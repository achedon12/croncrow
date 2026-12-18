-- Personal notification preferences (0.5.0): each account chooses what it
-- gets by email at its own address and through its browsers' web push, by
-- tag and severity, with quiet hours. Without a row, an account gets no
-- personal email and every web push its channels send, as before.
CREATE TABLE notification_prefs (
    user_id        INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    email          INTEGER NOT NULL DEFAULT 0,
    tags           TEXT NOT NULL DEFAULT '',
    severities     TEXT NOT NULL DEFAULT 'critical,warning,info',
    quiet_start    TEXT NOT NULL DEFAULT '',
    quiet_end      TEXT NOT NULL DEFAULT '',
    quiet_timezone TEXT NOT NULL DEFAULT '',
    quiet_critical INTEGER NOT NULL DEFAULT 1,
    updated_at     INTEGER NOT NULL
);
