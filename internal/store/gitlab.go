package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// GitLab CI: the pipeline schedules of GitLab projects are jobs of type
// JobGitLab on a single virtual host of kind 'gitlab'.
const (
	JobGitLab    = "gitlab" // job type of a pipeline schedule
	SourceGitLab = "gitlab" // run source of a scheduled pipeline
	// GitLabGraceSeconds is the grace period a schedule's job starts
	// with: GitLab starts scheduled pipelines when its own cron worker
	// runs, and later still when its runners are busy.
	GitLabGraceSeconds = 1800
)

// IsGitLab reports whether the job is a GitLab pipeline schedule.
func (j *Job) IsGitLab() bool { return j.Type == JobGitLab }

// IsCI reports whether the job's runs are read from a CI service (GitHub
// Actions, GitLab CI, Gitea and Forgejo Actions) rather than reported by
// an agent.
func (j *Job) IsCI() bool { return j.IsGitHub() || j.IsGitLab() || j.IsGitea() }

// ErrProjectExists: the project is already monitored.
var ErrProjectExists = errors.New("this project is already monitored")

// GitLabProject is a GitLab project whose pipeline schedules are
// monitored.
type GitLabProject struct {
	ID int64
	// BaseURL is the GitLab the project lives on (https://gitlab.com),
	// Path its full path (group/subgroup/project).
	BaseURL string
	Path    string
	// Token is the access token, sealed with the server's secret key
	// together with BaseURL; TokenHint is what may be shown of it.
	Token           []byte
	TokenHint       string
	IntervalSeconds int
	TeamID          int64
	// WebURL is the project's page, as GitLab gave it.
	WebURL        string
	LastPollAt    *time.Time
	LastSuccessAt *time.Time
	LastError     string
	// LastWarning: what the last successful poll could not read.
	LastWarning    string
	LastDurationMs *int64
	// NextPollAt: when the next poll is due (nil: now).
	NextPollAt *time.Time
	// Failures counts the polls that failed in a row.
	Failures int
	// What GitLab said of the token's rate limit at the last poll.
	RateLimitRemaining *int
	RateLimitResetAt   *time.Time
	CreatedAt          time.Time
	// Jobs counts the project's jobs (its schedules) still present.
	Jobs int
}

// Name is the project as people know it: its path on its GitLab's host
// for a self-hosted GitLab, its path alone on gitlab.com.
func (p *GitLabProject) Name() string {
	host := strings.TrimPrefix(strings.TrimPrefix(p.BaseURL, "https://"), "http://")
	if strings.EqualFold(host, "gitlab.com") {
		return p.Path
	}
	return host + "/" + p.Path
}

const gitlabProjectCols = `p.id, p.base_url, p.path, p.token, p.token_hint, p.interval_seconds, p.team_id, p.web_url,
	p.last_poll_at, p.last_success_at, p.last_error, p.last_warning, p.last_duration_ms, p.next_poll_at, p.failures,
	p.rate_limit_remaining, p.rate_limit_reset_at, p.created_at,
	(SELECT COUNT(*) FROM gitlab_schedules s JOIN jobs j ON j.id = s.job_id WHERE s.project_id = p.id AND j.removed_at IS NULL)`

func scanGitLabProject(sc interface{ Scan(...any) error }) (*GitLabProject, error) {
	var p GitLabProject
	var polled, success, dur, next, remaining, reset sql.NullInt64
	var created int64
	if err := sc.Scan(&p.ID, &p.BaseURL, &p.Path, &p.Token, &p.TokenHint, &p.IntervalSeconds, &p.TeamID, &p.WebURL,
		&polled, &success, &p.LastError, &p.LastWarning, &dur, &next, &p.Failures, &remaining, &reset, &created, &p.Jobs); err != nil {
		return nil, err
	}
	p.LastPollAt, p.LastSuccessAt, p.LastDurationMs = timePtr(polled), timePtr(success), int64Ptr(dur)
	p.NextPollAt, p.RateLimitRemaining, p.RateLimitResetAt = timePtr(next), intPtr(remaining), timePtr(reset)
	p.CreatedAt = time.Unix(created, 0).UTC()
	return &p, nil
}

// GitLabHostID returns the id of the virtual host the schedules' jobs
// belong to.
func (s *Store) GitLabHostID(ctx context.Context) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM hosts WHERE kind = 'gitlab' ORDER BY id LIMIT 1`).Scan(&id)
	return id, err
}

func uniqueProject(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return ErrProjectExists
	}
	return err
}

// CreateGitLabProject adds a project.
func (s *Store) CreateGitLabProject(ctx context.Context, p *GitLabProject) (*GitLabProject, error) {
	team := p.TeamID
	if team == 0 {
		team = DefaultTeamID
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO gitlab_projects (base_url, path, token, token_hint, interval_seconds, team_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, p.BaseURL, p.Path, p.Token, p.TokenHint, p.IntervalSeconds, team, unix(time.Now()))
	if err != nil {
		return nil, uniqueProject(err)
	}
	id, _ := res.LastInsertId()
	return s.GitLabProjectByID(ctx, id)
}

// GitLabProjectByID returns one project.
func (s *Store) GitLabProjectByID(ctx context.Context, id int64) (*GitLabProject, error) {
	p, err := scanGitLabProject(s.DB.QueryRowContext(ctx, `SELECT `+gitlabProjectCols+` FROM gitlab_projects p WHERE p.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

// GitLabProjects lists the projects by GitLab and path.
func (s *Store) GitLabProjects(ctx context.Context) ([]GitLabProject, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+gitlabProjectCols+` FROM gitlab_projects p ORDER BY p.path, p.base_url, p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GitLabProject{}
	for rows.Next() {
		p, err := scanGitLabProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// CountGitLabProjects counts the projects.
func (s *Store) CountGitLabProjects(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gitlab_projects`).Scan(&n)
	return n, err
}

// UpdateGitLabProject saves a project's address, path, token, interval
// and team. Its jobs move to its team with it. A new address, path or
// token makes the next poll due at once.
func (s *Store) UpdateGitLabProject(ctx context.Context, p *GitLabProject) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE gitlab_projects SET
		next_poll_at = CASE WHEN base_url != ? OR path != ? OR token != ? THEN NULL ELSE next_poll_at END,
		failures = CASE WHEN base_url != ? OR path != ? OR token != ? THEN 0 ELSE failures END,
		base_url = ?, path = ?, token = ?, token_hint = ?, interval_seconds = ?, team_id = ?
		WHERE id = ? AND EXISTS (SELECT 1 FROM teams WHERE id = ?)`,
		p.BaseURL, p.Path, p.Token, p.BaseURL, p.Path, p.Token,
		p.BaseURL, p.Path, p.Token, p.TokenHint, p.IntervalSeconds, p.TeamID, p.ID, p.TeamID)
	if err != nil {
		return uniqueProject(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE jobs SET team_id = ? WHERE id IN (SELECT job_id FROM gitlab_schedules WHERE project_id = ?)`, p.TeamID, p.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteGitLabProject deletes a project with its jobs, their runs and
// alerts.
func (s *Store) DeleteGitLabProject(ctx context.Context, id int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM jobs WHERE id IN (SELECT job_id FROM gitlab_schedules WHERE project_id = ?)`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM gitlab_projects WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// GitLabPoll is the outcome of a poll of a project.
type GitLabPoll struct {
	At   time.Time
	Took time.Duration
	// Err is empty when the poll succeeded; Warning says what it could
	// not read then.
	Err     string
	Warning string
	// Next: when the next poll is due. Failures: the polls failed in a
	// row, this one included.
	Next     time.Time
	Failures int
	// WebURL: the project's page ("": unchanged).
	WebURL string
	// The token's rate limit, when GitLab told it.
	RateRemaining *int
	RateReset     *time.Time
}

// RecordGitLabPoll stores the outcome of a poll.
func (s *Store) RecordGitLabPoll(ctx context.Context, id int64, p GitLabPoll) error {
	var remaining any
	if p.RateRemaining != nil {
		remaining = *p.RateRemaining
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE gitlab_projects SET last_poll_at = ?, last_duration_ms = ?, last_error = ?,
		last_warning = CASE WHEN ? = '' THEN ? ELSE last_warning END,
		last_success_at = CASE WHEN ? = '' THEN ? ELSE last_success_at END,
		web_url = CASE WHEN ? != '' THEN ? ELSE web_url END,
		next_poll_at = ?, failures = ?,
		rate_limit_remaining = COALESCE(?, rate_limit_remaining), rate_limit_reset_at = COALESCE(?, rate_limit_reset_at)
		WHERE id = ?`,
		unix(p.At), p.Took.Milliseconds(), p.Err, p.Err, p.Warning, p.Err, unix(p.At), p.WebURL, p.WebURL,
		unix(p.Next), p.Failures, remaining, nullTime(p.RateReset), id)
	return err
}

// GitLabJob is one pipeline schedule, as a poll found it.
type GitLabJob struct {
	ScheduleID int64
	// Description is the schedule's description, Ref the branch or tag
	// it runs on.
	Description string
	Ref         string
	Cron        string
	// Timezone is the schedule's time zone (an IANA name).
	Timezone string
	WebURL   string
	// Inactive: the schedule is turned off; no run is expected.
	Inactive bool
}

// Key is the job's key: the project and the schedule. A schedule whose
// cron changes stays the same job.
func (j GitLabJob) Key(projectID int64) string {
	return fmt.Sprintf("gl:%d:%d", projectID, j.ScheduleID)
}

// SyncGitLabJobs upserts the jobs of a project's pipeline schedules, in
// the project's team, and marks the project's other jobs as removed. A new
// job starts with GitLabGraceSeconds of grace; a job that comes back, is
// turned on again or gets another schedule is checked from now on.
func (s *Store) SyncGitLabJobs(ctx context.Context, projectID int64, jobs []GitLabJob) error {
	hostID, err := s.GitLabHostID(ctx)
	if err != nil {
		return fmt.Errorf("gitlab host: %w", err)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Read here: the project may have been renamed or moved to another
	// team while it was polled.
	p := GitLabProject{ID: projectID}
	err = tx.QueryRowContext(ctx, `SELECT base_url, path, team_id FROM gitlab_projects WHERE id = ?`, projectID).Scan(&p.BaseURL, &p.Path, &p.TeamID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	before, err := snapshotJobs(ctx, tx, `id IN (SELECT job_id FROM gitlab_schedules WHERE project_id = ?)`, p.ID)
	if err != nil {
		return err
	}
	keep := []any{}
	for _, j := range jobs {
		label := p.Path + ": " + j.Description
		var id int64
		err := tx.QueryRowContext(ctx, `INSERT INTO jobs (host_id, key, type, source, schedule, timezone, command, description,
			grace_seconds, first_seen_at, checked_until, suspended, team_id)
			VALUES (?, ?, ?, ?, ?, ?, '', ?, ?, ?, ?, ?, ?)
			ON CONFLICT (host_id, key) DO UPDATE SET source = excluded.source, description = excluded.description,
				suspended = excluded.suspended, team_id = excluded.team_id,
				checked_until = CASE WHEN jobs.removed_at IS NOT NULL OR (jobs.suspended = 1 AND excluded.suspended = 0)
					OR jobs.schedule != excluded.schedule OR jobs.timezone != excluded.timezone
					THEN excluded.checked_until ELSE jobs.checked_until END,
				schedule = excluded.schedule, timezone = excluded.timezone,
				removed_at = NULL
			RETURNING id`,
			hostID, j.Key(p.ID), JobGitLab, j.Ref, j.Cron, j.Timezone, label, GitLabGraceSeconds, now, now, b2i(j.Inactive), p.TeamID).Scan(&id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO gitlab_schedules (job_id, project_id, schedule_id, ref, web_url) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (job_id) DO UPDATE SET ref = excluded.ref, web_url = excluded.web_url`,
			id, p.ID, j.ScheduleID, j.Ref, j.WebURL); err != nil {
			return err
		}
		keep = append(keep, id)
	}
	q := `UPDATE jobs SET removed_at = ? WHERE removed_at IS NULL AND id IN (SELECT job_id FROM gitlab_schedules WHERE project_id = ?)`
	args := []any{now, p.ID}
	if len(keep) > 0 {
		q += ` AND id NOT IN (?` + strings.Repeat(",?", len(keep)-1) + `)`
		args = append(args, keep...)
	}
	if _, err := tx.ExecContext(ctx, q, args...); err != nil {
		return err
	}
	after, err := snapshotJobs(ctx, tx, `id IN (SELECT job_id FROM gitlab_schedules WHERE project_id = ?)`, p.ID)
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

// GitLabSchedule says where a job of a pipeline schedule comes from.
type GitLabSchedule struct {
	JobID      int64
	ProjectID  int64
	ScheduleID int64
	Ref        string
	WebURL     string
}

// GitLabScheduleOf returns where a job of a pipeline schedule comes from.
func (s *Store) GitLabScheduleOf(ctx context.Context, jobID int64) (*GitLabSchedule, error) {
	var g GitLabSchedule
	err := s.DB.QueryRowContext(ctx, `SELECT job_id, project_id, schedule_id, ref, web_url FROM gitlab_schedules WHERE job_id = ?`, jobID).
		Scan(&g.JobID, &g.ProjectID, &g.ScheduleID, &g.Ref, &g.WebURL)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &g, err
}

// GitLabSeen maps each schedule's job to the last successful poll of its
// project: the missed run check never looks past it, since the runs up to
// then are stored.
func (s *Store) GitLabSeen(ctx context.Context) (map[int64]time.Time, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT s.job_id, p.last_success_at FROM gitlab_schedules s JOIN gitlab_projects p ON p.id = s.project_id
		WHERE p.last_success_at IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]time.Time{}
	for rows.Next() {
		var id, at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = time.Unix(at, 0).UTC()
	}
	return out, rows.Err()
}
