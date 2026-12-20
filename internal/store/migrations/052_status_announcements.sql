-- Status page announcements (1.0.0): the incidents and planned
-- maintenance a status page tells the public about, on the page, in its
-- history and in its feeds. An incident carries the state of its latest
-- update (investigating, identified, monitoring or resolved) and when it
-- was resolved; its text is in its updates. A maintenance has a window
-- (starts_at, ends_at) and a text, and is upcoming, in progress or
-- completed by the clock. author_name keeps who wrote it, for the team
-- only: the public never sees it. Announcements go with their page.
CREATE TABLE status_announcements (
    id          INTEGER PRIMARY KEY,
    page_id     INTEGER NOT NULL REFERENCES status_pages(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL,
    title       TEXT NOT NULL,
    body        TEXT NOT NULL DEFAULT '',
    state       TEXT NOT NULL DEFAULT '',
    starts_at   INTEGER,
    ends_at     INTEGER,
    resolved_at INTEGER,
    author_id   INTEGER REFERENCES users(id) ON DELETE SET NULL,
    author_name TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    CHECK (kind = 'incident' AND state IN ('investigating', 'identified', 'monitoring', 'resolved')
        OR kind = 'maintenance' AND starts_at IS NOT NULL AND ends_at > starts_at)
);
CREATE INDEX status_announcements_page ON status_announcements (page_id, created_at DESC);

-- The updates of an incident, oldest first: a state and a text.
CREATE TABLE status_announcement_updates (
    id              INTEGER PRIMARY KEY,
    announcement_id INTEGER NOT NULL REFERENCES status_announcements(id) ON DELETE CASCADE,
    state           TEXT NOT NULL,
    body            TEXT NOT NULL,
    author_name     TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL
);
CREATE INDEX status_announcement_updates_announcement ON status_announcement_updates (announcement_id, id);
