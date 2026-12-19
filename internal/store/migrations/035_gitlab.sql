-- GitLab CI (0.8.0): the pipeline schedules of GitLab projects, on
-- gitlab.com or a self-hosted GitLab, read through the GitLab API. Each
-- schedule is a job of type 'gitlab' on a single virtual host of kind
-- 'gitlab', which no agent can authenticate as (its key hash is not a
-- SHA-256 value) and which the host lists leave out, like GitHub's.
INSERT INTO hosts (hostname, timezone, api_key_hash, created_at, kind, allow_crontab_edits)
VALUES ('GitLab', 'UTC', 'gitlab:no-key', CAST(strftime('%s', 'now') AS INTEGER), 'gitlab', 0);

-- A project and how to read it. base_url is the GitLab it lives on
-- (https://gitlab.com, or a self-hosted one), path its full path
-- (group/subgroup/project). token is the access token, sealed (AES-256-GCM)
-- with the server's CRONCROW_SECRET_KEY together with the base URL it was
-- given for, so it is never sent anywhere else: it never leaves the server,
-- token_hint is what is shown of it. The schedules' jobs belong to the
-- project's team.
--
-- The poll state, as for GitHub repositories: next_poll_at is when the next
-- poll is due, failures counts the polls that failed in a row.
CREATE TABLE gitlab_projects (
    id                   INTEGER PRIMARY KEY,
    base_url             TEXT NOT NULL COLLATE NOCASE,
    path                 TEXT NOT NULL COLLATE NOCASE,
    token                BLOB NOT NULL,
    token_hint           TEXT NOT NULL,
    interval_seconds     INTEGER NOT NULL DEFAULT 300,
    team_id              INTEGER NOT NULL DEFAULT 1,
    web_url              TEXT NOT NULL DEFAULT '',
    last_poll_at         INTEGER,
    last_success_at      INTEGER,
    last_error           TEXT NOT NULL DEFAULT '',
    last_warning         TEXT NOT NULL DEFAULT '',
    last_duration_ms     INTEGER,
    next_poll_at         INTEGER,
    failures             INTEGER NOT NULL DEFAULT 0,
    rate_limit_remaining INTEGER,
    rate_limit_reset_at  INTEGER,
    created_at           INTEGER NOT NULL,
    UNIQUE (base_url, path)
);
CREATE INDEX gitlab_projects_team ON gitlab_projects (team_id);

-- Which project and pipeline schedule a job comes from. Deleting a project
-- deletes its jobs (the store does it, in the same transaction).
CREATE TABLE gitlab_schedules (
    job_id      INTEGER PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE,
    project_id  INTEGER NOT NULL REFERENCES gitlab_projects(id) ON DELETE CASCADE,
    schedule_id INTEGER NOT NULL,
    ref         TEXT NOT NULL DEFAULT '',
    web_url     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX gitlab_schedules_project ON gitlab_schedules (project_id);
