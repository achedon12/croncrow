-- Audit log stream (1.0.0): every audit entry is posted, in order, to a
-- webhook the server administrators choose, signed with HMAC-SHA256.
-- One row at most (id 1). The signing secret is sealed with
-- CRONCROW_SECRET_KEY together with the URL (secret, NULL: none):
-- another URL needs it again. Where the stream is in the audit log is
-- the event_cursors row "audit.webhook" (057), moved only once the
-- webhook answered 2xx.
CREATE TABLE audit_webhook (
    id                INTEGER PRIMARY KEY CHECK (id = 1),
    enabled           INTEGER NOT NULL DEFAULT 0,
    url               TEXT NOT NULL DEFAULT '',
    secret            BLOB,
    last_delivered_id INTEGER,
    last_delivered_at INTEGER,
    last_error        TEXT NOT NULL DEFAULT '',
    last_error_at     INTEGER,
    updated_at        INTEGER NOT NULL
);
