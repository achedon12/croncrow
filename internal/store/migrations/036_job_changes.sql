-- History of schedule changes (0.8.0): what an inventory showed changed in
-- a job's definition. kind is 'changed' (fields changed in place, or a
-- crontab line edited: then related_job_id is the job it replaces),
-- 'replaced' (on the job an edited line used to be, related_job_id being
-- the job that replaces it), 'appeared', 'removed' or 'restored'. fields
-- is a JSON object of the changed fields only, {"schedule": {"old": "...",
-- "new": "..."}, ...}. host_id is kept for the fleet-wide list.
CREATE TABLE job_changes (
    id             INTEGER PRIMARY KEY,
    job_id         INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    host_id        INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    kind           TEXT NOT NULL,
    related_job_id INTEGER REFERENCES jobs(id) ON DELETE SET NULL,
    fields         TEXT NOT NULL DEFAULT '{}',
    at             INTEGER NOT NULL
);
CREATE INDEX job_changes_job ON job_changes (job_id, at);
CREATE INDEX job_changes_host ON job_changes (host_id, at);
CREATE INDEX job_changes_at ON job_changes (at);
