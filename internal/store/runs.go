package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// Run is one execution (or a missed execution) of a job.
type Run struct {
	ID              int64      `json:"id"`
	JobID           int64      `json:"job_id"`
	HostID          int64      `json:"host_id"`
	Source          string     `json:"source"`
	Status          string     `json:"status"`
	ScheduledAt     *time.Time `json:"scheduled_at"`
	StartedAt       time.Time  `json:"started_at"`
	EndedAt         *time.Time `json:"ended_at"`
	ExitCode        *int       `json:"exit_code"`
	DurationMs      *int64     `json:"duration_ms"`
	OutputTruncated bool       `json:"output_truncated"`
	OutputSize      int        `json:"output_size"`
	Output          *string    `json:"output,omitempty"`
	// Set by listing queries that join jobs and hosts.
	Hostname   string `json:"hostname,omitempty"`
	JobCommand string `json:"job_command,omitempty"`
	JobType    string `json:"job_type,omitempty"`
	JobUnit    string `json:"job_unit,omitempty"`
}

const runCols = `r.id, r.job_id, r.host_id, r.source, r.status, r.scheduled_at, r.started_at, r.ended_at, r.exit_code,
	r.duration_ms, r.output_truncated, length(r.output)`

func scanRun(sc interface{ Scan(...any) error }, extra ...any) (*Run, error) {
	var r Run
	var sched, ended, exit, dur sql.NullInt64
	var started int64
	var trunc int
	dest := []any{&r.ID, &r.JobID, &r.HostID, &r.Source, &r.Status, &sched, &started, &ended, &exit, &dur, &trunc, &r.OutputSize}
	dest = append(dest, extra...)
	if err := sc.Scan(dest...); err != nil {
		return nil, err
	}
	r.ScheduledAt, r.EndedAt = timePtr(sched), timePtr(ended)
	r.StartedAt = time.Unix(started, 0).UTC()
	r.ExitCode, r.DurationMs = intPtr(exit), int64Ptr(dur)
	r.OutputTruncated = trunc != 0
	return &r, nil
}

func runStatus(source string, ended *time.Time, exit *int) string {
	switch {
	case exit != nil && *exit == 0:
		return StatusSuccess
	case exit != nil:
		return StatusFailed
	case source == protocol.SourceCronLog:
		return StatusUnknown
	case ended != nil:
		return StatusUnknown
	default:
		return StatusRunning
	}
}

// RunUpdate is the result of applying a run event.
type RunUpdate struct {
	Run       *Run
	Created   bool
	Finished  bool   // the event moved the run to a final state
	PrevState string // previous run status ("" when created)
}

// ApplyRunEvent creates or updates the run identified by the agent's run
// id. Output is appended up to maxOutput bytes.
func (s *Store) ApplyRunEvent(ctx context.Context, hostID, jobID int64, ev protocol.RunEvent, maxOutput int, grace time.Duration) (*RunUpdate, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var id int64
	var prevStatus, source, output string
	var started int64
	var ended, exit sql.NullInt64
	var trunc int
	err = tx.QueryRowContext(ctx, `SELECT id, status, source, started_at, ended_at, exit_code, output, output_truncated FROM runs WHERE host_id = ? AND agent_run_id = ?`,
		hostID, ev.RunID).Scan(&id, &prevStatus, &source, &started, &ended, &exit, &output, &trunc)
	created := errors.Is(err, sql.ErrNoRows)
	if err != nil && !created {
		return nil, err
	}

	startedAt := ev.StartedAt.UTC()
	if startedAt.IsZero() {
		startedAt = time.Now().UTC()
	}
	if created {
		source = ev.Source
		started = startedAt.Unix()
		output = ""
	} else if ev.StartedAt.IsZero() {
		startedAt = time.Unix(started, 0)
	}
	endedAt := timePtr(ended)
	if ev.EndedAt != nil {
		t := ev.EndedAt.UTC()
		endedAt = &t
	}
	exitCode := intPtr(exit)
	if ev.ExitCode != nil {
		exitCode = ev.ExitCode
	}
	truncated := trunc != 0 || ev.OutputTruncated
	if ev.Output != "" && !truncated {
		room := maxOutput - len(output)
		if len(ev.Output) > room {
			if room > 0 {
				output += ev.Output[:room]
			}
			truncated = true
		} else {
			output += ev.Output
		}
	} else if ev.Output != "" {
		truncated = true
	}
	status := runStatus(source, endedAt, exitCode)
	var dur any
	if endedAt != nil {
		dur = endedAt.Sub(time.Unix(started, 0)).Milliseconds()
		if ev.EndedAt != nil && !ev.StartedAt.IsZero() {
			dur = ev.EndedAt.Sub(ev.StartedAt).Milliseconds()
		}
	}
	var exitArg any
	if exitCode != nil {
		exitArg = *exitCode
	}
	if created {
		res, err := tx.ExecContext(ctx, `INSERT INTO runs (job_id, host_id, agent_run_id, source, status, started_at, ended_at, exit_code, duration_ms, output, output_truncated)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			jobID, hostID, ev.RunID, source, status, started, nullTime(endedAt), exitArg, dur, output, b2i(truncated))
		if err != nil {
			return nil, err
		}
		id, _ = res.LastInsertId()
		// A run that arrives late (spooled while offline) cancels the
		// missed run recorded for the same slot.
		if grace > 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM runs WHERE job_id = ? AND status = 'missed' AND scheduled_at BETWEEN ? AND ?`,
				jobID, started-int64(grace.Seconds()), started+60); err != nil {
				return nil, err
			}
		}
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE runs SET status = ?, started_at = ?, ended_at = ?, exit_code = ?, duration_ms = ?, output = ?, output_truncated = ? WHERE id = ?`,
			status, startedAt.Unix(), nullTime(endedAt), exitArg, dur, output, b2i(truncated), id); err != nil {
			return nil, err
		}
	}
	if err := refreshJobStatus(ctx, tx, jobID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	run, err := s.RunByID(ctx, id, false)
	if err != nil {
		return nil, err
	}
	final := status == StatusSuccess || status == StatusFailed
	prevFinal := prevStatus == StatusSuccess || prevStatus == StatusFailed
	return &RunUpdate{Run: run, Created: created, Finished: final && !prevFinal, PrevState: prevStatus}, nil
}

// RecordMissed stores a missed run for a scheduled time.
func (s *Store) RecordMissed(ctx context.Context, job *Job, scheduled time.Time) (*Run, error) {
	res, err := s.DB.ExecContext(ctx, `INSERT INTO runs (job_id, host_id, source, status, scheduled_at, started_at) VALUES (?, ?, 'server', 'missed', ?, ?)`,
		job.ID, job.HostID, scheduled.Unix(), scheduled.Unix())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	if err := refreshJobStatus(ctx, s.DB, job.ID); err != nil {
		return nil, err
	}
	return s.RunByID(ctx, id, false)
}

// HasRunSince reports whether a job has a (non missed) run started at or
// after t.
func (s *Store) HasRunSince(ctx context.Context, jobID int64, t time.Time) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE job_id = ? AND status != 'missed' AND started_at >= ?`, jobID, t.Unix()).Scan(&n)
	return n > 0, err
}

// RunStartsBetween returns the start times of non-missed runs in [from, to].
func (s *Store) RunStartsBetween(ctx context.Context, jobID int64, from, to time.Time) ([]time.Time, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT started_at FROM runs WHERE job_id = ? AND status != 'missed' AND started_at BETWEEN ? AND ? ORDER BY started_at`,
		jobID, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []time.Time
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, time.Unix(v, 0).UTC())
	}
	return out, rows.Err()
}

// RunByID returns a run, with its output when withOutput is true.
func (s *Store) RunByID(ctx context.Context, id int64, withOutput bool) (*Run, error) {
	var out string
	extra := []any{}
	cols := runCols
	if withOutput {
		cols += `, r.output`
		extra = append(extra, &out)
	}
	r, err := scanRun(s.DB.QueryRowContext(ctx, `SELECT `+cols+` FROM runs r WHERE r.id = ?`, id), extra...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if withOutput {
		r.Output = &out
	}
	return r, nil
}

// RunsForJob lists runs of a job, newest first, and their total.
func (s *Store) RunsForJob(ctx context.Context, jobID int64, limit, offset int) ([]Run, int, error) {
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE job_id = ?`, jobID).Scan(&total); err != nil {
		return nil, 0, err
	}
	runs, err := s.queryRuns(ctx, `SELECT `+runCols+` FROM runs r WHERE r.job_id = ?
		ORDER BY COALESCE(r.scheduled_at, r.started_at) DESC, r.id DESC LIMIT ? OFFSET ?`, false, jobID, limit, offset)
	return runs, total, err
}

// LastRun returns the latest run of a job, or nil.
func (s *Store) LastRun(ctx context.Context, jobID int64) (*Run, error) {
	runs, err := s.queryRuns(ctx, `SELECT `+runCols+` FROM runs r WHERE r.job_id = ?
		ORDER BY COALESCE(r.scheduled_at, r.started_at) DESC, r.id DESC LIMIT 1`, false, jobID)
	if err != nil || len(runs) == 0 {
		return nil, err
	}
	return &runs[0], nil
}

// RecentRuns lists the latest runs with the given statuses, across hosts.
func (s *Store) RecentRuns(ctx context.Context, statuses []string, since time.Time, limit int) ([]Run, error) {
	q := `SELECT ` + runCols + `, h.hostname, j.command, j.type, j.unit FROM runs r JOIN jobs j ON j.id = r.job_id JOIN hosts h ON h.id = r.host_id
		WHERE r.started_at >= ? AND j.removed_at IS NULL`
	args := []any{since.Unix()}
	if len(statuses) > 0 {
		q += ` AND r.status IN (?` + repeatComma(len(statuses)-1) + `)`
		for _, st := range statuses {
			args = append(args, st)
		}
	}
	q += ` ORDER BY r.started_at DESC, r.id DESC LIMIT ?`
	args = append(args, limit)
	return s.queryRuns(ctx, q, true, args...)
}

func repeatComma(n int) string {
	b := make([]byte, 0, n*2)
	for i := 0; i < n; i++ {
		b = append(b, ",?"...)
	}
	return string(b)
}

func (s *Store) queryRuns(ctx context.Context, q string, joined bool, args ...any) ([]Run, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var r *Run
		if joined {
			var host, cmd, typ, unit string
			r, err = scanRun(rows, &host, &cmd, &typ, &unit)
			if r != nil {
				r.Hostname, r.JobCommand, r.JobType, r.JobUnit = host, cmd, typ, unit
			}
		} else {
			r, err = scanRun(rows)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// RunCountsSince returns run counts per status since t.
func (s *Store) RunCountsSince(ctx context.Context, t time.Time) (map[string]int, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT status, COUNT(*) FROM runs WHERE started_at >= ? GROUP BY status`, t.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			return nil, err
		}
		out[st] = n
	}
	return out, rows.Err()
}

// Prune deletes runs and alerts older than before, and jobs removed from
// their host before that date. It returns the number of runs deleted.
func (s *Store) Prune(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM runs WHERE started_at < ? AND status != 'running'`, before.Unix())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM alerts WHERE created_at < ?`, before.Unix()); err != nil {
		return n, err
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM jobs WHERE removed_at IS NOT NULL AND removed_at < ?`, before.Unix()); err != nil {
		return n, err
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM instructions WHERE done_at IS NOT NULL AND done_at < ?`, before.Unix()); err != nil {
		return n, err
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, time.Now().Unix())
	return n, err
}
