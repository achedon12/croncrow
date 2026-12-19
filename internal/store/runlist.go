package store

import (
	"context"
	"strings"
	"time"
)

// RunFilter selects runs across jobs, for the runs list.
type RunFilter struct {
	Since  time.Time
	HostID int64
	Type   string
	Status string
	// Tag: runs of jobs carrying it, or whose host carries it.
	Tag string
	// Query searches the job's command, unit, description and host name.
	Query string
	// Anomaly: "long", "short" or "any" (runs marked with a duration
	// anomaly), empty for every run.
	Anomaly string
	Limit   int
	Offset  int
	Scope   Scope
}

// RunsPage lists the runs of present jobs, newest first, and their total.
func (s *Store) RunsPage(ctx context.Context, f RunFilter) ([]Run, int, error) {
	where := ` FROM runs r JOIN jobs j ON j.id = r.job_id JOIN hosts h ON h.id = j.host_id
		WHERE r.started_at >= ? AND j.removed_at IS NULL`
	args := []any{f.Since.Unix()}
	cond, scopeArgs := f.Scope.where(jobTeam)
	where += cond
	args = append(args, scopeArgs...)
	if f.HostID > 0 {
		where += ` AND j.host_id = ?`
		args = append(args, f.HostID)
	}
	if f.Type != "" {
		where += ` AND j.type = ?`
		args = append(args, f.Type)
	}
	if f.Status != "" {
		where += ` AND r.status = ?`
		args = append(args, f.Status)
	}
	if f.Tag != "" {
		where += taggedJob
		args = append(args, f.Tag, f.Tag)
	}
	switch f.Anomaly {
	case "any":
		where += ` AND r.duration_anomaly IS NOT NULL`
	case "long", "short":
		where += ` AND r.duration_anomaly = ?`
		args = append(args, f.Anomaly)
	}
	if f.Query != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Query) + "%"
		where += ` AND (j.command LIKE ? ESCAPE '\' OR j.unit LIKE ? ESCAPE '\' OR j.description LIKE ? ESCAPE '\' OR h.hostname LIKE ? ESCAPE '\')`
		args = append(args, like, like, like, like)
	}
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT ` + runCols + `, h.hostname, j.command, j.type, j.unit, j.description` + where +
		` ORDER BY r.started_at DESC, r.id DESC LIMIT ? OFFSET ?`
	args = append(args, f.Limit, f.Offset)
	runs, err := s.queryRuns(ctx, q, true, args...)
	return runs, total, err
}
