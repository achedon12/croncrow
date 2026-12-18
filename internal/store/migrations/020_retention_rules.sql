-- Retention per job or per tag (0.4.0), overriding the global number of
-- days for the runs of those jobs. A job's own rule wins; among the rules
-- of its tags, the longest.
CREATE TABLE retention_rules (
    id         INTEGER PRIMARY KEY,
    scope      TEXT NOT NULL,
    job_id     INTEGER REFERENCES jobs(id) ON DELETE CASCADE,
    tag        TEXT NOT NULL DEFAULT '',
    days       INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX retention_rules_job ON retention_rules (job_id) WHERE scope = 'job';
CREATE UNIQUE INDEX retention_rules_tag ON retention_rules (tag) WHERE scope = 'tag';
