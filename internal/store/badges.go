package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
)

// Badge is what a public status badge shows: nothing else of the job is
// read for it.
type Badge struct {
	Label  string
	Status string
}

// newBadgeID draws 128 random bits.
func newBadgeID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// SetJobBadge gives a job a new badge id (replacing any previous one, which
// stops working) and returns it.
func (s *Store) SetJobBadge(ctx context.Context, jobID int64) (string, error) {
	id := newBadgeID()
	res, err := s.DB.ExecContext(ctx, `UPDATE jobs SET badge_id = ? WHERE id = ?`, id, jobID)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return id, nil
}

// ClearJobBadge turns a job's badge off.
func (s *Store) ClearJobBadge(ctx context.Context, jobID int64) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE jobs SET badge_id = NULL WHERE id = ?`, jobID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// BadgeByID returns the label and status of the job with that badge id.
func (s *Store) BadgeByID(ctx context.Context, badgeID string) (*Badge, error) {
	var typ, command, unit, desc, status string
	err := s.DB.QueryRowContext(ctx, `SELECT type, command, COALESCE(unit, ''), COALESCE(description, ''), status FROM jobs
		WHERE badge_id = ? AND removed_at IS NULL`, badgeID).Scan(&typ, &command, &unit, &desc, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &Badge{Label: LabelFor(typ, command, unit, desc), Status: status}, nil
}
