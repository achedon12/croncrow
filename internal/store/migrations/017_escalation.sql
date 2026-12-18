-- Escalation (0.4.0): when an incident is still not acknowledged after
-- after_minutes, its alert also goes to target_channel_id. A rule covers
-- every incident (match 'all'), those whose alerts go to a channel
-- ('channel'), or those of jobs carrying a tag ('tag'). Each rule fires
-- once per incident. Notifications about an incident carry a link that
-- acknowledges it: single use, short lived, kept as a SHA-256 hash.
CREATE TABLE escalation_rules (
    id                INTEGER PRIMARY KEY,
    name              TEXT NOT NULL,
    match             TEXT NOT NULL,
    channel_id        INTEGER REFERENCES channels(id) ON DELETE CASCADE,
    tag               TEXT NOT NULL DEFAULT '',
    after_minutes     INTEGER NOT NULL,
    target_channel_id INTEGER NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    enabled           INTEGER NOT NULL DEFAULT 1,
    created_at        INTEGER NOT NULL
);

CREATE TABLE incident_escalations (
    incident_id INTEGER NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
    rule_id     INTEGER NOT NULL REFERENCES escalation_rules(id) ON DELETE CASCADE,
    sent_at     INTEGER NOT NULL,
    PRIMARY KEY (incident_id, rule_id)
);

CREATE TABLE ack_tokens (
    token_hash   TEXT PRIMARY KEY,
    incident_id  INTEGER NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
    channel_name TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL,
    used_at      INTEGER
);
CREATE INDEX ack_tokens_expires ON ack_tokens (expires_at);
