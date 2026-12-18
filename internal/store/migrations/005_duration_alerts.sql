-- Duration alerts: a job may have a maximum runtime (an alert while a run is
-- still going past it), and be flagged when a run takes much longer than
-- its median (slow_factor times; NULL follows the server's setting, 0 is
-- off). duration_alerted keeps a run from being alerted twice.
ALTER TABLE jobs ADD COLUMN max_runtime_seconds INTEGER;
ALTER TABLE jobs ADD COLUMN slow_factor REAL;
ALTER TABLE runs ADD COLUMN duration_alerted INTEGER NOT NULL DEFAULT 0;

-- Channels that send failures also send duration alerts, which only fire
-- for jobs given a maximum runtime, or once slow detection is turned on.
UPDATE channels SET events = events || ',duration' WHERE (',' || events || ',') LIKE '%,failure,%';
