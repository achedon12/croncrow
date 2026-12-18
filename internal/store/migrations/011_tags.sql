-- Tags: short labels an admin puts on jobs and hosts (a host's tags apply to
-- all its jobs). They filter the lists, scope silences (tag set: every job
-- and host carrying it) and route notifications: a channel with tags only
-- gets the alerts of jobs or hosts carrying one of them, and never those
-- carrying one of its exclude_tags (both comma separated, empty: no filter).
CREATE TABLE job_tags (
    job_id INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    tag    TEXT NOT NULL,
    PRIMARY KEY (job_id, tag)
);
CREATE INDEX job_tags_tag ON job_tags(tag);

CREATE TABLE host_tags (
    host_id INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    tag     TEXT NOT NULL,
    PRIMARY KEY (host_id, tag)
);
CREATE INDEX host_tags_tag ON host_tags(tag);

ALTER TABLE silences ADD COLUMN tag TEXT;
ALTER TABLE channels ADD COLUMN tags TEXT NOT NULL DEFAULT '';
ALTER TABLE channels ADD COLUMN exclude_tags TEXT NOT NULL DEFAULT '';
