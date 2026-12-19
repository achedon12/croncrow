-- Automatic tickets (0.9.0): the issue a ticket channel (GitHub Issues,
-- GitLab Issues, Jira) opened for an incident. One row per incident and
-- channel, written before the issue is created, so that retries,
-- concurrent deliveries and restarts never open a second one. state:
-- pending (being created), open, closed, failed (not created, retried by
-- the next event) or unknown (the answer was lost: looked up before a
-- retry). target is the repository or project the issue lives in, so
-- that a channel pointed elsewhere never comments on another one's issue.
-- Removed with the incident or the channel.
CREATE TABLE incident_tickets (
    incident_id     INTEGER NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
    channel_id      INTEGER NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    service         TEXT NOT NULL,
    target          TEXT NOT NULL,
    state           TEXT NOT NULL,
    ticket_key      TEXT NOT NULL DEFAULT '',
    ticket_ref      TEXT NOT NULL DEFAULT '',
    url             TEXT NOT NULL DEFAULT '',
    comments        INTEGER NOT NULL DEFAULT 0,
    last_comment_at INTEGER,
    resolved        INTEGER NOT NULL DEFAULT 0,
    claimed_at      INTEGER NOT NULL,
    created_at      INTEGER NOT NULL,
    closed_at       INTEGER,
    PRIMARY KEY (incident_id, channel_id)
);
CREATE INDEX incident_tickets_channel ON incident_tickets (channel_id);
