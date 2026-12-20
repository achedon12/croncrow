-- Retention policies per team (1.0.0). A rule now also has the scope
-- 'team' (team_id, one rule per team, managed by the team's admins), and
-- may limit the output kept per run (max_output_bytes, 0: no limit) as
-- well as, or instead of, the number of days (days 0: the rule leaves
-- the days to the rules below it). For each job the most specific rule
-- that sets a value wins: its own, then its tags' (the longest days, the
-- largest output), then its team's, then the global retention. The team
-- of a job is read at cleanup time (its own, else its host's), so a team
-- rule follows the jobs that move; a team's rule goes with the team.
ALTER TABLE retention_rules ADD COLUMN team_id INTEGER REFERENCES teams(id) ON DELETE CASCADE;
ALTER TABLE retention_rules ADD COLUMN max_output_bytes INTEGER NOT NULL DEFAULT 0;
CREATE UNIQUE INDEX retention_rules_team ON retention_rules (team_id) WHERE scope = 'team';
