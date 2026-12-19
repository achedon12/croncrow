-- GitHub Actions (0.7.0): the scheduled workflows of GitHub repositories,
-- read through the GitHub API. Each "on: schedule" cron of a workflow is a
-- job of type 'github' on a single virtual host of kind 'github', which no
-- agent can authenticate as (its key hash is not a SHA-256 value) and which
-- the host lists leave out, like the push checks' host.
INSERT INTO hosts (hostname, timezone, api_key_hash, created_at, kind, allow_crontab_edits)
VALUES ('GitHub', 'UTC', 'github:no-key', CAST(strftime('%s', 'now') AS INTEGER), 'github', 0);

-- A repository and how to read it. token is the access token, sealed
-- (AES-256-GCM) with the server's CRONCROW_SECRET_KEY: it never leaves the
-- server, token_hint is what is shown of it. The workflows' jobs belong to
-- the repository's team (their own jobs.team_id, as they share the host).
--
-- The poll state: next_poll_at is when the next poll is due (the interval,
-- backed off after failures, held back by GitHub's rate limits);
-- failures counts the polls that failed in a row.
CREATE TABLE github_repos (
    id                   INTEGER PRIMARY KEY,
    owner                TEXT NOT NULL COLLATE NOCASE,
    name                 TEXT NOT NULL COLLATE NOCASE,
    token                BLOB NOT NULL,
    token_hint           TEXT NOT NULL,
    interval_seconds     INTEGER NOT NULL DEFAULT 300,
    team_id              INTEGER NOT NULL DEFAULT 1,
    default_branch       TEXT NOT NULL DEFAULT '',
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
    UNIQUE (owner, name)
);
CREATE INDEX github_repos_team ON github_repos (team_id);

-- Which repository and workflow a job comes from. Deleting a repository
-- deletes its jobs (the store does it, in the same transaction).
CREATE TABLE github_workflows (
    job_id      INTEGER PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE,
    repo_id     INTEGER NOT NULL REFERENCES github_repos(id) ON DELETE CASCADE,
    workflow_id INTEGER NOT NULL,
    path        TEXT NOT NULL,
    html_url    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX github_workflows_repo ON github_workflows (repo_id);

-- A link to the run elsewhere: the workflow run's page on GitHub.
ALTER TABLE runs ADD COLUMN external_url TEXT NOT NULL DEFAULT '';
