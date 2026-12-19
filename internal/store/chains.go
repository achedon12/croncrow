package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Chain limits.
const (
	MaxChains      = 500
	ChainWindowMin = 1
	ChainWindowMax = 7 * 24 * 60
)

// ChainSlack is how much earlier than the end of the upstream run the
// downstream one may start and still count as following it (clocks of two
// hosts differ a little).
const ChainSlack = time.Minute

// Chain states, from the latest runs of its two jobs.
const (
	ChainIdle           = "idle"            // the upstream job hasn't finished a run yet
	ChainWaiting        = "waiting"         // the upstream run succeeded; the window is still open
	ChainOK             = "ok"              // the downstream job ran after the upstream run succeeded
	ChainMissed         = "missed"          // it didn't, within the window
	ChainUpstreamFailed = "upstream_failed" // the upstream run failed, and the downstream job didn't run
	ChainAfterFailure   = "after_failure"   // the downstream job ran although the upstream run failed
)

// ErrChainExists: the two jobs are chained already.
var ErrChainExists = errors.New("these jobs are chained already")

// ErrChainCycle: the chain would make a loop.
var ErrChainCycle = errors.New("this chain would make a loop")

// ChainRun is the run of a chain's job that its state comes from.
type ChainRun struct {
	ID        int64      `json:"id"`
	Status    string     `json:"status"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at"`
}

// ChainJob is one end of a chain, for display.
type ChainJob struct {
	ID       int64  `json:"id"`
	Label    string `json:"label"`
	Hostname string `json:"hostname"`
	HostID   int64  `json:"host_id"`
	TeamID   int64  `json:"team_id"`
	Status   string `json:"status"`
}

// Chain says that a job (downstream) must run after another (upstream).
type Chain struct {
	ID                int64     `json:"id"`
	Upstream          ChainJob  `json:"upstream"`
	Downstream        ChainJob  `json:"downstream"`
	WindowMinutes     int       `json:"window_minutes"`
	AlertMissing      bool      `json:"alert_missing"`
	AlertAfterFailure bool      `json:"alert_after_failure"`
	CreatedAt         time.Time `json:"created_at"`
	// TeamID: the downstream job's team, which the chain belongs to.
	TeamID int64 `json:"team_id"`
	// State and the runs it comes from (set by ChainStates).
	State          string    `json:"state"`
	UpstreamRun    *ChainRun `json:"upstream_run"`
	DownstreamRun  *ChainRun `json:"downstream_run"`
	JudgedUpstream int64     `json:"-"`
	JudgedDown     int64     `json:"-"`
}

const chainCols = `c.id, c.window_minutes, c.alert_missing, c.alert_after_failure, c.created_at,
	c.judged_upstream_run_id, c.judged_downstream_run_id,
	a.id, a.host_id, ha.hostname, COALESCE(a.team_id, ha.team_id), a.type, a.command, a.unit, a.description, a.alert_state,
	b.id, b.host_id, hb.hostname, COALESCE(b.team_id, hb.team_id), b.type, b.command, b.unit, b.description, b.alert_state`

const chainFrom = ` FROM job_chains c
	JOIN jobs a ON a.id = c.upstream_job_id JOIN hosts ha ON ha.id = a.host_id
	JOIN jobs b ON b.id = c.downstream_job_id JOIN hosts hb ON hb.id = b.host_id`

func scanChain(sc interface{ Scan(...any) error }) (*Chain, error) {
	var c Chain
	var missing, after int
	var created int64
	var a, b Job
	if err := sc.Scan(&c.ID, &c.WindowMinutes, &missing, &after, &created, &c.JudgedUpstream, &c.JudgedDown,
		&a.ID, &a.HostID, &a.Hostname, &a.TeamID, &a.Type, &a.Command, &a.Unit, &a.Description, &a.AlertState,
		&b.ID, &b.HostID, &b.Hostname, &b.TeamID, &b.Type, &b.Command, &b.Unit, &b.Description, &b.AlertState); err != nil {
		return nil, err
	}
	c.AlertMissing, c.AlertAfterFailure = missing != 0, after != 0
	c.CreatedAt = time.Unix(created, 0).UTC()
	end := func(j *Job) ChainJob {
		return ChainJob{ID: j.ID, Label: j.Label(), Hostname: j.Hostname, HostID: j.HostID, TeamID: j.TeamID, Status: j.AlertState}
	}
	c.Upstream, c.Downstream = end(&a), end(&b)
	c.TeamID = b.TeamID
	return &c, nil
}

// Chains lists the chains whose two jobs the scope sees, oldest first.
// With job set, only the chains of that job (either end).
func (s *Store) Chains(ctx context.Context, sc Scope, job int64) ([]Chain, error) {
	q := `SELECT ` + chainCols + chainFrom + ` WHERE 1`
	var args []any
	if job != 0 {
		q += ` AND (c.upstream_job_id = ? OR c.downstream_job_id = ?)`
		args = append(args, job, job)
	}
	for _, col := range []string{`COALESCE(a.team_id, ha.team_id)`, `COALESCE(b.team_id, hb.team_id)`} {
		w, wa := sc.where(col)
		q += w
		args = append(args, wa...)
	}
	rows, err := s.DB.QueryContext(ctx, q+` ORDER BY c.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Chain
	for rows.Next() {
		c, err := scanChain(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// ChainByID returns a chain.
func (s *Store) ChainByID(ctx context.Context, id int64) (*Chain, error) {
	c, err := scanChain(s.DB.QueryRowContext(ctx, `SELECT `+chainCols+chainFrom+` WHERE c.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

// ChainInput is a new chain or a change to one.
type ChainInput struct {
	Upstream, Downstream int64
	WindowMinutes        int
	AlertMissing         bool
	AlertAfterFailure    bool
}

// CreateChain adds a chain. Its upstream job's latest finished run counts
// as judged already: only the runs after it raise alerts.
func (s *Store) CreateChain(ctx context.Context, in ChainInput) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM job_chains`).Scan(&n); err != nil {
		return 0, err
	}
	if n >= MaxChains {
		return 0, ErrTooMany
	}
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM job_chains WHERE upstream_job_id = ? AND downstream_job_id = ?`,
		in.Upstream, in.Downstream).Scan(&exists); err != nil {
		return 0, err
	}
	if exists > 0 {
		return 0, ErrChainExists
	}
	// A loop: the upstream job already follows the downstream one, maybe
	// through others.
	var loop int
	if err := tx.QueryRowContext(ctx, `WITH RECURSIVE after(id) AS (
			SELECT downstream_job_id FROM job_chains WHERE upstream_job_id = ?
			UNION SELECT c.downstream_job_id FROM job_chains c JOIN after ON c.upstream_job_id = after.id
		) SELECT COUNT(*) FROM after WHERE id = ?`, in.Downstream, in.Upstream).Scan(&loop); err != nil {
		return 0, err
	}
	if loop > 0 {
		return 0, ErrChainCycle
	}
	var judgedUp, judgedDown int64
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM runs WHERE job_id = ? AND ended_at IS NOT NULL`, in.Upstream).Scan(&judgedUp)
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM runs WHERE job_id = ?`, in.Downstream).Scan(&judgedDown)
	res, err := tx.ExecContext(ctx, `INSERT INTO job_chains (upstream_job_id, downstream_job_id, window_minutes, alert_missing, alert_after_failure,
		created_at, judged_upstream_run_id, judged_downstream_run_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Upstream, in.Downstream, in.WindowMinutes, b2i(in.AlertMissing), b2i(in.AlertAfterFailure), time.Now().Unix(), judgedUp, judgedDown)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, ErrChainExists
		}
		return 0, err
	}
	id, _ := res.LastInsertId()
	return id, tx.Commit()
}

// UpdateChain changes a chain's window and alerts.
func (s *Store) UpdateChain(ctx context.Context, id int64, window int, missing, afterFailure bool) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE job_chains SET window_minutes = ?, alert_missing = ?, alert_after_failure = ? WHERE id = ?`,
		window, b2i(missing), b2i(afterFailure), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteChain removes a chain.
func (s *Store) DeleteChain(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM job_chains WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// JudgeChainUpstream records that the chain's upstream run was judged.
func (s *Store) JudgeChainUpstream(ctx context.Context, id, runID int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE job_chains SET judged_upstream_run_id = ? WHERE id = ? AND judged_upstream_run_id < ?`, runID, id, runID)
	return err
}

// JudgeChainDownstream records that the chain's downstream run was judged.
// It reports whether this call did it (false: judged already).
func (s *Store) JudgeChainDownstream(ctx context.Context, id, runID int64) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE job_chains SET judged_downstream_run_id = ? WHERE id = ? AND judged_downstream_run_id < ?`, runID, id, runID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// LastFinishedRun returns a job's latest run that ended (success or
// failure), or nil.
func (s *Store) LastFinishedRun(ctx context.Context, jobID int64) (*Run, error) {
	runs, err := s.queryRuns(ctx, `SELECT `+runCols+` FROM runs r WHERE r.job_id = ? AND r.ended_at IS NOT NULL
		AND r.status IN ('success', 'failed') ORDER BY r.ended_at DESC, r.id DESC LIMIT 1`, false, jobID)
	if err != nil || len(runs) == 0 {
		return nil, err
	}
	return &runs[0], nil
}

// FinishedRunBefore returns a job's latest run that ended (success or
// failure) at or before t, or nil.
func (s *Store) FinishedRunBefore(ctx context.Context, jobID int64, t time.Time) (*Run, error) {
	runs, err := s.queryRuns(ctx, `SELECT `+runCols+` FROM runs r WHERE r.job_id = ? AND r.ended_at IS NOT NULL AND r.ended_at <= ?
		AND r.status IN ('success', 'failed') ORDER BY r.ended_at DESC, r.id DESC LIMIT 1`, false, jobID, t.Unix())
	if err != nil || len(runs) == 0 {
		return nil, err
	}
	return &runs[0], nil
}

// FirstRunFrom returns a job's first (non missed) run started at or after
// t, or nil.
func (s *Store) FirstRunFrom(ctx context.Context, jobID int64, t time.Time) (*Run, error) {
	runs, err := s.queryRuns(ctx, `SELECT `+runCols+` FROM runs r WHERE r.job_id = ? AND r.status != 'missed' AND r.started_at >= ?
		ORDER BY r.started_at, r.id LIMIT 1`, false, jobID, t.Unix())
	if err != nil || len(runs) == 0 {
		return nil, err
	}
	return &runs[0], nil
}

func chainRun(r *Run) *ChainRun {
	if r == nil {
		return nil
	}
	return &ChainRun{ID: r.ID, Status: r.Status, StartedAt: r.StartedAt, EndedAt: r.EndedAt}
}

// ChainState works out a chain's state at now from its jobs' runs.
func (s *Store) ChainState(ctx context.Context, c *Chain, now time.Time) error {
	up, err := s.LastFinishedRun(ctx, c.Upstream.ID)
	if err != nil {
		return err
	}
	c.UpstreamRun = chainRun(up)
	if up == nil {
		c.State = ChainIdle
		return nil
	}
	down, err := s.FirstRunFrom(ctx, c.Downstream.ID, up.EndedAt.Add(-ChainSlack))
	if err != nil {
		return err
	}
	window := time.Duration(c.WindowMinutes) * time.Minute
	if down != nil && down.StartedAt.After(up.EndedAt.Add(window)) {
		// A run long after the window doesn't follow this one.
		down = nil
	}
	c.DownstreamRun = chainRun(down)
	switch {
	case up.Status == StatusFailed && down != nil:
		c.State = ChainAfterFailure
	case up.Status == StatusFailed:
		c.State = ChainUpstreamFailed
	case down != nil:
		c.State = ChainOK
	case now.Before(up.EndedAt.Add(window)):
		c.State = ChainWaiting
	default:
		c.State = ChainMissed
	}
	return nil
}

// ChainsOf lists every chain whose downstream job is jobID (for the
// monitor, unscoped).
func (s *Store) ChainsOf(ctx context.Context, downstream int64) ([]Chain, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+chainCols+chainFrom+` WHERE c.downstream_job_id = ? ORDER BY c.id`, downstream)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Chain
	for rows.Next() {
		c, err := scanChain(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// ChainGraphJob is a job of the chains graph: what its node shows.
type ChainGraphJob struct {
	ID       int64  `json:"id"`
	Label    string `json:"label"`
	Hostname string `json:"hostname"`
	HostID   int64  `json:"host_id"`
	TeamID   int64  `json:"team_id"`
	Type     string `json:"type"`
	// Status is the job's status from its latest run (ok, failing,
	// missed, running, unknown).
	Status    string     `json:"status"`
	LastRunAt *time.Time `json:"last_run_at"`
	// Removed: the job is no longer on its host.
	Removed bool `json:"removed"`
}

// ChainGraphJobs returns the jobs of ids for the chains graph, by id.
// Ids are at most two per chain, so at most 2 × MaxChains.
func (s *Store) ChainGraphJobs(ctx context.Context, ids []int64) ([]ChainGraphJob, error) {
	out := []ChainGraphJob{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT j.id, j.host_id, h.hostname, `+jobTeam+`, j.type, j.command, j.unit, j.description,
		j.status, j.last_run_at, j.removed_at IS NOT NULL
		FROM jobs j JOIN hosts h ON h.id = j.host_id WHERE j.id IN (?`+repeatComma(len(ids)-1)+`) ORDER BY j.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var j Job
		var last sql.NullInt64
		var removed int
		if err := rows.Scan(&j.ID, &j.HostID, &j.Hostname, &j.TeamID, &j.Type, &j.Command, &j.Unit, &j.Description,
			&j.Status, &last, &removed); err != nil {
			return nil, err
		}
		out = append(out, ChainGraphJob{ID: j.ID, Label: j.Label(), Hostname: j.Hostname, HostID: j.HostID, TeamID: j.TeamID,
			Type: j.Type, Status: j.Status, LastRunAt: timePtr(last), Removed: removed != 0})
	}
	return out, rows.Err()
}
