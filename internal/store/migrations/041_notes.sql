-- Notes (0.8.0): what people write about a run or an incident, in
-- Markdown. A note belongs to exactly one run or one incident and goes with
-- it; who may read it follows the team of that run's or incident's job at
-- the time of the request (no team is stored here). user_id is the author's
-- account (kept as author when the account is deleted); updated_at is set
-- once the note was edited.
CREATE TABLE notes (
    id          INTEGER PRIMARY KEY,
    run_id      INTEGER REFERENCES runs(id) ON DELETE CASCADE,
    incident_id INTEGER REFERENCES incidents(id) ON DELETE CASCADE,
    user_id     INTEGER REFERENCES users(id) ON DELETE SET NULL,
    author      TEXT NOT NULL DEFAULT '',
    body        TEXT NOT NULL,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER,
    CHECK ((run_id IS NULL) != (incident_id IS NULL))
);
CREATE INDEX notes_run ON notes (run_id, id) WHERE run_id IS NOT NULL;
CREATE INDEX notes_incident ON notes (incident_id, id) WHERE incident_id IS NOT NULL;

-- The notes of incidents were events of their timeline until 0.7: they
-- become notes, with their author and date.
INSERT INTO notes (incident_id, user_id, author, body, created_at)
    SELECT incident_id, user_id, actor, text, at FROM incident_events WHERE kind = 'note' ORDER BY id;
DELETE FROM incident_events WHERE kind = 'note';
