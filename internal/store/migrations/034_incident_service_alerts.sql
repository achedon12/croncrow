-- PagerDuty and Opsgenie channels (0.8.0): which incident service channel
-- opened an alert for which incident, so that the alert is resolved there
-- when the incident closes (and only there).
CREATE TABLE incident_service_alerts (
    incident_id INTEGER NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
    channel_id  INTEGER NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    created_at  INTEGER NOT NULL,
    PRIMARY KEY (incident_id, channel_id)
);
CREATE INDEX incident_service_alerts_channel ON incident_service_alerts (channel_id);
