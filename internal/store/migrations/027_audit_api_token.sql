-- Audit log (0.5.0): the name of the API token a change was made with
-- (empty for changes made in the interface). The entry's user is then the
-- token's owner.
ALTER TABLE audit_log ADD COLUMN api_token TEXT NOT NULL DEFAULT '';
