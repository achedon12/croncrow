-- Acknowledge or snooze from the notification (1.0.0). A notification
-- about an open incident carries a set of links: acknowledge, and snooze
-- the job for 1, 4 or 24 hours. action says what a link does: the links
-- made before the upgrade acknowledge, as they did. The links of one
-- notification share a batch: using one spends the others
-- (sibling_used), so one notification allows one action. channel_id is
-- the channel the link was sent to (NULL before the upgrade, and for the
-- links of no channel): it must still cover the incident's team when the
-- link is used.
ALTER TABLE ack_tokens ADD COLUMN action TEXT NOT NULL DEFAULT 'ack';
ALTER TABLE ack_tokens ADD COLUMN batch TEXT;
ALTER TABLE ack_tokens ADD COLUMN channel_id INTEGER;
ALTER TABLE ack_tokens ADD COLUMN sibling_used INTEGER NOT NULL DEFAULT 0;
CREATE INDEX ack_tokens_batch ON ack_tokens (batch) WHERE batch IS NOT NULL;
CREATE INDEX ack_tokens_incident ON ack_tokens (incident_id);

-- Who made a silence, when it was not a person through the interface or
-- the API: 'link:<channel>' for a snooze link. incident_id is the
-- incident a snooze link was about.
ALTER TABLE silences ADD COLUMN created_by TEXT NOT NULL DEFAULT '';
ALTER TABLE silences ADD COLUMN incident_id INTEGER REFERENCES incidents(id) ON DELETE SET NULL;
