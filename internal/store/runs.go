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
	// Manual: started by "Run now", not by the schedule.
	Manual bool `json:"manual"`
	// Resource usage of a fully tracked run (0.7.0), nil when not
	// reported.
	CPUUserMs    *int64 `json:"cpu_user_ms"`
	CPUSystemMs  *int64 `json:"cpu_system_ms"`
	MaxRSSBytes  *int64 `json:"max_rss_bytes"`
	IOReadBytes  *int64 `json:"io_read_bytes"`
	IOWriteBytes *int64 `json:"io_write_bytes"`
	// FailureReason: why an output assertion failed the run
	// ("<rule>:<pattern>", see SplitReason), empty otherwise.
	FailureReason string `json:"-"`
	// ExternalURL: the run's page elsewhere (a workflow run on GitHub).
	ExternalURL string `json:"external_url,omitempty"`
	// DurationAnomaly (0.8.0): "long" or "short" when the run took far
	// more or far less than the job's usual, nil otherwise or when it was
	// not compared; ExpectedDurationMs is the usual (the median it was
	// compared with), set whenever it was.
	DurationAnomaly    *string `json:"duration_anomaly"`
	ExpectedDurationMs *int64  `json:"expected_duration_ms"`
	// NoteCount (0.8.0): how many notes the run has.
	NoteCount int `json:"note_count"`
	// InFreeze (0.9.0): the run started during a freeze period of a
	// holiday calendar covering its job.
	InFreeze bool `json:"in_freeze"`
	// Set by listing queries that join jobs and hosts.
	Hostname   string `json:"hostname,omitempty"`
	JobCommand string `json:"job_command,omitempty"`
	JobType    string `json:"job_type,omitempty"`
	JobUnit    string `json:"job_unit,omitempty"`
	JobDesc    string `json:"-"`
}

const runCols = `r.id, r.job_id, r.host_id, r.source, r.status, r.scheduled_at, r.started_at, r.ended_at, r.exit_code,
	r.duration_ms, r.output_truncated, length(r.output), r.manual, r.failure_reason,
	r.cpu_user_ms, r.cpu_system_ms, r.max_rss_bytes, r.io_read_bytes, r.io_write_bytes, r.external_url,
	r.duration_anomaly, r.expected_duration_ms, (SELECT COUNT(*) FROM notes n WHERE n.run_id = r.id), r.in_freeze`

func scanRun(sc interface{ Scan(...any) error }, extra ...any) (*Run, error) {
	var r Run
	var sched, ended, exit, dur, cpuUser, cpuSys, rss, ioRead, ioWrite, expected sql.NullInt64
	var anomaly sql.NullString
	var started int64
	var trunc, manual, freeze int
	dest := []any{&r.ID, &r.JobID, &r.HostID, &r.Source, &r.Status, &sched, &started, &ended, &exit, &dur, &trunc, &r.OutputSize, &manual, &r.FailureReason,
		&cpuUser, &cpuSys, &rss, &ioRead, &ioWrite, &r.ExternalURL, &anomaly, &expected, &r.NoteCount, &freeze}
	dest = append(dest, extra...)
	if err := sc.Scan(dest...); err != nil {
		return nil, err
	}
	r.ScheduledAt, r.EndedAt = timePtr(sched), timePtr(ended)
	r.StartedAt = time.Unix(started, 0).UTC()
	r.ExitCode, r.DurationMs = intPtr(exit), int64Ptr(dur)
	r.OutputTruncated, r.Manual, r.InFreeze = trunc != 0, manual != 0, freeze != 0
	r.CPUUserMs, r.CPUSystemMs, r.MaxRSSBytes = int64Ptr(cpuUser), int64Ptr(cpuSys), int64Ptr(rss)
	r.IOReadBytes, r.IOWriteBytes = int64Ptr(ioRead), int64Ptr(ioWrite)
	if anomaly.Valid {
		r.DurationAnomaly = &anomaly.String
	}
	r.ExpectedDurationMs = int64Ptr(expected)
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
	Run         *Run
	Created     bool
	Finished    bool   // the event moved the run to a final state
	PrevState   string // previous run status ("" when created)
	OutputAdded int    // bytes of output stored by this event
}

// ErrRunLimit is returned when an event would create a run beyond a limit
// (RunOptions.MaxRunsPerHour, RunOptions.NoNewRuns). Nothing is stored.
var ErrRunLimit = errors.New("run limit reached")

// RunOptions bound what a run event may store.
type RunOptions struct {
	// MaxOutput is the number of output bytes kept per run.
	MaxOutput int
	// Grace: a run that starts within the grace period of a missed slot
	// cancels the missed run recorded for it.
	Grace time.Duration
	// Now is the time the event was received (time.Now() when zero). No
	// time later than Now is ever stored, so a run dated in the future can
	// neither stay on top of the job's history nor outlive the retention.
	Now time.Time
	// MaxRunsPerHour caps the runs of one job that start in the same
	// clock hour (0: no cap). Runs spooled while a host was offline keep
	// their own start times, so they count against their own hours.
	MaxRunsPerHour int
	// NoNewRuns refuses to create runs; updates of existing runs still
	// apply (the host used up its daily budget).
	NoNewRuns bool
	// LimitOutput caps the output this event may add at OutputBudget
	// bytes (the host's daily output budget); what does not fit is
	// dropped and the run marked truncated.
	LimitOutput  bool
	OutputBudget int
	// Assert holds the job's output rules: a run that would succeed but
	// breaks one fails, with the reason stored.
	Assert *Assertions
}

// ApplyRunEvent creates or updates the run identified by the agent's run
// id within one job: a run id only ever refers to a run of the same host
// and the same job, so an event cannot touch another job's run. Once a run
// exists, its start time never moves. Output is appended up to
// opts.MaxOutput bytes.
func (s *Store) ApplyRunEvent(ctx context.Context, hostID, jobID int64, ev protocol.RunEvent, opts RunOptions) (*RunUpdate, error) {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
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
	err = tx.QueryRowContext(ctx, `SELECT id, status, source, started_at, ended_at, exit_code, output, output_truncated FROM runs
		WHERE host_id = ? AND job_id = ? AND agent_run_id = ?`,
		hostID, jobID, ev.RunID).Scan(&id, &prevStatus, &source, &started, &ended, &exit, &output, &trunc)
	created := errors.Is(err, sql.ErrNoRows)
	if err != nil && !created {
		return nil, err
	}

	if created {
		startedAt := ev.StartedAt.UTC()
		if startedAt.IsZero() || startedAt.After(now) {
			startedAt = now
		}
		source = ev.Source
		started = startedAt.Unix()
		output = ""
		if opts.NoNewRuns {
			return nil, ErrRunLimit
		}
		if opts.MaxRunsPerHour > 0 {
			hour := started - started%3600
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE job_id = ? AND status != 'missed' AND started_at >= ? AND started_at < ?`,
				jobID, hour, hour+3600).Scan(&n); err != nil {
				return nil, err
			}
			if n >= opts.MaxRunsPerHour {
				return nil, ErrRunLimit
			}
		}
	}
	startedAt := time.Unix(started, 0).UTC()
	endedAt := timePtr(ended)
	if ev.EndedAt != nil {
		t := ev.EndedAt.UTC()
		if t.After(now) {
			t = now
		}
		if t.Before(startedAt) {
			t = startedAt
		}
		endedAt = &t
	}
	exitCode := intPtr(exit)
	if ev.ExitCode != nil {
		exitCode = ev.ExitCode
	}
	truncated := trunc != 0 || ev.OutputTruncated
	before := len(output)
	if ev.Output != "" && !truncated {
		room := opts.MaxOutput - len(output)
		if opts.LimitOutput && opts.OutputBudget < room {
			room = opts.OutputBudget
		}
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
	reason := ""
	if status == StatusSuccess {
		if reason = opts.Assert.Check(output); reason != "" {
			status = StatusFailed
		}
	}
	var dur any
	if endedAt != nil {
		d := endedAt.Sub(startedAt).Milliseconds()
		// The event's own times are more precise than the stored seconds:
		// use them when they agree with what is stored.
		if ev.EndedAt != nil && !ev.StartedAt.IsZero() && ev.StartedAt.Unix() == started && endedAt.Equal(ev.EndedAt.UTC()) {
			d = ev.EndedAt.Sub(ev.StartedAt).Milliseconds()
		}
		dur = d
	}
	var exitArg any
	if exitCode != nil {
		exitArg = *exitCode
	}
	if created {
		res, err := tx.ExecContext(ctx, `INSERT INTO runs (job_id, host_id, agent_run_id, source, status, started_at, ended_at, exit_code, duration_ms, output, output_truncated, manual, failure_reason)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			jobID, hostID, ev.RunID, source, status, started, nullTime(endedAt), exitArg, dur, output, b2i(truncated), b2i(ev.Manual), reason)
		if err != nil {
			return nil, err
		}
		id, _ = res.LastInsertId()
		// A run that starts during a freeze period is flagged.
		frozen, err := freezesAt(ctx, tx, jobID, startedAt)
		if err != nil {
			return nil, err
		}
		if len(frozen) > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE runs SET in_freeze = 1 WHERE id = ?`, id); err != nil {
				return nil, err
			}
		}
		// A run that arrives late (spooled while offline) cancels the
		// missed run recorded for the same slot.
		if opts.Grace > 0 && !ev.Manual {
			if _, err := tx.ExecContext(ctx, `DELETE FROM runs WHERE job_id = ? AND status = 'missed' AND scheduled_at BETWEEN ? AND ?`,
				jobID, started-int64(opts.Grace.Seconds()), started+60); err != nil {
				return nil, err
			}
		}
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE runs SET status = ?, ended_at = ?, exit_code = ?, duration_ms = ?, output = ?, output_truncated = ?, failure_reason = ? WHERE id = ?`,
			status, nullTime(endedAt), exitArg, dur, output, b2i(truncated), reason, id); err != nil {
			return nil, err
		}
	}
	if u := ev.Usage; u != nil {
		// Only the numbers reported are set: the others keep their value.
		if _, err := tx.ExecContext(ctx, `UPDATE runs SET cpu_user_ms = COALESCE(?, cpu_user_ms), cpu_system_ms = COALESCE(?, cpu_system_ms),
			max_rss_bytes = COALESCE(?, max_rss_bytes), io_read_bytes = COALESCE(?, io_read_bytes), io_write_bytes = COALESCE(?, io_write_bytes) WHERE id = ?`,
			nullInt64(u.CPUUserMs), nullInt64(u.CPUSystemMs), nullInt64(u.MaxRSSBytes), nullInt64(u.IOReadBytes), nullInt64(u.IOWriteBytes), id); err != nil {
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
	return &RunUpdate{Run: run, Created: created, Finished: final && !prevFinal, PrevState: prevStatus, OutputAdded: len(output) - before}, nil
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
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE job_id = ? AND status != 'missed' AND manual = 0 AND started_at >= ?`, jobID, t.Unix()).Scan(&n)
	return n > 0, err
}

// RunStartsBetween returns the start times of non-missed runs in [from, to].
func (s *Store) RunStartsBetween(ctx context.Context, jobID int64, from, to time.Time) ([]time.Time, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT started_at FROM runs WHERE job_id = ? AND status != 'missed' AND manual = 0 AND started_at BETWEEN ? AND ? ORDER BY started_at`,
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

// RunByAgentID returns the run an agent calls agentRunID, among the runs of
// its own host's jobs.
func (s *Store) RunByAgentID(ctx context.Context, hostID int64, agentRunID string) (*Run, error) {
	r, err := scanRun(s.DB.QueryRowContext(ctx, `SELECT `+runCols+` FROM runs r JOIN jobs j ON j.id = r.job_id
		WHERE r.host_id = ? AND j.host_id = ? AND r.agent_run_id = ? ORDER BY r.id DESC LIMIT 1`, hostID, hostID, agentRunID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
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
// It lists the runs of the teams the scope sees.
func (s *Store) RecentRuns(ctx context.Context, statuses []string, since time.Time, limit int, tag string, sc Scope) ([]Run, error) {
	cond, scopeArgs := sc.where(jobTeam)
	q := `SELECT ` + runCols + `, h.hostname, j.command, j.type, j.unit, j.description FROM runs r JOIN jobs j ON j.id = r.job_id JOIN hosts h ON h.id = j.host_id
		WHERE r.started_at >= ? AND j.removed_at IS NULL` + cond
	args := append([]any{since.Unix()}, scopeArgs...)
	if tag != "" {
		q += taggedJob
		args = append(args, tag, tag)
	}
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
			var host, cmd, typ, unit, desc string
			r, err = scanRun(rows, &host, &cmd, &typ, &unit, &desc)
			if r != nil {
				r.Hostname, r.JobCommand, r.JobType, r.JobUnit, r.JobDesc = host, cmd, typ, unit, desc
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
// their host before that date. The runs of jobs a retention rule covers
// keep their own number of days instead. Runs still flagged running are
// deleted too once they are that old (their end was lost), and so is any
// run dated more than a day in the future (none is stored since run times
// are capped at the time of receipt, but older databases may hold some).
// Resolved incidents go with the alerts. It returns the number of runs
// deleted.
func (s *Store) Prune(ctx context.Context, before time.Time) (int64, error) {
	now := time.Now()
	n, err := s.pruneRuns(ctx, before, now)
	if err != nil {
		return n, err
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM runs WHERE started_at > ?`, now.Add(24*time.Hour).Unix())
	if err != nil {
		return n, err
	}
	m, _ := res.RowsAffected()
	n += m
	if err := s.PruneIncidents(ctx, before, now); err != nil {
		return n, err
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM alerts WHERE created_at < ?`, before.Unix()); err != nil {
		return n, err
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM jobs WHERE removed_at IS NOT NULL AND removed_at < ?`, before.Unix()); err != nil {
		return n, err
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM instructions WHERE done_at IS NOT NULL AND done_at < ?`, before.Unix()); err != nil {
		return n, err
	}
	// One-off silences, a day after they ended.
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM silences WHERE ends_at IS NOT NULL AND ends_at < ?`, time.Now().Add(-24*time.Hour).Unix()); err != nil {
		return n, err
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, time.Now().Unix())
	return n, err
}
