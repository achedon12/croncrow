-- Status badges, opt-in per job: a random id makes the public badge URL.
ALTER TABLE jobs ADD COLUMN badge_id TEXT;
CREATE UNIQUE INDEX jobs_badge_id ON jobs(badge_id) WHERE badge_id IS NOT NULL;
