package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// GitHub Actions: the scheduled workflows of GitHub repositories are jobs
// of type JobGitHub on a single virtual host of kind 'github'.
const (
	JobGitHub    = "github" // job type of a scheduled workflow
	SourceGitHub = "github" // run source of a workflow run
	// GitHubGraceSeconds is the grace period a workflow's job starts
	// with: GitHub often starts scheduled runs late, by up to half an
	// hour when it is busy.
	GitHubGraceSeconds = 1800
)

// IsGitHub reports whether the job is a scheduled GitHub workflow.
func (j *Job) IsGitHub() bool { return j.Type == JobGitHub }

// ErrRepoExists: the repository is already monitored.
var ErrRepoExists = errors.New("this repository is already monitored")

// GitHubRepo is a GitHub repository whose scheduled workflows are
// monitored.
type GitHubRepo struct {
	ID    int64
	Owner string
	Name  string
	// Token is the access token, sealed with the server's secret key;
	// TokenHint is what may be shown of it.
	Token           []byte
	TokenHint       string
	IntervalSeconds int
	TeamID          int64
	DefaultBranch   string
	LastPollAt      *time.Time
	LastSuccessAt   *time.Time
	LastError       string
	// LastWarning: what the last successful poll could not read.
	LastWarning    string
	LastDurationMs *int64
	// NextPollAt: when the next poll is due (nil: now).
	NextPollAt *time.Time
	// Failures counts the polls that failed in a row.
	Failures int
	// What GitHub said of the token's rate limit at the last poll.
	RateLimitRemaining *int
	RateLimitResetAt   *time.Time
	CreatedAt          time.Time
	// Jobs counts the repository's jobs (its workflows' crons) still
	// present.
	Jobs int
}

// FullName is owner/name.
func (r *GitHubRepo) FullName() string { return r.Owner + "/" + r.Name }

const githubRepoCols = `g.id, g.owner, g.name, g.token, g.token_hint, g.interval_seconds, g.team_id, g.default_branch,
	g.last_poll_at, g.last_success_at, g.last_error, g.last_warning, g.last_duration_ms, g.next_poll_at, g.failures,
	g.rate_limit_remaining, g.rate_limit_reset_at, g.created_at,
	(SELECT COUNT(*) FROM github_workflows w JOIN jobs j ON j.id = w.job_id WHERE w.repo_id = g.id AND j.removed_at IS NULL)`

func scanGitHubRepo(sc interface{ Scan(...any) error }) (*GitHubRepo, error) {
	var g GitHubRepo
	var polled, success, dur, next, remaining, reset sql.NullInt64
	var created int64
	if err := sc.Scan(&g.ID, &g.Owner, &g.Name, &g.Token, &g.TokenHint, &g.IntervalSeconds, &g.TeamID, &g.DefaultBranch,
		&polled, &success, &g.LastError, &g.LastWarning, &dur, &next, &g.Failures, &remaining, &reset, &created, &g.Jobs); err != nil {
		return nil, err
	}
	g.LastPollAt, g.LastSuccessAt, g.LastDurationMs = timePtr(polled), timePtr(success), int64Ptr(dur)
	g.NextPollAt, g.RateLimitRemaining, g.RateLimitResetAt = timePtr(next), intPtr(remaining), timePtr(reset)
	g.CreatedAt = time.Unix(created, 0).UTC()
	return &g, nil
}

// GitHubHostID returns the id of the virtual host the workflows' jobs
// belong to.
func (s *Store) GitHubHostID(ctx context.Context) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM hosts WHERE kind = 'github' ORDER BY id LIMIT 1`).Scan(&id)
	return id, err
}

// CreateGitHubRepo adds a repository.
func (s *Store) CreateGitHubRepo(ctx context.Context, g *GitHubRepo) (*GitHubRepo, error) {
	team := g.TeamID
	if team == 0 {
		team = DefaultTeamID
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO github_repos (owner, name, token, token_hint, interval_seconds, team_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, g.Owner, g.Name, g.Token, g.TokenHint, g.IntervalSeconds, team, unix(time.Now()))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return nil, ErrRepoExists
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GitHubRepoByID(ctx, id)
}

// GitHubRepoByID returns one repository.
func (s *Store) GitHubRepoByID(ctx context.Context, id int64) (*GitHubRepo, error) {
	g, err := scanGitHubRepo(s.DB.QueryRowContext(ctx, `SELECT `+githubRepoCols+` FROM github_repos g WHERE g.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return g, err
}

// GitHubRepos lists the repositories by name.
func (s *Store) GitHubRepos(ctx context.Context) ([]GitHubRepo, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+githubRepoCols+` FROM github_repos g ORDER BY g.owner, g.name, g.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GitHubRepo{}
	for rows.Next() {
		g, err := scanGitHubRepo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *g)
	}
	return out, rows.Err()
}

// CountGitHubRepos counts the repositories.
func (s *Store) CountGitHubRepos(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM github_repos`).Scan(&n)
	return n, err
}

// UpdateGitHubRepo saves a repository's name, token, interval and team.
// Its jobs move to its team with it. A new name or token makes the next
// poll due at once.
func (s *Store) UpdateGitHubRepo(ctx context.Context, g *GitHubRepo) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE github_repos SET
		next_poll_at = CASE WHEN owner != ? OR name != ? OR token != ? THEN NULL ELSE next_poll_at END,
		failures = CASE WHEN owner != ? OR name != ? OR token != ? THEN 0 ELSE failures END,
		owner = ?, name = ?, token = ?, token_hint = ?, interval_seconds = ?, team_id = ?
		WHERE id = ? AND EXISTS (SELECT 1 FROM teams WHERE id = ?)`,
		g.Owner, g.Name, g.Token, g.Owner, g.Name, g.Token,
		g.Owner, g.Name, g.Token, g.TokenHint, g.IntervalSeconds, g.TeamID, g.ID, g.TeamID)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return ErrRepoExists
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE jobs SET team_id = ? WHERE id IN (SELECT job_id FROM github_workflows WHERE repo_id = ?)`, g.TeamID, g.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteGitHubRepo deletes a repository with its jobs, their runs and
// alerts.
func (s *Store) DeleteGitHubRepo(ctx context.Context, id int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM jobs WHERE id IN (SELECT job_id FROM github_workflows WHERE repo_id = ?)`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM github_repos WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// GitHubPoll is the outcome of a poll of a repository.
type GitHubPoll struct {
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
	// DefaultBranch: the branch read ("": unchanged).
	DefaultBranch string
	// The token's rate limit, when GitHub told it.
	RateRemaining *int
	RateReset     *time.Time
}

// RecordGitHubPoll stores the outcome of a poll.
func (s *Store) RecordGitHubPoll(ctx context.Context, id int64, p GitHubPoll) error {
	var remaining any
	if p.RateRemaining != nil {
		remaining = *p.RateRemaining
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE github_repos SET last_poll_at = ?, last_duration_ms = ?, last_error = ?,
		last_warning = CASE WHEN ? = '' THEN ? ELSE last_warning END,
		last_success_at = CASE WHEN ? = '' THEN ? ELSE last_success_at END,
		default_branch = CASE WHEN ? != '' THEN ? ELSE default_branch END,
		next_poll_at = ?, failures = ?,
		rate_limit_remaining = COALESCE(?, rate_limit_remaining), rate_limit_reset_at = COALESCE(?, rate_limit_reset_at)
		WHERE id = ?`,
		unix(p.At), p.Took.Milliseconds(), p.Err, p.Err, p.Warning, p.Err, unix(p.At), p.DefaultBranch, p.DefaultBranch,
		unix(p.Next), p.Failures, remaining, nullTime(p.RateReset), id)
	return err
}

// GitHubJob is one cron of a scheduled workflow, as a poll found it.
type GitHubJob struct {
	WorkflowID int64
	// Name is the workflow's name, Path its file.
	Name    string
	Path    string
	HTMLURL string
	Cron    string
	// Disabled: the workflow is turned off (by hand, or by GitHub after
	// a long time without activity); no run is expected.
	Disabled bool
}

// Key is the job's key: the repository, the workflow and the cron.
func (j GitHubJob) Key(repoID int64) string {
	return fmt.Sprintf("gh:%d:%d:%s", repoID, j.WorkflowID, j.Cron)
}

// SyncGitHubJobs upserts the jobs of a repository's scheduled workflows,
// in the repository's team, and marks the repository's other jobs as
// removed. A new job starts with GitHubGraceSeconds of grace; a job that
// comes back, or is turned on again, is checked from now on.
func (s *Store) SyncGitHubJobs(ctx context.Context, repoID int64, jobs []GitHubJob) error {
	hostID, err := s.GitHubHostID(ctx)
	if err != nil {
		return fmt.Errorf("github host: %w", err)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Read here: the repository may have been renamed or moved to
	// another team while it was polled.
	g := GitHubRepo{ID: repoID}
	err = tx.QueryRowContext(ctx, `SELECT owner, name, team_id FROM github_repos WHERE id = ?`, repoID).Scan(&g.Owner, &g.Name, &g.TeamID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	before, err := snapshotJobs(ctx, tx, `id IN (SELECT job_id FROM github_workflows WHERE repo_id = ?)`, g.ID)
	if err != nil {
		return err
	}
	keep := []any{}
	for _, j := range jobs {
		key := j.Key(g.ID)
		label := g.FullName() + ": " + j.Name
		var id int64
		err := tx.QueryRowContext(ctx, `INSERT INTO jobs (host_id, key, type, source, schedule, timezone, command, description,
			grace_seconds, first_seen_at, checked_until, suspended, team_id)
			VALUES (?, ?, ?, ?, ?, 'UTC', '', ?, ?, ?, ?, ?, ?)
			ON CONFLICT (host_id, key) DO UPDATE SET source = excluded.source, description = excluded.description,
				suspended = excluded.suspended, team_id = excluded.team_id,
				checked_until = CASE WHEN jobs.removed_at IS NOT NULL OR (jobs.suspended = 1 AND excluded.suspended = 0)
					THEN excluded.checked_until ELSE jobs.checked_until END,
				removed_at = NULL
			RETURNING id`,
			hostID, key, JobGitHub, j.Path, j.Cron, label, GitHubGraceSeconds, now, now, b2i(j.Disabled), g.TeamID).Scan(&id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO github_workflows (job_id, repo_id, workflow_id, path, html_url) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (job_id) DO UPDATE SET path = excluded.path, html_url = excluded.html_url`,
			id, g.ID, j.WorkflowID, j.Path, j.HTMLURL); err != nil {
			return err
		}
		keep = append(keep, id)
	}
	q := `UPDATE jobs SET removed_at = ? WHERE removed_at IS NULL AND id IN (SELECT job_id FROM github_workflows WHERE repo_id = ?)`
	args := []any{now, g.ID}
	if len(keep) > 0 {
		q += ` AND id NOT IN (?` + strings.Repeat(",?", len(keep)-1) + `)`
		args = append(args, keep...)
	}
	if _, err := tx.ExecContext(ctx, q, args...); err != nil {
		return err
	}
	after, err := snapshotJobs(ctx, tx, `id IN (SELECT job_id FROM github_workflows WHERE repo_id = ?)`, g.ID)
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

// GitHubWorkflow says where a job of a workflow comes from.
type GitHubWorkflow struct {
	JobID      int64
	RepoID     int64
	WorkflowID int64
	Path       string
	HTMLURL    string
}

// GitHubWorkflowOf returns where a job of a workflow comes from.
func (s *Store) GitHubWorkflowOf(ctx context.Context, jobID int64) (*GitHubWorkflow, error) {
	var w GitHubWorkflow
	err := s.DB.QueryRowContext(ctx, `SELECT job_id, repo_id, workflow_id, path, html_url FROM github_workflows WHERE job_id = ?`, jobID).
		Scan(&w.JobID, &w.RepoID, &w.WorkflowID, &w.Path, &w.HTMLURL)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &w, err
}

// GitHubSeen maps each workflow's job to the last successful poll of its
// repository: the missed run check never looks past it, since the runs
// up to then are stored.
func (s *Store) GitHubSeen(ctx context.Context) (map[int64]time.Time, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT w.job_id, g.last_success_at FROM github_workflows w JOIN github_repos g ON g.id = w.repo_id
		WHERE g.last_success_at IS NOT NULL`)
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

// SetRunExternalURL links a run to its page elsewhere (a workflow run on
// GitHub).
func (s *Store) SetRunExternalURL(ctx context.Context, runID int64, url string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE runs SET external_url = ? WHERE id = ?`, url, runID)
	return err
}
