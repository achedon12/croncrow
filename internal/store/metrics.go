package store

import (
	"context"
	"time"
)

// JobTimes returns, per job, the start of its latest run with the given
// status (as a Unix time).
func (s *Store) JobTimes(ctx context.Context, status string) (map[int64]int64, error) {
	return s.perJob(ctx, `SELECT job_id, MAX(started_at) FROM runs WHERE status = ? GROUP BY job_id`, status)
}

// MissedCountsSince returns, per job, the runs missed since t.
func (s *Store) MissedCountsSince(ctx context.Context, t time.Time) (map[int64]int64, error) {
	return s.perJob(ctx, `SELECT job_id, COUNT(*) FROM runs WHERE status = 'missed' AND started_at >= ? GROUP BY job_id`, t.Unix())
}

func (s *Store) perJob(ctx context.Context, q string, args ...any) (map[int64]int64, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var id, v int64
		if err := rows.Scan(&id, &v); err != nil {
			return nil, err
		}
		out[id] = v
	}
	return out, rows.Err()
}

// Usage counts the agent hosts, the current jobs by type, and the
// channels by type (for the anonymous statistics).
func (s *Store) Usage(ctx context.Context) (hosts int, jobs map[string]int, channels map[string]int, err error) {
	if err = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM hosts WHERE kind = 'agent'`).Scan(&hosts); err != nil {
		return 0, nil, nil, err
	}
	if jobs, err = s.countBy(ctx, `SELECT type, COUNT(*) FROM jobs WHERE removed_at IS NULL GROUP BY type`); err != nil {
		return 0, nil, nil, err
	}
	channels, err = s.countBy(ctx, `SELECT type, COUNT(*) FROM channels GROUP BY type`)
	return hosts, jobs, channels, err
}

func (s *Store) countBy(ctx context.Context, q string) (map[string]int, error) {
	rows, err := s.DB.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}
