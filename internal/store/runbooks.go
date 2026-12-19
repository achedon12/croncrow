package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Bounds of runbooks.
const (
	// MaxRunbookBytes is the longest runbook, in bytes.
	MaxRunbookBytes = 64 << 10
	// MaxRunbookVersions is how many versions of a runbook are kept.
	MaxRunbookVersions = 50
	// MaxTagRunbooks bounds the tags with a runbook.
	MaxTagRunbooks = 500
)

// Runbook says what to do when a job fails, in Markdown: the runbook of
// one job, or of every job carrying a tag.
type Runbook struct {
	JobID *int64 `json:"job_id,omitempty"`
	Tag   string `json:"tag,omitempty"`
	Body  string `json:"body"`
	// Version is the number of the latest version.
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updated_at"`
	// UpdatedBy is the email of who saved the latest version.
	UpdatedBy string `json:"updated_by"`
}

// RunbookVersion is one saved version of a runbook; an empty body is a
// deletion.
type RunbookVersion struct {
	Version int       `json:"version"`
	Body    string    `json:"body"`
	SavedAt time.Time `json:"saved_at"`
	UserID  *int64    `json:"user_id"`
	Email   string    `json:"email"`
}

// RunbookKey names a runbook: a job's (JobID) or a tag's (Tag).
type RunbookKey struct {
	JobID int64
	Tag   string
}

func (k RunbookKey) cond() (string, any) {
	if k.Tag != "" {
		return "r.tag = ?", k.Tag
	}
	return "r.job_id = ?", k.JobID
}

// NormalizeRunbook checks the text of a runbook and returns it with its
// line endings as \n and trimmed: valid UTF-8, without NUL, at most
// MaxRunbookBytes.
func NormalizeRunbook(body string) (string, error) {
	if !utf8.ValidString(body) {
		return "", errors.New("the runbook must be UTF-8 text")
	}
	if strings.ContainsRune(body, 0) {
		return "", errors.New("the runbook must not hold NUL characters")
	}
	body = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n"))
	if len(body) > MaxRunbookBytes {
		return "", fmt.Errorf("the runbook is too long (at most %d KB)", MaxRunbookBytes>>10)
	}
	return body, nil
}

const runbookCols = `r.job_id, COALESCE(r.tag, ''), r.body, r.version, r.updated_at,
	COALESCE((SELECT v.email FROM runbook_versions v WHERE v.runbook_id = r.id AND v.version = r.version), '')`

func scanRunbook(sc interface{ Scan(...any) error }) (*Runbook, error) {
	var rb Runbook
	var job sql.NullInt64
	var updated int64
	if err := sc.Scan(&job, &rb.Tag, &rb.Body, &rb.Version, &updated, &rb.UpdatedBy); err != nil {
		return nil, err
	}
	rb.JobID = int64Ptr(job)
	rb.UpdatedAt = time.Unix(updated, 0).UTC()
	return &rb, nil
}

func (s *Store) runbookList(ctx context.Context, where string, args ...any) ([]Runbook, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+runbookCols+` FROM runbooks r WHERE r.body != ''`+where+` ORDER BY r.tag, r.job_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Runbook{}
	for rows.Next() {
		rb, err := scanRunbook(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rb)
	}
	return out, rows.Err()
}

// Runbook returns a runbook; ErrNotFound when there is none (or it was
// deleted).
func (s *Store) Runbook(ctx context.Context, k RunbookKey) (*Runbook, error) {
	cond, arg := k.cond()
	rb, err := scanRunbook(s.DB.QueryRowContext(ctx, `SELECT `+runbookCols+` FROM runbooks r WHERE r.body != '' AND `+cond, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return rb, err
}

// Runbooks lists every runbook: those of tags by tag, then those of jobs.
func (s *Store) Runbooks(ctx context.Context) ([]Runbook, error) {
	return s.runbookList(ctx, "")
}

// TagRunbooks lists the runbooks of tags, by tag: all of them for nil,
// else those of the tags given.
func (s *Store) TagRunbooks(ctx context.Context, tags []string) ([]Runbook, error) {
	if tags == nil {
		return s.runbookList(ctx, " AND r.tag IS NOT NULL")
	}
	if len(tags) == 0 {
		return []Runbook{}, nil
	}
	args := make([]any, len(tags))
	for i, t := range tags {
		args[i] = t
	}
	return s.runbookList(ctx, " AND r.tag IN (?"+strings.Repeat(",?", len(tags)-1)+")", args...)
}

// RunbookVersions lists the versions of a runbook, newest first;
// ErrNotFound when it never had one.
func (s *Store) RunbookVersions(ctx context.Context, k RunbookKey) ([]RunbookVersion, error) {
	cond, arg := k.cond()
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT r.id FROM runbooks r WHERE `+cond, arg).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT version, body, saved_at, user_id, email FROM runbook_versions WHERE runbook_id = ? ORDER BY version DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RunbookVersion{}
	for rows.Next() {
		var v RunbookVersion
		var saved int64
		var user sql.NullInt64
		if err := rows.Scan(&v.Version, &v.Body, &saved, &user, &v.Email); err != nil {
			return nil, err
		}
		v.SavedAt, v.UserID = time.Unix(saved, 0).UTC(), int64Ptr(user)
		out = append(out, v)
	}
	return out, rows.Err()
}

// SaveRunbook saves a new version of a runbook (body already normalized;
// empty deletes it), by an account (user, email). It returns the version
// number, and changed false when the body is the one the runbook has
// (nothing is saved then). ErrTooMany past MaxTagRunbooks.
func (s *Store) SaveRunbook(ctx context.Context, k RunbookKey, body string, user *int64, email string, at time.Time) (int, bool, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	v, changed, err := saveRunbook(ctx, tx, k, body, user, email, at)
	if err != nil || !changed {
		return v, changed, err
	}
	return v, changed, tx.Commit()
}

func saveRunbook(ctx context.Context, q querier, k RunbookKey, body string, user *int64, email string, at time.Time) (int, bool, error) {
	cond, arg := k.cond()
	var id int64
	var cur string
	var version int
	err := q.QueryRowContext(ctx, `SELECT r.id, r.body, r.version FROM runbooks r WHERE `+cond, arg).Scan(&id, &cur, &version)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if body == "" {
			return 0, false, nil
		}
		if k.Tag != "" {
			if err := makeRoomForTag(ctx, q); err != nil {
				return 0, false, err
			}
		}
		var job, tag any
		if k.Tag != "" {
			tag = k.Tag
		} else {
			job = k.JobID
		}
		version = 1
		res, err := q.ExecContext(ctx, `INSERT INTO runbooks (job_id, tag, body, version, updated_at) VALUES (?, ?, ?, 1, ?)`, job, tag, body, at.Unix())
		if err != nil {
			return 0, false, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return 0, false, err
		}
	case err != nil:
		return 0, false, err
	case cur == body:
		return version, false, nil
	default:
		version++
		if _, err := q.ExecContext(ctx, `UPDATE runbooks SET body = ?, version = ?, updated_at = ? WHERE id = ?`, body, version, at.Unix(), id); err != nil {
			return 0, false, err
		}
	}
	if _, err := q.ExecContext(ctx, `INSERT INTO runbook_versions (runbook_id, version, body, saved_at, user_id, email) VALUES (?, ?, ?, ?, ?, ?)`,
		id, version, body, at.Unix(), nullInt64(user), cut(email, 320)); err != nil {
		return 0, false, err
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM runbook_versions WHERE runbook_id = ? AND version <= ?`, id, version-MaxRunbookVersions); err != nil {
		return 0, false, err
	}
	return version, true, nil
}

// makeRoomForTag checks a new tag may get a runbook: past MaxTagRunbooks
// rows of tags, the deleted ones go (with their history), then
// ErrTooMany if there is still no room.
func makeRoomForTag(ctx context.Context, q querier) error {
	count := func() (int, error) {
		var n int
		err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM runbooks WHERE tag IS NOT NULL`).Scan(&n)
		return n, err
	}
	n, err := count()
	if err != nil || n < MaxTagRunbooks {
		return err
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM runbooks WHERE tag IS NOT NULL AND body = ''`); err != nil {
		return err
	}
	if n, err = count(); err == nil && n >= MaxTagRunbooks {
		err = ErrTooMany
	}
	return err
}

// JobsWithRunbook reports which of the jobs have a runbook: their own, or
// one of their tags' (their own tags and their host's).
func (s *Store) JobsWithRunbook(ctx context.Context, jobIDs []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	seen := map[int64]bool{}
	args := []any{}
	for _, id := range jobIDs {
		if !seen[id] {
			seen[id] = true
			args = append(args, id)
		}
	}
	if len(args) == 0 {
		return out, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT j.id FROM jobs j WHERE j.id IN (?`+strings.Repeat(",?", len(args)-1)+`) AND (
			EXISTS (SELECT 1 FROM runbooks r WHERE r.job_id = j.id AND r.body != '')
			OR EXISTS (SELECT 1 FROM job_tags t JOIN runbooks r ON r.tag = t.tag WHERE t.job_id = j.id AND r.body != '')
			OR EXISTS (SELECT 1 FROM host_tags t JOIN runbooks r ON r.tag = t.tag WHERE t.host_id = j.host_id AND r.body != ''))`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// JobTagsIn returns the tags carried by the jobs of the teams a scope
// sees (their own tags and their hosts').
func (s *Store) JobTagsIn(ctx context.Context, sc Scope) (map[string]bool, error) {
	cond, args := sc.where(jobTeam)
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT e.tag FROM (
			SELECT job_id, tag FROM job_tags
			UNION SELECT j.id, t.tag FROM jobs j JOIN host_tags t ON t.host_id = j.host_id
		) e JOIN jobs j ON j.id = e.job_id JOIN hosts h ON h.id = j.host_id WHERE 1 = 1`+cond, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			return nil, err
		}
		out[tag] = true
	}
	return out, rows.Err()
}
