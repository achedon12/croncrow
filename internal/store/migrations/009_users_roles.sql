-- Several users: each has a role, admin (everything) or viewer (reads
-- only). The account created at setup was the only admin and stays one.
ALTER TABLE users ADD COLUMN role TEXT NOT NULL DEFAULT 'admin';
ALTER TABLE users ADD COLUMN last_login_at INTEGER;
