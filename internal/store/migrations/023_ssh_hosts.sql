-- Hosts polled over SSH, without an agent (0.5.0). Each one is a row of
-- hosts, listed, checked and alerted on like the hosts of agents, plus a
-- row here saying how to reach it. Its api_key_hash is a random value no
-- agent key hashes to, so no agent can report as an SSH host.
--
-- private_key is sealed (AES-256-GCM) with the server's CRONCROW_SECRET_KEY
-- and never leaves the server; public_key and key_fingerprint are what is
-- shown of it. host_key is the host key fingerprint an admin confirmed:
-- nothing runs on the host until there is one, and while the host
-- presents another (pending_host_key, host_key_changed) polling stops.
CREATE TABLE ssh_hosts (
    host_id          INTEGER PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    address          TEXT NOT NULL,
    port             INTEGER NOT NULL DEFAULT 22,
    username         TEXT NOT NULL,
    private_key      BLOB NOT NULL,
    public_key       TEXT NOT NULL,
    key_fingerprint  TEXT NOT NULL,
    key_type         TEXT NOT NULL DEFAULT '',
    interval_seconds INTEGER NOT NULL DEFAULT 300,
    host_key         TEXT NOT NULL DEFAULT '',
    pending_host_key TEXT NOT NULL DEFAULT '',
    host_key_changed INTEGER NOT NULL DEFAULT 0,
    last_poll_at     INTEGER,
    last_success_at  INTEGER,
    last_error       TEXT NOT NULL DEFAULT '',
    last_warning     TEXT NOT NULL DEFAULT '',
    last_duration_ms INTEGER,
    created_at       INTEGER NOT NULL
);
