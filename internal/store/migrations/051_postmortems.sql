-- Post-mortems (1.0.0): what a team wrote after a resolved incident, one
-- per incident, in Markdown. author_name and updated_by_name keep the
-- name people wrote under, as the notes do, once their account is gone.
-- A post-mortem goes with its incident (its job deleted); the retention
-- of resolved incidents keeps those that have one.
CREATE TABLE postmortems (
    id              INTEGER PRIMARY KEY,
    incident_id     INTEGER NOT NULL UNIQUE REFERENCES incidents(id) ON DELETE CASCADE,
    status          TEXT NOT NULL DEFAULT 'draft',
    body            TEXT NOT NULL,
    author_id       INTEGER REFERENCES users(id) ON DELETE SET NULL,
    author_name     TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    updated_by      INTEGER REFERENCES users(id) ON DELETE SET NULL,
    updated_by_name TEXT NOT NULL DEFAULT '',
    updated_at      INTEGER NOT NULL,
    published_at    INTEGER,
    CHECK (status IN ('draft', 'published'))
);
CREATE INDEX postmortems_updated ON postmortems (updated_at DESC);

-- Its follow-up actions: an optional owner (an account), an optional due
-- date (YYYY-MM-DD), and who checked it off, when.
CREATE TABLE postmortem_actions (
    id            INTEGER PRIMARY KEY,
    postmortem_id INTEGER NOT NULL REFERENCES postmortems(id) ON DELETE CASCADE,
    text          TEXT NOT NULL,
    owner_id      INTEGER REFERENCES users(id) ON DELETE SET NULL,
    due_date      TEXT,
    done_at       INTEGER,
    done_by       INTEGER REFERENCES users(id) ON DELETE SET NULL,
    done_by_name  TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL
);
CREATE INDEX postmortem_actions_postmortem ON postmortem_actions (postmortem_id, id);
