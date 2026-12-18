package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// RunNowWindow is how long a run now request waits for its agent: one not
// delivered by then is dropped (the job is not started late), and one
// delivered without an answer is reported as such.
const RunNowWindow = 10 * time.Minute

// ErrRunNowPending is returned when the job already has a run now request
// waiting.
var ErrRunNowPending = errors.New("a run of this job was already requested and is still pending")

// RunNow is the latest run now request of a job.
type RunNow struct {
	ID          int64      `json:"id"`
	RequestedAt time.Time  `json:"requested_at"`
	RequestedBy string     `json:"requested_by"`
	DeliveredAt *time.Time `json:"delivered_at"`
	DoneAt      *time.Time `json:"done_at"`
	// State: pending (waiting for the agent), started, failed.
	State string `json:"state"`
	Error string `json:"error"`
}

// QueueRunNow asks the host's agent to start the job at its next
// heartbeat. ErrRunNowPending when a request for the job is still waiting.
func (s *Store) QueueRunNow(ctx context.Context, hostID, jobID int64, key string, userID int64, now time.Time) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM instructions WHERE job_id = ? AND type = ? AND done_at IS NULL AND created_at > ?`,
		jobID, protocol.InstructionRunNow, now.Add(-RunNowWindow).Unix()).Scan(&n); err != nil {
		return 0, err
	}
	if n > 0 {
		return 0, ErrRunNowPending
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO instructions (host_id, job_id, type, job_key, enabled, created_at, user_id) VALUES (?, ?, ?, ?, 0, ?, ?)`,
		hostID, jobID, protocol.InstructionRunNow, key, now.Unix(), nullID(userID))
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	return id, tx.Commit()
}

// expireRunNow closes the run now requests of a host that waited too long:
// undelivered ones are dropped, delivered ones without an answer are
// reported as unanswered.
func (s *Store) expireRunNow(ctx context.Context, hostID, now int64) error {
	limit := now - int64(RunNowWindow.Seconds())
	if _, err := s.DB.ExecContext(ctx, `UPDATE instructions SET done_at = ?, ok = 0, error = 'expired: the agent did not ask for it in time'
		WHERE host_id = ? AND type = 'run_now' AND done_at IS NULL AND delivered_at IS NULL AND created_at <= ?`, now, hostID, limit); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE instructions SET done_at = ?, ok = 0, error = 'no answer from the agent'
		WHERE host_id = ? AND type = 'run_now' AND done_at IS NULL AND delivered_at IS NOT NULL AND delivered_at <= ?`, now, hostID, limit)
	return err
}

// LatestRunNow returns the job's latest run now request of the past day,
// or nil.
func (s *Store) LatestRunNow(ctx context.Context, jobID int64, now time.Time) (*RunNow, error) {
	var r RunNow
	var created int64
	var delivered, done, ok sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT i.id, i.created_at, COALESCE(u.email, ''), i.delivered_at, i.done_at, i.ok, i.error
		FROM instructions i LEFT JOIN users u ON u.id = i.user_id
		WHERE i.job_id = ? AND i.type = 'run_now' AND i.created_at > ? ORDER BY i.id DESC LIMIT 1`, jobID, now.Add(-24*time.Hour).Unix()).
		Scan(&r.ID, &created, &r.RequestedBy, &delivered, &done, &ok, &r.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.RequestedAt = time.Unix(created, 0).UTC()
	r.DeliveredAt, r.DoneAt = timePtr(delivered), timePtr(done)
	switch {
	case !done.Valid:
		r.State = "pending"
		// Not answered yet: an expired one is reported as failed even
		// before the next heartbeat closes it.
		if now.Sub(r.RequestedAt) > RunNowWindow {
			r.State = "failed"
			r.Error = "no answer from the agent"
		}
	case ok.Valid && ok.Int64 != 0:
		r.State = "started"
	default:
		r.State = "failed"
	}
	return &r, nil
}
