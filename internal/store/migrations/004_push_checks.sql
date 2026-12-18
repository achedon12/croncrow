-- Push checks: jobs Croncrow cannot discover (other machines, containers,
-- CI jobs…) report themselves by calling a ping URL. Each one is a job of
-- type 'push' on a single virtual host of kind 'push', which no agent can
-- authenticate as (its key hash is not a SHA-256 value) and which the host
-- lists leave out.
ALTER TABLE hosts ADD COLUMN kind TEXT NOT NULL DEFAULT 'agent';
INSERT INTO hosts (hostname, timezone, api_key_hash, created_at, kind, allow_crontab_edits)
VALUES ('push checks', 'UTC', 'push-checks:no-key', CAST(strftime('%s', 'now') AS INTEGER), 'push', 0);

-- The ping URL of a check is /ping/<uuid>. The job keeps the name (in
-- description), the cron schedule and time zone, the grace period and every
-- run; a check expected every N seconds has period_seconds set instead of a
-- schedule.
CREATE TABLE push_checks (
    job_id         INTEGER PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE,
    uuid           TEXT NOT NULL UNIQUE,
    period_seconds INTEGER
);
