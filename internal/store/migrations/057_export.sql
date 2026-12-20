-- croncrow: foreign_keys=off
-- Team ids are never used twice (1.0.0): teams gets AUTOINCREMENT, so a
-- team made after another was deleted never takes its id, and a filter
-- or a copy that still names the old team (an export destination, a
-- calendar subscription) never covers the new one. The table is rebuilt
-- with its columns and rows as they are; the tables that reference it
-- keep their foreign keys (they name the table, not its storage).
CREATE TABLE teams_new (
    id                   INTEGER PRIMARY KEY AUTOINCREMENT,
    name                 TEXT NOT NULL UNIQUE COLLATE NOCASE,
    created_at           INTEGER NOT NULL,
    require_approval     INTEGER NOT NULL DEFAULT 0,
    approval_ttl_minutes INTEGER NOT NULL DEFAULT 60
);
INSERT INTO teams_new (id, name, created_at, require_approval, approval_ttl_minutes)
    SELECT id, name, created_at, require_approval, approval_ttl_minutes FROM teams;
DROP TABLE teams;
ALTER TABLE teams_new RENAME TO teams;

-- Export to Loki and syslog (1.0.0): server administrators send the
-- finished runs, the incidents' events and the audit log to a Grafana
-- Loki (push API) or a syslog collector (RFC 5424 over TCP, TLS or UDP).
--
-- A Loki destination's password or token is sealed with
-- CRONCROW_SECRET_KEY together with its URL (secret, NULL: none):
-- another URL needs it again. kinds, statuses and tags filter what is
-- sent ("," separated, empty: everything); team_filter = 1 limits it to
-- the teams of export_destination_teams (a deleted team leaves the
-- filter, which then lets fewer events through, never more).
CREATE TABLE export_destinations (
    id              INTEGER PRIMARY KEY,
    name            TEXT NOT NULL UNIQUE COLLATE NOCASE,
    type            TEXT NOT NULL,
    enabled         INTEGER NOT NULL DEFAULT 1,
    url             TEXT NOT NULL DEFAULT '',
    tenant          TEXT NOT NULL DEFAULT '',
    auth            TEXT NOT NULL DEFAULT '',
    username        TEXT NOT NULL DEFAULT '',
    secret          BLOB,
    address         TEXT NOT NULL DEFAULT '',
    transport       TEXT NOT NULL DEFAULT '',
    ca_pem          TEXT NOT NULL DEFAULT '',
    server_name     TEXT NOT NULL DEFAULT '',
    facility        INTEGER NOT NULL DEFAULT 16,
    kinds           TEXT NOT NULL DEFAULT '',
    statuses        TEXT NOT NULL DEFAULT '',
    tags            TEXT NOT NULL DEFAULT '',
    team_filter     INTEGER NOT NULL DEFAULT 0,
    include_output  INTEGER NOT NULL DEFAULT 0,
    sent            INTEGER NOT NULL DEFAULT 0,
    dropped         INTEGER NOT NULL DEFAULT 0,
    last_success_at INTEGER,
    last_error_at   INTEGER,
    last_error      TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);

CREATE TABLE export_destination_teams (
    destination_id INTEGER NOT NULL REFERENCES export_destinations(id) ON DELETE CASCADE,
    team_id        INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    PRIMARY KEY (destination_id, team_id)
);

-- The events a destination could not send yet (outage, restart), oldest
-- first, as JSON; bounded per destination, the oldest dropped past it.
CREATE TABLE export_backlog (
    id             INTEGER PRIMARY KEY,
    destination_id INTEGER NOT NULL REFERENCES export_destinations(id) ON DELETE CASCADE,
    event          TEXT NOT NULL
);
CREATE INDEX export_backlog_destination ON export_backlog (destination_id, id);

-- Where readers of a log table (audit_log, incident_events) are: the
-- last id they handled, by reader name.
CREATE TABLE event_cursors (
    name    TEXT PRIMARY KEY,
    last_id INTEGER NOT NULL
);
