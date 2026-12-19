-- Saved views (0.8.0): a set of filters of the jobs or the runs list, kept
-- by name for the account that saved it. A view can be shared with one
-- team its owner belongs to: the team's members then see it too, only its
-- owner (or a server administrator) changes it. A view goes with its
-- owner; when its team is deleted it stays, private to its owner again.
-- filters is a JSON object of the list's query parameters.
CREATE TABLE saved_views (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    team_id    INTEGER REFERENCES teams(id) ON DELETE SET NULL,
    kind       TEXT NOT NULL,
    name       TEXT NOT NULL,
    filters    TEXT NOT NULL DEFAULT '{}',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX saved_views_user ON saved_views (user_id);
CREATE INDEX saved_views_team ON saved_views (team_id);
