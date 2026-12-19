-- Duplicates across hosts (0.8.0): the same command on the same schedule
-- on several hosts is found when asked, never stored. A group marked as
-- intended is kept here, by its fingerprint (a hash of the normalised
-- command, schedule and time zone), with the jobs it had then (job_ids,
-- comma-separated): a job that joins the group later shows it again.
-- Ids of deleted jobs are simply never matched.
CREATE TABLE duplicate_intents (
    fingerprint TEXT PRIMARY KEY,
    job_ids     TEXT NOT NULL,
    note        TEXT NOT NULL DEFAULT '',
    actor       TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL
);
