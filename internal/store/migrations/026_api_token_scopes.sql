-- API token scopes (0.5.0): what a token may do besides reading, as a
-- comma-separated list. Every token reads; "runs:output" also reads the output
-- of runs, "incidents:ack" acknowledges incidents and adds notes to them,
-- "config:write" exports and imports the configuration. user_id is the
-- admin who created the token: the write scopes only work while that
-- account exists and is an admin. Tokens of earlier versions read only and
-- have no owner.
ALTER TABLE api_tokens ADD COLUMN scopes TEXT NOT NULL DEFAULT 'read';
ALTER TABLE api_tokens ADD COLUMN user_id INTEGER REFERENCES users(id) ON DELETE SET NULL;
