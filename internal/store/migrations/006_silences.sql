-- Silences (maintenance windows): alerts of a job, a host, or everything
-- (neither set) are recorded but not sent while one is active. A one-off
-- silence runs from starts_at to ends_at; a weekly one (ends_at NULL) opens
-- on each day of weekdays (bit 0 = Sunday) at start_minute in timezone, for
-- duration_minutes, from starts_at on.
CREATE TABLE silences (
    id               INTEGER PRIMARY KEY,
    host_id          INTEGER REFERENCES hosts(id) ON DELETE CASCADE,
    job_id           INTEGER REFERENCES jobs(id) ON DELETE CASCADE,
    reason           TEXT NOT NULL DEFAULT '',
    starts_at        INTEGER NOT NULL,
    ends_at          INTEGER,
    weekdays         INTEGER NOT NULL DEFAULT 0,
    start_minute     INTEGER NOT NULL DEFAULT 0,
    duration_minutes INTEGER NOT NULL DEFAULT 0,
    timezone         TEXT NOT NULL DEFAULT '',
    created_at       INTEGER NOT NULL
);

ALTER TABLE alerts ADD COLUMN silenced INTEGER NOT NULL DEFAULT 0;
