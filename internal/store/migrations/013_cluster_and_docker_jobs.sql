-- Kubernetes CronJobs and Ofelia jobs (0.3.0): a CronJob can be suspended
-- (no run is expected meanwhile); an Ofelia job runs in a container; both
-- can name a container image.
ALTER TABLE jobs ADD COLUMN suspended INTEGER NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN container TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN image TEXT NOT NULL DEFAULT '';
