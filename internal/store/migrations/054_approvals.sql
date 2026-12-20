-- Four-eyes approval (1.0.0): a team may require a second person to
-- approve running a job now, turning full tracking on or off, and
-- deleting a job, a push check, a host (agent or SSH) or a GitHub, GitLab
-- or Gitea source with its jobs. Off by default: nothing changes for a team
-- until one of its admins turns it on.
ALTER TABLE teams ADD COLUMN require_approval INTEGER NOT NULL DEFAULT 0;
ALTER TABLE teams ADD COLUMN approval_ttl_minutes INTEGER NOT NULL DEFAULT 60;

-- A request waits as pending until another editor or admin of the team
-- approves (the action then runs once, as the requester) or rejects it,
-- the requester cancels it or it expires. job_id, host_id or source_type
-- and source_id (a GitHub repository, GitLab project or Gitea repository)
-- is what it is about; once that is deleted the request stays as history.
-- team_id is the team of the job, host or source: the triggers below keep
-- it so when the target moves to another team, so a request always
-- belongs to the team that owns its target now.
CREATE TABLE approval_requests (
    id           INTEGER PRIMARY KEY,
    team_id      INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    action       TEXT NOT NULL,
    job_id       INTEGER REFERENCES jobs(id) ON DELETE SET NULL,
    host_id      INTEGER REFERENCES hosts(id) ON DELETE SET NULL,
    source_type  TEXT,
    source_id    INTEGER,
    target       TEXT NOT NULL,
    enabled      INTEGER,
    status       TEXT NOT NULL DEFAULT 'pending',
    requested_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at   INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL,
    decided_by   INTEGER REFERENCES users(id) ON DELETE SET NULL,
    decided_at   INTEGER,
    note         TEXT NOT NULL DEFAULT '',
    result       TEXT NOT NULL DEFAULT '',
    CHECK (action IN ('run_now', 'full_tracking', 'delete_job', 'delete_host', 'delete_source')),
    CHECK (source_type IS NULL OR source_type IN ('github_repo', 'gitlab_project', 'gitea_repo')),
    CHECK (action <> 'delete_source' OR source_type IS NOT NULL),
    CHECK (status IN ('pending', 'approved', 'failed', 'rejected', 'cancelled', 'expired'))
);
-- One pending request per action and target.
CREATE UNIQUE INDEX approval_requests_pending_job ON approval_requests (action, job_id) WHERE status = 'pending' AND job_id IS NOT NULL;
CREATE UNIQUE INDEX approval_requests_pending_host ON approval_requests (action, host_id) WHERE status = 'pending' AND host_id IS NOT NULL;
CREATE UNIQUE INDEX approval_requests_pending_source ON approval_requests (action, source_type, source_id) WHERE status = 'pending' AND source_id IS NOT NULL;
CREATE INDEX approval_requests_team ON approval_requests (team_id, status, created_at);
CREATE INDEX approval_requests_expiry ON approval_requests (expires_at) WHERE status = 'pending';
CREATE INDEX approval_requests_job ON approval_requests (job_id) WHERE job_id IS NOT NULL;
CREATE INDEX approval_requests_host ON approval_requests (host_id) WHERE host_id IS NOT NULL;
CREATE INDEX approval_requests_source ON approval_requests (source_type, source_id) WHERE source_id IS NOT NULL;

CREATE TRIGGER approval_requests_job_team AFTER UPDATE OF team_id ON jobs BEGIN
    UPDATE approval_requests SET team_id = COALESCE(NEW.team_id, (SELECT team_id FROM hosts WHERE id = NEW.host_id))
        WHERE job_id = NEW.id;
END;
CREATE TRIGGER approval_requests_host_team AFTER UPDATE OF team_id ON hosts BEGIN
    UPDATE approval_requests SET team_id = NEW.team_id WHERE host_id = NEW.id;
    UPDATE approval_requests SET team_id = NEW.team_id
        WHERE job_id IN (SELECT id FROM jobs WHERE host_id = NEW.id AND team_id IS NULL);
END;

-- Sources: the team follows the source, and a deleted source's requests
-- stay as history (as job_id and host_id are set to NULL), so that a new
-- source reusing its id never inherits them.
CREATE TRIGGER approval_requests_github_repo_team AFTER UPDATE OF team_id ON github_repos BEGIN
    UPDATE approval_requests SET team_id = NEW.team_id WHERE source_type = 'github_repo' AND source_id = NEW.id;
END;
CREATE TRIGGER approval_requests_github_repo_delete AFTER DELETE ON github_repos BEGIN
    UPDATE approval_requests SET source_id = NULL WHERE source_type = 'github_repo' AND source_id = OLD.id;
END;
CREATE TRIGGER approval_requests_gitlab_project_team AFTER UPDATE OF team_id ON gitlab_projects BEGIN
    UPDATE approval_requests SET team_id = NEW.team_id WHERE source_type = 'gitlab_project' AND source_id = NEW.id;
END;
CREATE TRIGGER approval_requests_gitlab_project_delete AFTER DELETE ON gitlab_projects BEGIN
    UPDATE approval_requests SET source_id = NULL WHERE source_type = 'gitlab_project' AND source_id = OLD.id;
END;
CREATE TRIGGER approval_requests_gitea_repo_team AFTER UPDATE OF team_id ON gitea_repos BEGIN
    UPDATE approval_requests SET team_id = NEW.team_id WHERE source_type = 'gitea_repo' AND source_id = NEW.id;
END;
CREATE TRIGGER approval_requests_gitea_repo_delete AFTER DELETE ON gitea_repos BEGIN
    UPDATE approval_requests SET source_id = NULL WHERE source_type = 'gitea_repo' AND source_id = OLD.id;
END;
