-- Resource usage of fully tracked runs (0.7.0), as the agent reports it
-- with the run's final event: CPU time in user mode and in the kernel
-- (milliseconds), the largest resident set of one process of the run, and
-- the bytes read from and written to storage. NULL when not reported
-- (agents before 0.7.0, runs that are not fully tracked, Windows, or a
-- platform without the number).
ALTER TABLE runs ADD COLUMN cpu_user_ms INTEGER;
ALTER TABLE runs ADD COLUMN cpu_system_ms INTEGER;
ALTER TABLE runs ADD COLUMN max_rss_bytes INTEGER;
ALTER TABLE runs ADD COLUMN io_read_bytes INTEGER;
ALTER TABLE runs ADD COLUMN io_write_bytes INTEGER;

-- Resource alerts: a job may be given a maximum memory (MB) and a maximum
-- CPU time (seconds) per run; NULL is off.
ALTER TABLE jobs ADD COLUMN max_memory_mb INTEGER;
ALTER TABLE jobs ADD COLUMN max_cpu_seconds INTEGER;
