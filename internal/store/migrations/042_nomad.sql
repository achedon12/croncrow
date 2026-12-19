-- Nomad periodic jobs (0.9.0): whether a job does not start while its
-- previous run is still going (Periodic.ProhibitOverlap). Agents report it
-- for jobs of type 'nomad' only; 0 for every other job.
ALTER TABLE jobs ADD COLUMN prohibit_overlap INTEGER NOT NULL DEFAULT 0;
