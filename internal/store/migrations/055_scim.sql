-- SCIM 2.0 provisioning (1.0.0). Off until an admin creates a SCIM token:
-- nothing changes for a 0.9 server that does not use it.

-- A disabled account cannot sign in in any way, its sessions are ended,
-- and its API tokens, calendar subscriptions and push devices stop
-- working until it is enabled again. disabled_by says who disabled it:
-- 'scim' (the identity provider, which may enable it again) or 'admin'
-- (only an admin enables it again).
ALTER TABLE users ADD COLUMN disabled_at INTEGER;
ALTER TABLE users ADD COLUMN disabled_by TEXT;

-- The tokens the identity provider calls /scim/v2 with, stored hashed.
CREATE TABLE scim_tokens (
    id           INTEGER PRIMARY KEY,
    name         TEXT NOT NULL,
    prefix       TEXT NOT NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    created_by   INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER
);

-- The accounts the identity provider manages, with what it said of them.
-- created: the account was made by SCIM (deleting it through SCIM
-- removes it); otherwise SCIM linked an account that already had the
-- email, and deleting it through SCIM only disables and unlinks it.
CREATE TABLE scim_users (
    user_id      INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    user_name    TEXT NOT NULL,
    external_id  TEXT,
    display_name TEXT NOT NULL DEFAULT '',
    given_name   TEXT NOT NULL DEFAULT '',
    family_name  TEXT NOT NULL DEFAULT '',
    created      INTEGER NOT NULL DEFAULT 0,
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
);
CREATE UNIQUE INDEX scim_users_user_name ON scim_users (lower(user_name));
CREATE UNIQUE INDEX scim_users_external_id ON scim_users (external_id) WHERE external_id IS NOT NULL;

-- The identity provider's groups and their members (provisioned accounts
-- only).
CREATE TABLE scim_groups (
    id           INTEGER PRIMARY KEY,
    display_name TEXT NOT NULL,
    external_id  TEXT,
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
);
CREATE UNIQUE INDEX scim_groups_display_name ON scim_groups (lower(display_name));
CREATE UNIQUE INDEX scim_groups_external_id ON scim_groups (external_id) WHERE external_id IS NOT NULL;

CREATE TABLE scim_group_members (
    group_id INTEGER NOT NULL REFERENCES scim_groups(id) ON DELETE CASCADE,
    user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (group_id, user_id)
);
CREATE INDEX scim_group_members_user ON scim_group_members (user_id);

-- What a group gives its members: a role in a team. group_name matches a
-- group's displayName (whatever its case), its externalId or its id.
-- The memberships given are team_members rows with source 'scim'.
CREATE TABLE scim_group_mappings (
    id         INTEGER PRIMARY KEY,
    group_name TEXT NOT NULL,
    team_id    INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    role       TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX scim_group_mappings_group_team ON scim_group_mappings (lower(group_name), team_id);
