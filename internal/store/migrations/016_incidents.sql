-- Incidents (0.4.0): the failures and missed runs of a job, from the first
-- one to its recovery, grouped into one incident that people acknowledge,
-- annotate and resolve. Its timeline is kept in incident_events.
CREATE TABLE incidents (
    id                INTEGER PRIMARY KEY,
    job_id            INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    host_id           INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    kind              TEXT NOT NULL,
    status            TEXT NOT NULL DEFAULT 'open',
    title             TEXT NOT NULL,
    failures          INTEGER NOT NULL DEFAULT 0,
    missed            INTEGER NOT NULL DEFAULT 0,
    opened_at         INTEGER NOT NULL,
    last_event_at     INTEGER NOT NULL,
    acknowledged_at   INTEGER,
    acknowledged_by   INTEGER REFERENCES users(id) ON DELETE SET NULL,
    acknowledged_name TEXT NOT NULL DEFAULT '',
    resolved_at       INTEGER,
    resolved_by       INTEGER REFERENCES users(id) ON DELETE SET NULL,
    resolved_name     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX incidents_job ON incidents (job_id, status);
CREATE INDEX incidents_status ON incidents (status, id DESC);

CREATE TABLE incident_events (
    id          INTEGER PRIMARY KEY,
    incident_id INTEGER NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
    at          INTEGER NOT NULL,
    kind        TEXT NOT NULL,
    run_id      INTEGER REFERENCES runs(id) ON DELETE SET NULL,
    user_id     INTEGER REFERENCES users(id) ON DELETE SET NULL,
    actor       TEXT NOT NULL DEFAULT '',
    text        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX incident_events_incident ON incident_events (incident_id, id);

ALTER TABLE alerts ADD COLUMN incident_id INTEGER REFERENCES incidents(id) ON DELETE SET NULL;
