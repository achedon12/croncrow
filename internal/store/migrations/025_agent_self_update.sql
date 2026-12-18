-- Agent self-update (0.5.0): whether the agent allows it (self_update in
-- agent.yml, sent in its heartbeats), and the latest update an admin
-- requested, with the progress the agent reports. The instruction carries
-- the version to install.
ALTER TABLE hosts ADD COLUMN self_update INTEGER NOT NULL DEFAULT 0;
ALTER TABLE hosts ADD COLUMN update_version TEXT NOT NULL DEFAULT '';
ALTER TABLE hosts ADD COLUMN update_state TEXT NOT NULL DEFAULT '';
ALTER TABLE hosts ADD COLUMN update_message TEXT NOT NULL DEFAULT '';
ALTER TABLE hosts ADD COLUMN update_requested_at INTEGER;
ALTER TABLE hosts ADD COLUMN update_requested_by INTEGER REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE hosts ADD COLUMN update_changed_at INTEGER;
ALTER TABLE instructions ADD COLUMN version TEXT NOT NULL DEFAULT '';
