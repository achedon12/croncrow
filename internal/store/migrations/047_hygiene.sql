-- Crontab hygiene (0.9.0). cron_env: the environment a cron line runs
-- with, as the agent reports it (JSON: path, shell, names of the other
-- variables); NULL when the agent does not report it (older than 0.9.0),
-- which leaves out the checks that need it.
ALTER TABLE jobs ADD COLUMN cron_env TEXT;

-- A hygiene check ignored for a job, with why and by whom. Removed with
-- the job.
CREATE TABLE hygiene_ignores (
    job_id     INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    check_id   TEXT NOT NULL,
    note       TEXT NOT NULL DEFAULT '',
    actor      TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    PRIMARY KEY (job_id, check_id)
);
