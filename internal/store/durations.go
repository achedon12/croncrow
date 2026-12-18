package store

import (
	"context"
	"sort"
	"time"
)

// OverrunningRun is a run still going past its job's maximum runtime.
type OverrunningRun struct {
	RunID     int64
	JobID     int64
	StartedAt time.Time
}

// OverrunningRuns lists the running runs, started after since, that went
// past their job's maximum runtime at now and were not alerted yet.
func (s *Store) OverrunningRuns(ctx context.Context, now, since time.Time) ([]OverrunningRun, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT r.id, r.job_id, r.started_at FROM runs r JOIN jobs j ON j.id = r.job_id
		WHERE r.status = 'running' AND r.duration_alerted = 0 AND r.started_at >= ? AND j.removed_at IS NULL
		AND j.max_runtime_seconds IS NOT NULL AND r.started_at + j.max_runtime_seconds < ?
		ORDER BY r.started_at LIMIT 500`, since.Unix(), now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OverrunningRun
	for rows.Next() {
		var o OverrunningRun
		var started int64
		if err := rows.Scan(&o.RunID, &o.JobID, &started); err != nil {
			return nil, err
		}
		o.StartedAt = time.Unix(started, 0).UTC()
		out = append(out, o)
	}
	return out, rows.Err()
}

// MarkDurationAlerted flags a run as alerted for its duration. It returns
// false when it already was, so a run is alerted once whoever sees it.
func (s *Store) MarkDurationAlerted(ctx context.Context, runID int64) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE runs SET duration_alerted = 1 WHERE id = ? AND duration_alerted = 0`, runID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// MedianDuration returns the median duration of the last n finished runs
// of a job other than exceptRun, and how many runs it is computed from.
func (s *Store) MedianDuration(ctx context.Context, jobID, exceptRun int64, n int) (time.Duration, int, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT duration_ms FROM runs WHERE job_id = ? AND id != ? AND duration_ms IS NOT NULL
		AND status IN ('success', 'failed') ORDER BY started_at DESC, id DESC LIMIT ?`, jobID, exceptRun, n)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	var ds []int64
	for rows.Next() {
		var d int64
		if err := rows.Scan(&d); err != nil {
			return 0, 0, err
		}
		ds = append(ds, d)
	}
	if err := rows.Err(); err != nil || len(ds) == 0 {
		return 0, 0, err
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	m := ds[len(ds)/2]
	if len(ds)%2 == 0 {
		m = (ds[len(ds)/2-1] + ds[len(ds)/2]) / 2
	}
	return time.Duration(m) * time.Millisecond, len(ds), nil
}
