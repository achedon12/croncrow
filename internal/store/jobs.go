package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/cronexpr"
	"github.com/achedon12/croncrow/internal/protocol"
)

// Run statuses.
const (
	StatusSuccess = "success" // exited 0
	StatusFailed  = "failed"  // exited non-zero
	StatusMissed  = "missed"  // expected but did not start within the grace period
	StatusRunning = "running" // in progress
	StatusUnknown = "unknown" // started per cron logs, outcome unknown
)

// Job statuses, derived from the latest run.
const (
	JobOK      = "ok"
	JobFailing = "failing"
	JobMissed  = "missed"
	JobRunning = "running"
	JobUnknown = "unknown" // never ran, or outcome unknown
)

// Push checks are jobs that report themselves through a ping URL.
const (
	JobPush    = "push" // job type of a push check
	SourcePush = "push" // run source of a ping
)

// Job is a scheduled job on a host.
type Job struct {
	ID              int64      `json:"id"`
	HostID          int64      `json:"host_id"`
	Hostname        string     `json:"hostname"`
	HostTimezone    string     `json:"host_timezone"`
	HostOffline     bool       `json:"host_offline"`
	Key             string     `json:"key"`
	Type            string     `json:"type"`
	Source          string     `json:"source"`
	Line            int        `json:"line"`
	User            string     `json:"user"`
	Schedule        string     `json:"schedule"`
	Timezone        string     `json:"timezone"`
	Command         string     `json:"command"`
	Unit            string     `json:"unit"`
	Service         string     `json:"service"`
	Description     string     `json:"description"`
	NextRunAt       *time.Time `json:"next_run_at"`
	LastTriggerAt   *time.Time `json:"-"`
	FullTracking    bool       `json:"full_tracking"`
	Trackable       bool       `json:"trackable"`
	TrackingPending *bool      `json:"tracking_pending"`
	TrackingError   string     `json:"tracking_error"`
	GraceSeconds    *int       `json:"grace_seconds"`
	Muted           bool       `json:"muted"`
	Status          string     `json:"status"`
	AlertState      string     `json:"-"`
	LastRunAt       *time.Time `json:"last_run_at"`
	LastExitCode    *int       `json:"last_exit_code"`
	LastDurationMs  *int64     `json:"last_duration_ms"`
	FirstSeenAt     time.Time  `json:"first_seen_at"`
	CheckedUntil    *time.Time `json:"-"`
	ExpectedAt      *time.Time `json:"-"`
	RemovedAt       *time.Time `json:"removed_at"`
	RunCount        int        `json:"run_count"`
	// BadgeID makes the public status badge's URL; empty: no badge.
	BadgeID string `json:"-"`
	// Push checks only: the period (nil for a cron schedule) and the
	// secret part of the ping URL.
	PeriodSeconds *int   `json:"-"`
	PushUUID      string `json:"-"`
	// Duration alerts: the longest a run may take (nil: no limit), and
	// how many times its median a run may take (nil: the server's
	// setting, 0: off).
	MaxRuntimeSeconds *int     `json:"-"`
	SlowFactor        *float64 `json:"-"`
	// Resource alerts (0.7.0): the most memory (MB) and CPU time
	// (seconds) a run may use (nil: no limit).
	MaxMemoryMB   *int `json:"-"`
	MaxCPUSeconds *int `json:"-"`
	// AnomalyAlert (0.8.0): which duration anomalies of its runs are
	// alerted (AnomalyAlert*: off, long only, long and short).
	AnomalyAlert string `json:"-"`
	// SkipHolidays (0.9.0): the job is not expected on the holidays of
	// the calendars covering it.
	SkipHolidays bool `json:"-"`
	// Tags: the job's own, and its host's (which apply to it too).
	Tags     []string `json:"-"`
	HostTags []string `json:"-"`
	// Kubernetes CronJobs and Ofelia jobs.
	Suspended bool   `json:"suspended"`
	Container string `json:"container"`
	Image     string `json:"image"`
	// ProhibitOverlap: a Nomad periodic job that does not start while its
	// previous run is still going.
	ProhibitOverlap bool `json:"prohibit_overlap"`
	// CronEnv: the environment of a cron line, as its agent reports it
	// (nil: not reported, an agent older than 0.9.0 or another type).
	CronEnv *protocol.CronEnv `json:"-"`
	// Output assertions (RE2 patterns, empty: none).
	OutputSuccessPattern string `json:"-"`
	OutputFailurePattern string `json:"-"`
	// HostAllowRunNow: the job's agent lets admins start jobs at once.
	HostAllowRunNow bool `json:"-"`
	// TeamID is the job's team: its own, else its host's.
	TeamID int64 `json:"team_id"`
	// OwnTeam: the job has a team of its own, not its host's.
	OwnTeam bool `json:"-"`
	// The job's owner: an account or a team (nil: none of its own).
	OwnerUserID *int64 `json:"-"`
	OwnerTeamID *int64 `json:"-"`
}

// RunNowTypes are the job types an agent can start at once.
var RunNowTypes = map[string]bool{protocol.JobCron: true, protocol.JobAnacron: true, protocol.JobRunParts: true, protocol.JobTimer: true}

// Runnable reports whether "Run now" applies to the job: a type the agent
// can start, still present, on a host whose agent allows it.
func (j *Job) Runnable() bool {
	return RunNowTypes[j.Type] && j.RemovedAt == nil && j.HostAllowRunNow
}

// IsPush reports whether the job is a push check.
func (j *Job) IsPush() bool { return j.Type == JobPush }

// ParseSchedule parses the job's schedule: the go-cron syntax (seconds,
// "@every") for Kubernetes CronJobs, Ofelia jobs and Windows tasks, classic
// cron for the others. A Windows task whose triggers have no calendar has
// a description instead, which does not parse: no run is expected. A
// Nomad job's spec is read as Nomad reads it (cronexpr.ParseNomad); one
// with several specs does not parse either.
func (j *Job) ParseSchedule() (*cronexpr.Schedule, error) {
	if j.Type == protocol.JobNomad {
		return cronexpr.ParseNomad(j.Schedule)
	}
	if j.HasGoCronSchedule() {
		return cronexpr.ParseExtended(j.Schedule)
	}
	return cronexpr.Parse(j.Schedule)
}

// HasGoCronSchedule reports whether the job's schedule uses the go-cron
// syntax (Kubernetes CronJobs, Ofelia jobs, Windows tasks and launchd
// jobs).
func (j *Job) HasGoCronSchedule() bool {
	return j.Type == protocol.JobK8sCronJob || j.Type == protocol.JobOfelia || j.Type == protocol.JobSchTask ||
		j.Type == protocol.JobLaunchd
}

// Period returns the fixed interval between two runs: a push check's
// period, or an "@every" schedule. 0 for calendar schedules.
func (j *Job) Period() time.Duration {
	if j.IsPush() {
		if j.PeriodSeconds != nil && *j.PeriodSeconds > 0 {
			return time.Duration(*j.PeriodSeconds) * time.Second
		}
		return 0
	}
	if !j.HasGoCronSchedule() {
		return 0
	}
	if s, err := j.ParseSchedule(); err == nil {
		return s.Every()
	}
	return 0
}

// Zone returns the job's schedule time zone (CRON_TZ, else the host's).
func (j *Job) Zone() *time.Location {
	for _, name := range []string{j.Timezone, j.HostTimezone} {
		if name == "" {
			continue
		}
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	return time.UTC
}

const jobCols = `j.id, j.host_id, h.hostname, h.timezone, h.offline, j.key, j.type, j.source, j.line, j.user, j.schedule, j.timezone,
	j.command, j.unit, j.service, j.description, j.next_run_at, j.last_trigger_at, j.full_tracking, j.trackable,
	j.tracking_pending, j.tracking_error, j.grace_seconds, j.muted, j.status, j.alert_state, j.last_run_at, j.first_seen_at,
	j.checked_until, j.expected_at, j.removed_at,
	(SELECT r.exit_code FROM runs r WHERE r.job_id = j.id AND r.status != 'missed' ORDER BY r.started_at DESC, r.id DESC LIMIT 1),
	(SELECT r.duration_ms FROM runs r WHERE r.job_id = j.id AND r.status != 'missed' ORDER BY r.started_at DESC, r.id DESC LIMIT 1),
	(SELECT COUNT(*) FROM runs r WHERE r.job_id = j.id),
	(SELECT p.period_seconds FROM push_checks p WHERE p.job_id = j.id),
	COALESCE((SELECT p.uuid FROM push_checks p WHERE p.job_id = j.id), ''),
	j.max_runtime_seconds, j.slow_factor, COALESCE(j.badge_id, ''), j.suspended, j.container, j.image, j.output_success_pattern, j.output_failure_pattern, h.allow_run_now, ` + jobTagsCol + `, ` + hostTagsCol + `,
	` + jobTeam + `, j.team_id IS NOT NULL, j.owner_user_id, j.owner_team_id, j.max_memory_mb, j.max_cpu_seconds, j.anomaly_alert,
	j.prohibit_overlap, j.skip_holidays, j.cron_env`

func scanJob(sc interface{ Scan(...any) error }) (*Job, error) {
	var j Job
	var hostOff, full, trackable, muted, suspended, runNow, ownTeam, overlap, skipHolidays int
	var next, trig, pending, grace, last, checked, expected, removed, exit, dur, period, maxRuntime, ownerUser, ownerTeam, maxMem, maxCPU sql.NullInt64
	var slow sql.NullFloat64
	var cronEnv sql.NullString
	var first int64
	var tags, hostTags string
	if err := sc.Scan(&j.ID, &j.HostID, &j.Hostname, &j.HostTimezone, &hostOff, &j.Key, &j.Type, &j.Source, &j.Line, &j.User,
		&j.Schedule, &j.Timezone, &j.Command, &j.Unit, &j.Service, &j.Description, &next, &trig, &full, &trackable,
		&pending, &j.TrackingError, &grace, &muted, &j.Status, &j.AlertState, &last, &first, &checked, &expected, &removed,
		&exit, &dur, &j.RunCount, &period, &j.PushUUID, &maxRuntime, &slow, &j.BadgeID,
		&suspended, &j.Container, &j.Image, &j.OutputSuccessPattern, &j.OutputFailurePattern, &runNow, &tags, &hostTags,
		&j.TeamID, &ownTeam, &ownerUser, &ownerTeam, &maxMem, &maxCPU, &j.AnomalyAlert, &overlap, &skipHolidays, &cronEnv); err != nil {
		return nil, err
	}
	j.HostOffline, j.FullTracking, j.Trackable, j.Muted = hostOff != 0, full != 0, trackable != 0, muted != 0
	j.Suspended, j.HostAllowRunNow, j.OwnTeam, j.ProhibitOverlap = suspended != 0, runNow != 0, ownTeam != 0, overlap != 0
	j.OwnerUserID, j.OwnerTeamID = int64Ptr(ownerUser), int64Ptr(ownerTeam)
	j.SkipHolidays = skipHolidays != 0
	j.NextRunAt, j.LastTriggerAt, j.LastRunAt = timePtr(next), timePtr(trig), timePtr(last)
	j.TrackingPending, j.GraceSeconds = boolPtr(pending), intPtr(grace)
	j.FirstSeenAt = time.Unix(first, 0).UTC()
	j.CheckedUntil, j.ExpectedAt, j.RemovedAt = timePtr(checked), timePtr(expected), timePtr(removed)
	j.LastExitCode, j.LastDurationMs = intPtr(exit), int64Ptr(dur)
	j.PeriodSeconds, j.MaxRuntimeSeconds = intPtr(period), intPtr(maxRuntime)
	j.MaxMemoryMB, j.MaxCPUSeconds = intPtr(maxMem), intPtr(maxCPU)
	if slow.Valid {
		j.SlowFactor = &slow.Float64
	}
	j.Tags, j.HostTags = splitTags(tags), splitTags(hostTags)
	if cronEnv.Valid {
		var env protocol.CronEnv
		if json.Unmarshal([]byte(cronEnv.String), &env) == nil {
			j.CronEnv = &env
		}
	}
	return &j, nil
}

// SyncInventory upserts the jobs of a host and marks the ones that
// disappeared as removed. What changed in their definitions is recorded
// (see recordChanges).
func (s *Store) SyncInventory(ctx context.Context, hostID int64, jobs []protocol.Job) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	before, err := snapshotJobs(ctx, tx, `host_id = ?`, hostID)
	if err != nil {
		return err
	}
	keys := make([]any, 0, len(jobs)+1)
	keys = append(keys, hostID)
	for _, j := range jobs {
		if j.Key == "" {
			continue
		}
		keys = append(keys, j.Key)
		_, err := tx.ExecContext(ctx, `INSERT INTO jobs (host_id, key, type, source, line, user, schedule, timezone, command, unit, service,
			description, next_run_at, last_trigger_at, full_tracking, trackable, first_seen_at, checked_until, suspended, container, image,
			prohibit_overlap, cron_env)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (host_id, key) DO UPDATE SET type = excluded.type, source = excluded.source, line = excluded.line,
				user = excluded.user, schedule = excluded.schedule, timezone = excluded.timezone, command = excluded.command,
				unit = excluded.unit, service = excluded.service, description = excluded.description,
				next_run_at = excluded.next_run_at, last_trigger_at = excluded.last_trigger_at,
				full_tracking = excluded.full_tracking, trackable = excluded.trackable,
				suspended = excluded.suspended, container = excluded.container, image = excluded.image,
				prohibit_overlap = excluded.prohibit_overlap, cron_env = excluded.cron_env,
				tracking_pending = CASE WHEN jobs.tracking_pending = excluded.full_tracking THEN NULL ELSE jobs.tracking_pending END,
				checked_until = CASE WHEN jobs.removed_at IS NOT NULL THEN excluded.checked_until ELSE jobs.checked_until END,
				removed_at = NULL`,
			hostID, j.Key, j.Type, j.Source, j.Line, j.User, j.Schedule, j.Timezone, j.Command, j.Unit, j.Service,
			j.Description, nullTime(j.NextRunAt), nullTime(j.LastRunAt), b2i(j.FullTracking), b2i(j.Trackable), now, now,
			b2i(j.Suspended), j.Container, j.Image, b2i(j.ProhibitOverlap), cronEnvJSON(j.CronEnv))
		if err != nil {
			return err
		}
	}
	q := `UPDATE jobs SET removed_at = ? WHERE host_id = ? AND removed_at IS NULL`
	args := []any{now}
	args = append(args, keys...)
	if len(keys) > 1 {
		q += ` AND key NOT IN (?` + strings.Repeat(",?", len(keys)-2) + `)`
	}
	if _, err := tx.ExecContext(ctx, q, args...); err != nil {
		return err
	}
	after, err := snapshotJobs(ctx, tx, `host_id = ?`, hostID)
	if err != nil {
		return err
	}
	changes, err := recordChanges(ctx, tx, hostID, before, after, now)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.notifyChanges(ctx, hostID, changes)
	return nil
}

// cronEnvJSON is how a cron line's environment is stored: JSON, NULL when
// the agent did not report it.
func cronEnvJSON(env *protocol.CronEnv) any {
	if env == nil {
		return nil
	}
	b, err := json.Marshal(env)
	if err != nil {
		return nil
	}
	return string(b)
}

// JobFilter selects jobs.
type JobFilter struct {
	HostID int64
	Type   string
	Status string
	Query  string
	// Tag: jobs carrying it, or whose host carries it.
	Tag     string
	Removed bool
	Limit   int
	Offset  int
	// Scope: the teams whose jobs are listed.
	Scope Scope
}

// Jobs lists jobs.
func (s *Store) Jobs(ctx context.Context, f JobFilter) ([]Job, error) {
	jobs, _, err := s.JobsPage(ctx, f)
	return jobs, err
}

// JobsPage lists jobs and returns the total matching the filter.
func (s *Store) JobsPage(ctx context.Context, f JobFilter) ([]Job, int, error) {
	where := ` FROM jobs j JOIN hosts h ON h.id = j.host_id WHERE 1 = 1`
	var args []any
	if !f.Removed {
		where += ` AND j.removed_at IS NULL`
	}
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
		where += ` AND j.status = ?`
		args = append(args, f.Status)
	}
	if f.Tag != "" {
		where += taggedJob
		args = append(args, f.Tag, f.Tag)
	}
	if f.Query != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Query) + "%"
		where += ` AND (j.command LIKE ? ESCAPE '\' OR j.schedule LIKE ? ESCAPE '\' OR j.description LIKE ? ESCAPE '\'
			OR j.source LIKE ? ESCAPE '\' OR j.unit LIKE ? ESCAPE '\' OR j.user LIKE ? ESCAPE '\' OR h.hostname LIKE ? ESCAPE '\')`
		for i := 0; i < 7; i++ {
			args = append(args, like)
		}
	}
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT ` + jobCols + where + ` ORDER BY h.hostname COLLATE NOCASE, j.type, j.source, j.line, j.id`
	if f.Limit > 0 {
		q += ` LIMIT ? OFFSET ?`
		args = append(args, f.Limit, f.Offset)
	}
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *j)
	}
	return out, total, rows.Err()
}

// JobByID returns one job.
func (s *Store) JobByID(ctx context.Context, id int64) (*Job, error) {
	j, err := scanJob(s.DB.QueryRowContext(ctx, `SELECT `+jobCols+` FROM jobs j JOIN hosts h ON h.id = j.host_id WHERE j.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

// JobByKey returns the job of a host by its agent key.
func (s *Store) JobByKey(ctx context.Context, hostID int64, key string) (*Job, error) {
	j, err := scanJob(s.DB.QueryRowContext(ctx, `SELECT `+jobCols+` FROM jobs j JOIN hosts h ON h.id = j.host_id WHERE j.host_id = ? AND j.key = ?`, hostID, key))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

// SetJobGrace sets (or clears with nil) the grace period override.
func (s *Store) SetJobGrace(ctx context.Context, id int64, seconds *int) error {
	var v any
	if seconds != nil {
		v = *seconds
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET grace_seconds = ? WHERE id = ?`, v, id)
	return err
}

// SetJobMuted mutes or unmutes alerts for a job.
func (s *Store) SetJobMuted(ctx context.Context, id int64, muted bool) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET muted = ? WHERE id = ?`, b2i(muted), id)
	return err
}

// SetJobMaxRuntime sets (or clears with nil) a job's maximum runtime.
func (s *Store) SetJobMaxRuntime(ctx context.Context, id int64, seconds *int) error {
	var v any
	if seconds != nil {
		v = *seconds
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET max_runtime_seconds = ? WHERE id = ?`, v, id)
	return err
}

// SetJobMaxMemory sets (or clears with nil) the most memory, in MB, a run
// of the job may use.
func (s *Store) SetJobMaxMemory(ctx context.Context, id int64, mb *int) error {
	var v any
	if mb != nil {
		v = *mb
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET max_memory_mb = ? WHERE id = ?`, v, id)
	return err
}

// SetJobMaxCPU sets (or clears with nil) the most CPU time, in seconds, a
// run of the job may use.
func (s *Store) SetJobMaxCPU(ctx context.Context, id int64, seconds *int) error {
	var v any
	if seconds != nil {
		v = *seconds
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET max_cpu_seconds = ? WHERE id = ?`, v, id)
	return err
}

// SetJobSlowFactor sets a job's slow-run factor: nil follows the server's
// setting, 0 turns slow-run alerts off for the job.
func (s *Store) SetJobSlowFactor(ctx context.Context, id int64, factor *float64) error {
	var v any
	if factor != nil {
		v = *factor
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET slow_factor = ? WHERE id = ?`, v, id)
	return err
}

// SetJobAlertState records the alerting state (ok, failing, missed).
func (s *Store) SetJobAlertState(ctx context.Context, id int64, state string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET alert_state = ? WHERE id = ?`, state, id)
	return err
}

// SetJobCheck stores the missed-run checker's progress.
func (s *Store) SetJobCheck(ctx context.Context, id int64, checkedUntil, expectedAt *time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET checked_until = ?, expected_at = ? WHERE id = ?`, nullTime(checkedUntil), nullTime(expectedAt), id)
	return err
}

// refreshJobStatus sets the job status from its latest run.
func refreshJobStatus(ctx context.Context, ex interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, jobID int64) error {
	_, err := ex.ExecContext(ctx, `UPDATE jobs SET
		status = COALESCE((SELECT CASE r.status WHEN 'success' THEN 'ok' WHEN 'failed' THEN 'failing' WHEN 'missed' THEN 'missed'
			WHEN 'running' THEN 'running' ELSE 'unknown' END
			FROM runs r WHERE r.job_id = jobs.id ORDER BY COALESCE(r.scheduled_at, r.started_at) DESC, r.id DESC LIMIT 1), 'unknown'),
		last_run_at = (SELECT MAX(r.started_at) FROM runs r WHERE r.job_id = jobs.id AND r.status != 'missed')
		WHERE id = ?`, jobID)
	return err
}

// StatusCounts returns the number of active jobs per status, of the jobs
// carrying tag (or whose host carries it) when it is not empty.
// It counts the jobs of the teams the scope sees.
func (s *Store) StatusCounts(ctx context.Context, tag string, sc Scope) (map[string]int, error) {
	cond, args := sc.where(jobTeam)
	q := `SELECT j.status, COUNT(*) FROM jobs j JOIN hosts h ON h.id = j.host_id WHERE j.removed_at IS NULL` + cond
	if tag != "" {
		q += taggedJob
		args = append(args, tag, tag)
	}
	rows, err := s.DB.QueryContext(ctx, q+` GROUP BY j.status`, args...)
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

// SetJobAssertions sets a job's output rules (empty patterns: none).
func (s *Store) SetJobAssertions(ctx context.Context, id int64, success, failure string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET output_success_pattern = ?, output_failure_pattern = ? WHERE id = ?`, success, failure, id)
	return err
}

// ErrJobNotRemoved is returned when deleting a job its host still reports.
var ErrJobNotRemoved = errors.New("this job is still on its host: only a job no longer reported can be deleted")

// DeleteRemovedJob deletes a job no longer reported by its host, with its
// runs and everything attached to it.
func (s *Store) DeleteRemovedJob(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM jobs WHERE id = ? AND removed_at IS NOT NULL`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return nil
	}
	if _, err := s.JobByID(ctx, id); err != nil {
		return err
	}
	return ErrJobNotRemoved
}
