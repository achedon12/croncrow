-- Duration anomalies (0.8.0): when a run ends, its duration is compared
-- with the job's previous finished runs (median and median absolute
-- deviation, at least ten runs). duration_anomaly is 'long' or 'short'
-- for a run far off the usual, NULL otherwise or when the run was not
-- compared (too few runs before it, runs recorded before 0.8.0);
-- expected_duration_ms is the median it was compared with.
ALTER TABLE runs ADD COLUMN duration_anomaly TEXT;
ALTER TABLE runs ADD COLUMN expected_duration_ms INTEGER;

-- The job's anomaly alert: '' (off), 'long' (much longer runs only) or
-- 'both' (much longer or much shorter runs).
ALTER TABLE jobs ADD COLUMN anomaly_alert TEXT NOT NULL DEFAULT '';
