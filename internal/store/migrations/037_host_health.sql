-- Host health (0.8.0): agents 0.8 report the space of their host's file
-- systems, its memory and its load with every heartbeat. The latest report
-- is kept on the host (health, as JSON, and when it came), and a sample of
-- it every five minutes in host_health_samples for the charts, deleted
-- with the runs' retention.
ALTER TABLE hosts ADD COLUMN health TEXT NOT NULL DEFAULT '';
ALTER TABLE hosts ADD COLUMN health_at INTEGER;

-- An optional disk alert: when a file system of the host is fuller than
-- disk_alert_percent, a disk_space alert is raised once (disk_alerting is
-- set), and again only after every file system went back below it.
ALTER TABLE hosts ADD COLUMN disk_alert_percent INTEGER;
ALTER TABLE hosts ADD COLUMN disk_alerting INTEGER NOT NULL DEFAULT 0;

-- data: the used percentages of each mount point, memory and swap, and the
-- load averages, as compact JSON.
CREATE TABLE host_health_samples (
    host_id INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    at      INTEGER NOT NULL,
    data    TEXT NOT NULL,
    PRIMARY KEY (host_id, at)
) WITHOUT ROWID;
