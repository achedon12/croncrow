-- Public holidays and freeze periods (0.9.0). A calendar belongs to a
-- team and has a time zone; its entries are holidays (whole days, from
-- start_at to end_at included, 'YYYY-MM-DD') or freeze periods (from
-- start_at included to end_at excluded, 'YYYY-MM-DDTHH:MM'), both in the
-- calendar's time zone. source tells the entries typed in ('manual') from
-- those imported from an iCalendar file ('ical'), which a new import may
-- replace.
--
-- A calendar covers the jobs of its team attached to it, and those
-- carrying one of its tags (or whose host does). A job with skip_holidays
-- is not expected on the holidays of the calendars covering it: no missed
-- run is recorded for them. alert_freeze: a run that starts during one of
-- the calendar's freeze periods raises a freeze alert (it is flagged
-- in_freeze either way).
CREATE TABLE holiday_calendars (
    id           INTEGER PRIMARY KEY,
    team_id      INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    timezone     TEXT NOT NULL DEFAULT 'UTC',
    alert_freeze INTEGER NOT NULL DEFAULT 0,
    created_by   INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
);
CREATE INDEX holiday_calendars_team ON holiday_calendars (team_id);

CREATE TABLE holiday_entries (
    id          INTEGER PRIMARY KEY,
    calendar_id INTEGER NOT NULL REFERENCES holiday_calendars(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL,
    label       TEXT NOT NULL,
    start_at    TEXT NOT NULL,
    end_at      TEXT NOT NULL,
    source      TEXT NOT NULL DEFAULT 'manual',
    created_at  INTEGER NOT NULL,
    CHECK (kind IN ('holiday', 'freeze') AND source IN ('manual', 'ical') AND start_at <= end_at)
);
CREATE INDEX holiday_entries_calendar ON holiday_entries (calendar_id, kind, start_at);

CREATE TABLE holiday_calendar_jobs (
    calendar_id INTEGER NOT NULL REFERENCES holiday_calendars(id) ON DELETE CASCADE,
    job_id      INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    PRIMARY KEY (calendar_id, job_id)
);
CREATE INDEX holiday_calendar_jobs_job ON holiday_calendar_jobs (job_id);

-- A calendar only covers jobs of its team: a job that leaves it (moved
-- to another team, or its host moved while the job follows its host's
-- team) is detached from the calendars of its former team.
CREATE TRIGGER holiday_calendar_jobs_job_team AFTER UPDATE OF team_id ON jobs BEGIN
    DELETE FROM holiday_calendar_jobs WHERE job_id = NEW.id AND calendar_id IN (SELECT id FROM holiday_calendars
        WHERE team_id IS NOT COALESCE(NEW.team_id, (SELECT team_id FROM hosts WHERE id = NEW.host_id)));
END;
CREATE TRIGGER holiday_calendar_jobs_host_team AFTER UPDATE OF team_id ON hosts BEGIN
    DELETE FROM holiday_calendar_jobs WHERE job_id IN (SELECT id FROM jobs WHERE host_id = NEW.id AND team_id IS NULL)
        AND calendar_id IN (SELECT id FROM holiday_calendars WHERE team_id IS NOT NEW.team_id);
END;

CREATE TABLE holiday_calendar_tags (
    calendar_id INTEGER NOT NULL REFERENCES holiday_calendars(id) ON DELETE CASCADE,
    tag         TEXT NOT NULL,
    PRIMARY KEY (calendar_id, tag)
);

ALTER TABLE jobs ADD COLUMN skip_holidays INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runs ADD COLUMN in_freeze INTEGER NOT NULL DEFAULT 0;
