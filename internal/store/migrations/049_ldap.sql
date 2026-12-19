-- LDAP sign-in (0.9.0). An account is linked to a directory entry by the
-- value of the entry's identifying attribute (entryUUID, objectGUID…),
-- which stays the same when the entry is renamed or moved. ldap_dn and
-- ldap_name are what the directory said at the last sign-in, shown in
-- Settings → Users. ldap_link_email, like oidc_link_email, lets the first
-- LDAP sign-in with this email link the account, when an admin allowed it.
ALTER TABLE users ADD COLUMN ldap_id TEXT;
ALTER TABLE users ADD COLUMN ldap_dn TEXT;
ALTER TABLE users ADD COLUMN ldap_name TEXT;
ALTER TABLE users ADD COLUMN ldap_link_email TEXT;
CREATE UNIQUE INDEX users_ldap_id ON users (ldap_id) WHERE ldap_id IS NOT NULL;

-- Where a team membership comes from: '' set by an admin, 'ldap' given by
-- the account's directory groups, and changed or removed with them.
ALTER TABLE team_members ADD COLUMN source TEXT NOT NULL DEFAULT '';
