-- Job chains (0.7.0): job B (downstream) must run after job A (upstream),
-- on any host, within a window. Croncrow alerts when B didn't follow a
-- successful run of A, or ran although A failed. A chain belongs to its
-- downstream job's team.
CREATE TABLE job_chains (
    id                  INTEGER PRIMARY KEY,
    upstream_job_id     INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    downstream_job_id   INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    window_minutes      INTEGER NOT NULL,
    alert_missing       INTEGER NOT NULL DEFAULT 1,
    alert_after_failure INTEGER NOT NULL DEFAULT 1,
    created_at          INTEGER NOT NULL,
    -- The upstream run last judged ("did B follow it?"), and the
    -- downstream run last judged ("did it run after a failure?").
    judged_upstream_run_id   INTEGER NOT NULL DEFAULT 0,
    judged_downstream_run_id INTEGER NOT NULL DEFAULT 0,
    UNIQUE (upstream_job_id, downstream_job_id),
    CHECK (upstream_job_id != downstream_job_id)
);
CREATE INDEX job_chains_downstream ON job_chains (downstream_job_id);
