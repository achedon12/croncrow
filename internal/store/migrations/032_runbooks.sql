-- Runbooks (0.7.0): what to do when a job fails, in Markdown, for one job
-- or for every job carrying a tag (its own tags or its host's). A runbook
-- whose body is empty was deleted: its row stays for its history.
CREATE TABLE runbooks (
    id         INTEGER PRIMARY KEY,
    job_id     INTEGER UNIQUE REFERENCES jobs(id) ON DELETE CASCADE,
    tag        TEXT UNIQUE,
    body       TEXT NOT NULL,
    -- version: the number of the latest version saved.
    version    INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    CHECK ((job_id IS NULL) != (tag IS NULL))
);

-- Every saved version of a runbook (the 50 latest), and who saved it: the
-- account, and its email at the time. An empty body is a deletion.
CREATE TABLE runbook_versions (
    id         INTEGER PRIMARY KEY,
    runbook_id INTEGER NOT NULL REFERENCES runbooks(id) ON DELETE CASCADE,
    version    INTEGER NOT NULL,
    body       TEXT NOT NULL,
    saved_at   INTEGER NOT NULL,
    user_id    INTEGER REFERENCES users(id) ON DELETE SET NULL,
    email      TEXT NOT NULL DEFAULT '',
    UNIQUE (runbook_id, version)
);
