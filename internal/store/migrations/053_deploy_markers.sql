-- Deployment markers (1.0.0): a deploy or release a team records, from
-- its CI with an API token of the deploys:write scope or by hand, on one
-- job, one host or a tag of the team's jobs. They are drawn on the charts
-- and incident timelines; url is shown as a link, never fetched. team_id
-- is the marker's team: that of its job or host, kept in step by the
-- triggers below when they move, or the one asked for a tag. A marker
-- goes with its job, host or team.
CREATE TABLE deploy_markers (
    id          INTEGER PRIMARY KEY,
    team_id     INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    job_id      INTEGER REFERENCES jobs(id) ON DELETE CASCADE,
    host_id     INTEGER REFERENCES hosts(id) ON DELETE CASCADE,
    tag         TEXT,
    title       TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    url         TEXT NOT NULL DEFAULT '',
    at          INTEGER NOT NULL,
    created_at  INTEGER NOT NULL,
    created_by  INTEGER REFERENCES users(id) ON DELETE SET NULL,
    token_name  TEXT NOT NULL DEFAULT '',
    CHECK ((job_id IS NOT NULL) + (host_id IS NOT NULL) + (tag IS NOT NULL) = 1)
);
CREATE INDEX deploy_markers_team ON deploy_markers (team_id, at);
CREATE INDEX deploy_markers_job ON deploy_markers (job_id, at) WHERE job_id IS NOT NULL;
CREATE INDEX deploy_markers_host ON deploy_markers (host_id, at) WHERE host_id IS NOT NULL;
CREATE INDEX deploy_markers_at ON deploy_markers (at);

-- A job or a host that moves to another team takes its markers along.
CREATE TRIGGER deploy_markers_job_team AFTER UPDATE OF team_id ON jobs BEGIN
    UPDATE deploy_markers SET team_id = COALESCE(NEW.team_id, (SELECT team_id FROM hosts WHERE id = NEW.host_id))
        WHERE job_id = NEW.id;
END;
CREATE TRIGGER deploy_markers_host_team AFTER UPDATE OF team_id ON hosts BEGIN
    UPDATE deploy_markers SET team_id = NEW.team_id WHERE host_id = NEW.id;
    UPDATE deploy_markers SET team_id = NEW.team_id
        WHERE job_id IN (SELECT id FROM jobs WHERE host_id = NEW.id AND team_id IS NULL);
END;
