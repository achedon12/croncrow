-- Job owners and on-call routing (0.7.0): a job, or every job with a tag,
-- can be owned by an account or a team. Its alerts and incidents also go
-- to the owner, through the owner's notification preferences.
ALTER TABLE jobs ADD COLUMN owner_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE jobs ADD COLUMN owner_team_id INTEGER REFERENCES teams(id) ON DELETE SET NULL;

CREATE TABLE tag_owners (
    tag           TEXT PRIMARY KEY,
    owner_user_id INTEGER REFERENCES users(id) ON DELETE CASCADE,
    owner_team_id INTEGER REFERENCES teams(id) ON DELETE CASCADE,
    created_at    INTEGER NOT NULL,
    CHECK ((owner_user_id IS NULL) != (owner_team_id IS NULL))
);

-- The channels an account wants its own alerts on (owned jobs), besides
-- its personal email and browser notifications: channel ids, comma
-- separated.
ALTER TABLE notification_prefs ADD COLUMN owner_channels TEXT NOT NULL DEFAULT '';
