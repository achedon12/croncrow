-- Reliability objectives (0.9.0): a success-rate and/or a punctuality
-- objective over a rolling window of 7, 30 or 90 days, for one job, the
-- jobs carrying a tag or the jobs of a team. The numbers are computed
-- from the runs when they are read: only the objective, its alert
-- settings and its alert state are stored.
--
-- target says what the objective covers: 'job' (job_id), 'tag' (tag, the
-- jobs of team_id carrying it) or 'team' (team_id). An objective on a job
-- belongs to the job's team (team_id is NULL), any other to team_id.
-- Objectives are percentages (99.5). alert_budget_percent: alert when the
-- remaining error budget is at or below it; alert_burn_rate: alert when
-- the burn rate over both the last hour and the last 24 hours reaches it
-- (NULL: off). budget_alerting and burn_alerting are set while such an
-- alert is raised, so that it is sent once per crossing.
CREATE TABLE slos (
    id                    INTEGER PRIMARY KEY,
    name                  TEXT NOT NULL,
    description           TEXT NOT NULL DEFAULT '',
    target                TEXT NOT NULL,
    job_id                INTEGER REFERENCES jobs(id) ON DELETE CASCADE,
    tag                   TEXT NOT NULL DEFAULT '',
    team_id               INTEGER REFERENCES teams(id) ON DELETE CASCADE,
    window_days           INTEGER NOT NULL,
    success_objective     REAL,
    punctuality_objective REAL,
    alert_budget_percent  INTEGER,
    alert_burn_rate       REAL,
    budget_alerting       INTEGER NOT NULL DEFAULT 0,
    burn_alerting         INTEGER NOT NULL DEFAULT 0,
    created_by            INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at            INTEGER NOT NULL,
    updated_at            INTEGER NOT NULL,
    CHECK (target = 'job' AND job_id IS NOT NULL AND team_id IS NULL
        OR target = 'tag' AND job_id IS NULL AND tag != '' AND team_id IS NOT NULL
        OR target = 'team' AND job_id IS NULL AND team_id IS NOT NULL)
);
CREATE INDEX slos_job ON slos (job_id);
CREATE INDEX slos_team ON slos (team_id);

-- Alerts about an objective: slo_id is the objective, and team_id the
-- team of an alert about neither a job nor a host (an objective on a tag
-- or a team), for the alert lists and the channels of that team.
ALTER TABLE alerts ADD COLUMN slo_id INTEGER REFERENCES slos(id) ON DELETE SET NULL;
ALTER TABLE alerts ADD COLUMN team_id INTEGER REFERENCES teams(id) ON DELETE CASCADE;
