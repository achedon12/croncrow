-- Calendar subscriptions (1.0.0): an account's secret iCalendar feeds of
-- the upcoming expected runs, holidays and freeze periods it sees. Only
-- the SHA-256 of a feed's token is kept, with its first characters
-- (prefix) to tell feeds apart. The filters narrow what the feed shows:
-- team_id and host_id (no foreign key: a filter on something deleted
-- matches nothing, it never widens), tag ('' for none), and what it holds
-- (runs, holidays, freezes) over the next days. What the feed shows is
-- worked out at each fetch from its owner's teams then; the feeds go with
-- their account.
CREATE TABLE ical_feeds (
    id              INTEGER PRIMARY KEY,
    user_id         INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name            TEXT NOT NULL,
    prefix          TEXT NOT NULL,
    token_hash      TEXT NOT NULL UNIQUE,
    team_id         INTEGER,
    host_id         INTEGER,
    tag             TEXT NOT NULL DEFAULT '',
    runs            INTEGER NOT NULL DEFAULT 1,
    holidays        INTEGER NOT NULL DEFAULT 1,
    freezes         INTEGER NOT NULL DEFAULT 1,
    days            INTEGER NOT NULL DEFAULT 14,
    created_at      INTEGER NOT NULL,
    last_fetched_at INTEGER,
    CHECK (days BETWEEN 1 AND 31)
);
CREATE INDEX ical_feeds_user ON ical_feeds (user_id, id);
