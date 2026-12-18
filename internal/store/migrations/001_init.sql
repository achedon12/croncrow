CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE users (
    id            INTEGER PRIMARY KEY,
    email         TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    created_at    INTEGER NOT NULL
);

CREATE TABLE sessions (
    id_hash    TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    csrf_token TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);

CREATE TABLE enrollment_tokens (
    id           INTEGER PRIMARY KEY,
    name         TEXT NOT NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    prefix       TEXT NOT NULL,
    created_at   INTEGER NOT NULL,
    expires_at   INTEGER,
    revoked_at   INTEGER,
    last_used_at INTEGER,
    uses         INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE hosts (
    id                  INTEGER PRIMARY KEY,
    hostname            TEXT NOT NULL,
    os                  TEXT NOT NULL DEFAULT '',
    kernel              TEXT NOT NULL DEFAULT '',
    arch                TEXT NOT NULL DEFAULT '',
    timezone            TEXT NOT NULL DEFAULT 'UTC',
    agent_version       TEXT NOT NULL DEFAULT '',
    log_source          TEXT NOT NULL DEFAULT '',
    allow_crontab_edits INTEGER NOT NULL DEFAULT 1,
    api_key_hash        TEXT NOT NULL UNIQUE,
    enrollment_token_id INTEGER REFERENCES enrollment_tokens(id) ON DELETE SET NULL,
    created_at          INTEGER NOT NULL,
    last_seen_at        INTEGER,
    heartbeat_interval  INTEGER NOT NULL DEFAULT 60,
    offline             INTEGER NOT NULL DEFAULT 0,
    spool_size          INTEGER NOT NULL DEFAULT 0,
    remote_addr         TEXT NOT NULL DEFAULT ''
);

CREATE TABLE jobs (
    id               INTEGER PRIMARY KEY,
    host_id          INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    key              TEXT NOT NULL,
    type             TEXT NOT NULL,
    source           TEXT NOT NULL DEFAULT '',
    line             INTEGER NOT NULL DEFAULT 0,
    user             TEXT NOT NULL DEFAULT '',
    schedule         TEXT NOT NULL DEFAULT '',
    timezone         TEXT NOT NULL DEFAULT '',
    command          TEXT NOT NULL DEFAULT '',
    unit             TEXT NOT NULL DEFAULT '',
    service          TEXT NOT NULL DEFAULT '',
    description      TEXT NOT NULL DEFAULT '',
    next_run_at      INTEGER,
    last_trigger_at  INTEGER,
    full_tracking    INTEGER NOT NULL DEFAULT 0,
    trackable        INTEGER NOT NULL DEFAULT 0,
    tracking_pending INTEGER,
    tracking_error   TEXT NOT NULL DEFAULT '',
    grace_seconds    INTEGER,
    muted            INTEGER NOT NULL DEFAULT 0,
    status           TEXT NOT NULL DEFAULT 'unknown',
    alert_state      TEXT NOT NULL DEFAULT 'ok',
    last_run_at      INTEGER,
    first_seen_at    INTEGER NOT NULL,
    checked_until    INTEGER,
    expected_at      INTEGER,
    removed_at       INTEGER,
    UNIQUE (host_id, key)
);

CREATE TABLE runs (
    id               INTEGER PRIMARY KEY,
    job_id           INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    host_id          INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    agent_run_id     TEXT,
    source           TEXT NOT NULL DEFAULT '',
    status           TEXT NOT NULL,
    scheduled_at     INTEGER,
    started_at       INTEGER NOT NULL,
    ended_at         INTEGER,
    exit_code        INTEGER,
    duration_ms      INTEGER,
    output           TEXT NOT NULL DEFAULT '',
    output_truncated INTEGER NOT NULL DEFAULT 0,
    UNIQUE (host_id, agent_run_id)
);
CREATE INDEX runs_job_started ON runs (job_id, started_at DESC);
CREATE INDEX runs_started ON runs (started_at);
CREATE INDEX runs_status ON runs (status, started_at DESC);

CREATE TABLE instructions (
    id           INTEGER PRIMARY KEY,
    host_id      INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    job_id       INTEGER REFERENCES jobs(id) ON DELETE CASCADE,
    type         TEXT NOT NULL,
    job_key      TEXT NOT NULL DEFAULT '',
    enabled      INTEGER NOT NULL DEFAULT 0,
    created_at   INTEGER NOT NULL,
    delivered_at INTEGER,
    done_at      INTEGER,
    ok           INTEGER,
    error        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX instructions_pending ON instructions (host_id, done_at);

CREATE TABLE channels (
    id           INTEGER PRIMARY KEY,
    name         TEXT NOT NULL,
    type         TEXT NOT NULL,
    config       TEXT NOT NULL DEFAULT '{}',
    events       TEXT NOT NULL DEFAULT '',
    enabled      INTEGER NOT NULL DEFAULT 1,
    created_at   INTEGER NOT NULL,
    last_sent_at INTEGER,
    last_error   TEXT NOT NULL DEFAULT ''
);

CREATE TABLE alerts (
    id         INTEGER PRIMARY KEY,
    type       TEXT NOT NULL,
    host_id    INTEGER REFERENCES hosts(id) ON DELETE CASCADE,
    job_id     INTEGER REFERENCES jobs(id) ON DELETE CASCADE,
    run_id     INTEGER REFERENCES runs(id) ON DELETE SET NULL,
    title      TEXT NOT NULL,
    message    TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    resolved_at INTEGER
);
CREATE INDEX alerts_created ON alerts (created_at DESC);
