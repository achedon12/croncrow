package store

import (
	"context"
	"database/sql"
	"time"
)

// TrendPoint is one run on a job's trend charts.
type TrendPoint struct {
	RunID       int64     `json:"run_id"`
	StartedAt   time.Time `json:"started_at"`
	Status      string    `json:"status"`
	DurationMs  *int64    `json:"duration_ms"`
	OutputBytes int64     `json:"output_bytes"`
}

// MaxTrendPoints bounds the runs of one trend: the latest are kept.
const MaxTrendPoints = 2000

// JobTrend returns the job's finished runs started since, oldest first,
// at most MaxTrendPoints (the latest ones).
func (s *Store) JobTrend(ctx context.Context, jobID int64, since time.Time) ([]TrendPoint, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, started_at, status, duration_ms, length(output) FROM (
		SELECT id, started_at, status, duration_ms, output FROM runs
		WHERE job_id = ? AND started_at >= ? AND status != 'running'
		ORDER BY started_at DESC, id DESC LIMIT ?) ORDER BY started_at, id`, jobID, since.Unix(), MaxTrendPoints)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TrendPoint{}
	for rows.Next() {
		var p TrendPoint
		var started int64
		var dur, size sql.NullInt64
		if err := rows.Scan(&p.RunID, &started, &p.Status, &dur, &size); err != nil {
			return nil, err
		}
		p.StartedAt = time.Unix(started, 0).UTC()
		if dur.Valid {
			d := dur.Int64
			p.DurationMs = &d
		}
		p.OutputBytes = size.Int64
		out = append(out, p)
	}
	return out, rows.Err()
}

// RunBucket counts a host's runs, and the failed or missed ones, that
// started in a quarter of an hour (Start, Unix seconds).
type RunBucket struct {
	Start  int64
	Runs   int
	Failed int
}

// HostRunBuckets counts the runs since of the host's jobs of the teams a
// scope sees, by quarter of an hour: at most 96 rows a day, whatever the
// number of runs.
func (s *Store) HostRunBuckets(ctx context.Context, hostID int64, since time.Time, sc Scope) ([]RunBucket, error) {
	cond, args := sc.where(jobTeam)
	rows, err := s.DB.QueryContext(ctx, `SELECT (r.started_at / 900) * 900, COUNT(*),
		SUM(CASE WHEN r.status IN ('failed', 'missed') THEN 1 ELSE 0 END)
		FROM runs r JOIN jobs j ON j.id = r.job_id JOIN hosts h ON h.id = j.host_id
		WHERE r.host_id = ? AND r.started_at >= ?`+cond+` GROUP BY r.started_at / 900`, append([]any{hostID, since.Unix()}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunBucket
	for rows.Next() {
		var b RunBucket
		if err := rows.Scan(&b.Start, &b.Runs, &b.Failed); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
