-- Duplicates across hosts (0.8.0): the same command on the same schedule
-- on several hosts is found when asked, never stored. Marking a group as
-- intended is kept per job: one row for each job of the group marked, by
-- the group's fingerprint (a hash of the normalised command, schedule and
-- time zone). A group is intended for someone when every job of it they
-- see has a row, so a job that joins the group later shows it again, and
-- the note and the author of a row are only shown to those who see its
-- job. Rows go with their job.
CREATE TABLE duplicate_intents (
    fingerprint TEXT NOT NULL,
    job_id      INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    note        TEXT NOT NULL DEFAULT '',
    actor       TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    PRIMARY KEY (fingerprint, job_id)
);
CREATE INDEX duplicate_intents_job ON duplicate_intents (job_id);
