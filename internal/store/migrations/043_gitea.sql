-- Gitea and Forgejo Actions (0.9.0): the scheduled workflows of
-- repositories on a Gitea or Forgejo (Codeberg, or a self-hosted one),
-- read through their API. Each "on: schedule" cron of a workflow is a job
-- of type 'gitea' on a single virtual host of kind 'gitea', which no agent
-- can authenticate as (its key hash is not a SHA-256 value) and which the
-- host lists leave out, like GitHub's and GitLab's.
INSERT INTO hosts (hostname, timezone, api_key_hash, created_at, kind, allow_crontab_edits)
VALUES ('Gitea', 'UTC', 'gitea:no-key', CAST(strftime('%s', 'now') AS INTEGER), 'gitea', 0);

-- A repository and how to read it. base_url is the Gitea or Forgejo it
-- lives on, flavour which of the two it is ('gitea' or 'forgejo': the
-- workflow folders it reads and the names shown). token is the access
-- token, sealed (AES-256-GCM) with the server's CRONCROW_SECRET_KEY
-- together with the base URL it was given for, so it is never sent
-- anywhere else: it never leaves the server, token_hint is what is shown
-- of it. The workflows' jobs belong to the repository's team.
--
-- The poll state, as for GitLab projects: next_poll_at is when the next
-- poll is due, failures counts the polls that failed in a row.
CREATE TABLE gitea_repos (
    id                   INTEGER PRIMARY KEY,
    base_url             TEXT NOT NULL COLLATE NOCASE,
    flavour              TEXT NOT NULL DEFAULT 'gitea',
    owner                TEXT NOT NULL COLLATE NOCASE,
    name                 TEXT NOT NULL COLLATE NOCASE,
    token                BLOB NOT NULL,
    token_hint           TEXT NOT NULL,
    interval_seconds     INTEGER NOT NULL DEFAULT 300,
    team_id              INTEGER NOT NULL DEFAULT 1,
    default_branch       TEXT NOT NULL DEFAULT '',
    web_url              TEXT NOT NULL DEFAULT '',
    last_poll_at         INTEGER,
    last_success_at      INTEGER,
    last_error           TEXT NOT NULL DEFAULT '',
    last_warning         TEXT NOT NULL DEFAULT '',
    last_duration_ms     INTEGER,
    next_poll_at         INTEGER,
    failures             INTEGER NOT NULL DEFAULT 0,
    created_at           INTEGER NOT NULL,
    UNIQUE (base_url, owner, name)
);
CREATE INDEX gitea_repos_team ON gitea_repos (team_id);

-- Which repository and workflow file a job comes from. Deleting a
-- repository deletes its jobs (the store does it, in the same
-- transaction).
CREATE TABLE gitea_workflows (
    job_id   INTEGER PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE,
    repo_id  INTEGER NOT NULL REFERENCES gitea_repos(id) ON DELETE CASCADE,
    path     TEXT NOT NULL,
    html_url TEXT NOT NULL DEFAULT ''
);
CREATE INDEX gitea_workflows_repo ON gitea_workflows (repo_id);
