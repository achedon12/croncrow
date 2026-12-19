package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Note targets.
const (
	NoteRun      = "run"
	NoteIncident = "incident"
)

// MaxNotesPerTarget bounds the notes of one run or incident.
const MaxNotesPerTarget = 200

// ErrTooManyNotes: the run or incident has MaxNotesPerTarget notes.
var ErrTooManyNotes = errors.New("too many notes")

// Note is what someone wrote about a run or an incident, in Markdown.
// Exactly one of RunID and IncidentID is set. Who may read it follows the
// team of the run's or incident's job; JobID is that job.
type Note struct {
	ID         int64
	RunID      *int64
	IncidentID *int64
	JobID      int64
	// UserID: the author's account (nil once it is deleted); Author: the
	// name they wrote under, at the time.
	UserID    *int64
	Author    string
	Body      string
	CreatedAt time.Time
	// UpdatedAt: when it was last edited (nil: never).
	UpdatedAt *time.Time
}

// Target names what the note is about ("run" or "incident") and its id.
func (n *Note) Target() (string, int64) {
	if n.RunID != nil {
		return NoteRun, *n.RunID
	}
	if n.IncidentID != nil {
		return NoteIncident, *n.IncidentID
	}
	return "", 0
}

const noteCols = `n.id, n.run_id, n.incident_id, COALESCE(r.job_id, i.job_id), n.user_id, n.author, n.body, n.created_at, n.updated_at`

const noteFrom = ` FROM notes n LEFT JOIN runs r ON r.id = n.run_id LEFT JOIN incidents i ON i.id = n.incident_id`

func scanNote(sc interface{ Scan(...any) error }) (*Note, error) {
	var n Note
	var run, inc, user, updated sql.NullInt64
	var job sql.NullInt64
	var created int64
	if err := sc.Scan(&n.ID, &run, &inc, &job, &user, &n.Author, &n.Body, &created, &updated); err != nil {
		return nil, err
	}
	n.RunID, n.IncidentID, n.UserID = int64Ptr(run), int64Ptr(inc), int64Ptr(user)
	n.JobID = job.Int64
	n.CreatedAt = time.Unix(created, 0).UTC()
	n.UpdatedAt = timePtr(updated)
	return &n, nil
}

// AddNote adds a note to a run or an incident (target NoteRun or
// NoteIncident), at most MaxNotesPerTarget each.
func (s *Store) AddNote(ctx context.Context, target string, id int64, userID *int64, author, body string, now time.Time) (*Note, error) {
	col := "run_id"
	if target == NoteIncident {
		col = "incident_id"
	} else if target != NoteRun {
		return nil, errors.New("unknown note target")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes WHERE `+col+` = ?`, id).Scan(&count); err != nil {
		return nil, err
	}
	if count >= MaxNotesPerTarget {
		return nil, ErrTooManyNotes
	}
	var user any
	if userID != nil {
		user = *userID
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO notes (`+col+`, user_id, author, body, created_at) VALUES (?, ?, ?, ?, ?)`,
		id, user, cut(author, 320), body, now.Unix())
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	nid, _ := res.LastInsertId()
	return s.NoteByID(ctx, nid)
}

// NoteByID returns one note.
func (s *Store) NoteByID(ctx context.Context, id int64) (*Note, error) {
	n, err := scanNote(s.DB.QueryRowContext(ctx, `SELECT `+noteCols+noteFrom+` WHERE n.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return n, err
}

// Notes lists the notes of a run or an incident, oldest first.
func (s *Store) Notes(ctx context.Context, target string, id int64) ([]Note, error) {
	col := "n.run_id"
	if target == NoteIncident {
		col = "n.incident_id"
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+noteCols+noteFrom+` WHERE `+col+` = ? ORDER BY n.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Note{}
	for rows.Next() {
		n, err := scanNote(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, rows.Err()
}

// UpdateNote replaces a note's text.
func (s *Store) UpdateNote(ctx context.Context, id int64, body string, now time.Time) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE notes SET body = ?, updated_at = ? WHERE id = ?`, body, now.Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteNote deletes a note.
func (s *Store) DeleteNote(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM notes WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
