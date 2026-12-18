-- Public status pages (0.4.0): a read-only page at /status/<public_id>
-- showing chosen jobs and tags under labels of the admin's choosing, their
-- current state and daily uptime bars, nothing else. Deleting the page or
-- drawing a new public_id revokes the old address.
CREATE TABLE status_pages (
    id         INTEGER PRIMARY KEY,
    public_id  TEXT NOT NULL UNIQUE,
    title      TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE status_page_items (
    id       INTEGER PRIMARY KEY,
    page_id  INTEGER NOT NULL REFERENCES status_pages(id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    kind     TEXT NOT NULL,
    job_id   INTEGER REFERENCES jobs(id) ON DELETE CASCADE,
    tag      TEXT NOT NULL DEFAULT '',
    label    TEXT NOT NULL
);
CREATE INDEX status_page_items_page ON status_page_items (page_id, position);
