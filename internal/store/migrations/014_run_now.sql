-- Run now (0.4.0): an admin can ask an agent to start a job at once, when
-- the agent allows it (allow_run_now in agent.yml, off by default). The
-- instruction remembers who asked; the run it starts is marked manual, and
-- manual runs never stand in for a scheduled one in missed-run detection.
ALTER TABLE hosts ADD COLUMN allow_run_now INTEGER NOT NULL DEFAULT 0;
ALTER TABLE instructions ADD COLUMN user_id INTEGER REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE runs ADD COLUMN manual INTEGER NOT NULL DEFAULT 0;
