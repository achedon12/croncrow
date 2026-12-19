-- Teams (0.7.0): hosts, jobs, push checks, status pages, SSH hosts and
-- enrollment tokens belong to a team; accounts get a role in each team
-- they are a member of (admin, editor or viewer). Server administrators
-- (users.role = 'admin') see and manage every team.
--
-- An existing installation moves everything into the default team (id 1),
-- and its read-only accounts become viewers of it: they keep seeing what
-- they saw before.
CREATE TABLE teams (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE COLLATE NOCASE,
    created_at INTEGER NOT NULL
);
INSERT INTO teams (id, name, created_at) VALUES (1, 'Default', CAST(strftime('%s', 'now') AS INTEGER));

CREATE TABLE team_members (
    team_id    INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role       TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (team_id, user_id)
);
CREATE INDEX team_members_user ON team_members (user_id);

-- Read-only accounts were "viewer"; the global role is now "member", whose
-- rights come from its teams.
INSERT INTO team_members (team_id, user_id, role, created_at)
    SELECT 1, id, 'viewer', CAST(strftime('%s', 'now') AS INTEGER) FROM users WHERE role != 'admin';
UPDATE users SET role = 'member' WHERE role != 'admin';

-- SQLite cannot add a NOT NULL column with a foreign key: the store
-- checks these team ids itself, and a team is only deleted once nothing
-- belongs to it.
--
-- A host's team is its jobs' team. A job's own team_id (push checks,
-- GitHub workflows, or a job moved to another team) overrides it.
ALTER TABLE hosts ADD COLUMN team_id INTEGER NOT NULL DEFAULT 1;
ALTER TABLE jobs ADD COLUMN team_id INTEGER REFERENCES teams(id);
UPDATE jobs SET team_id = 1 WHERE type = 'push';
CREATE INDEX hosts_team ON hosts (team_id);
CREATE INDEX jobs_team ON jobs (team_id);

-- The team the hosts enrolled with a token join.
ALTER TABLE enrollment_tokens ADD COLUMN team_id INTEGER NOT NULL DEFAULT 1;
ALTER TABLE status_pages ADD COLUMN team_id INTEGER NOT NULL DEFAULT 1;
-- Silences on a tag: NULL for every team (server administrators only).
-- Silences on a host or a job belong to that host's or job's team.
ALTER TABLE silences ADD COLUMN team_id INTEGER REFERENCES teams(id) ON DELETE CASCADE;
-- Channels: NULL for every team, else only that team's alerts.
ALTER TABLE channels ADD COLUMN team_id INTEGER REFERENCES teams(id) ON DELETE CASCADE;
-- API tokens: NULL sees what the account that created it sees, else
-- only that team (within what the account sees).
ALTER TABLE api_tokens ADD COLUMN team_id INTEGER REFERENCES teams(id) ON DELETE CASCADE;
