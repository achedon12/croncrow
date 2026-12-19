-- Disk fill forecast (0.9.0): when each file system of a host will be
-- full, from the trend of its used space over the last days (computed
-- from host_health_samples when read, nothing stored).
--
-- An optional alert per host: when a file system will be full in less
-- than disk_forecast_days days (NULL: off), a disk_space alert is raised
-- once for it, and a row of host_disk_forecast_alerts kept until it
-- recovers.
ALTER TABLE hosts ADD COLUMN disk_forecast_days INTEGER;

CREATE TABLE host_disk_forecast_alerts (
    host_id INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    mount   TEXT NOT NULL,
    since   INTEGER NOT NULL,
    PRIMARY KEY (host_id, mount)
) WITHOUT ROWID;

-- The file system a forecast's disk_space alert is about (NULL for the
-- disk alert threshold's), so that each one is resolved on its own.
ALTER TABLE alerts ADD COLUMN disk_mount TEXT;
