-- croncrow: foreign_keys=off
-- A run id identifies a run within one job: an event for one job can no
-- longer reach a run of another job that happens to share its run id.
CREATE TABLE runs_new (
    id               INTEGER PRIMARY KEY,
    job_id           INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    host_id          INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    agent_run_id     TEXT,
    source           TEXT NOT NULL DEFAULT '',
    status           TEXT NOT NULL,
    scheduled_at     INTEGER,
    started_at       INTEGER NOT NULL,
    ended_at         INTEGER,
    exit_code        INTEGER,
    duration_ms      INTEGER,
    output           TEXT NOT NULL DEFAULT '',
    output_truncated INTEGER NOT NULL DEFAULT 0,
    UNIQUE (host_id, job_id, agent_run_id)
);
INSERT INTO runs_new (id, job_id, host_id, agent_run_id, source, status, scheduled_at, started_at, ended_at, exit_code,
    duration_ms, output, output_truncated)
SELECT id, job_id, host_id, agent_run_id, source, status, scheduled_at, started_at, ended_at, exit_code,
    duration_ms, output, output_truncated FROM runs;
DROP TABLE runs;
ALTER TABLE runs_new RENAME TO runs;
CREATE INDEX runs_job_started ON runs (job_id, started_at DESC);
CREATE INDEX runs_started ON runs (started_at);
CREATE INDEX runs_status ON runs (status, started_at DESC);
