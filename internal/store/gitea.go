package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Gitea and Forgejo Actions: the scheduled workflows of repositories on a
// Gitea or a Forgejo are jobs of type JobGitea on a single virtual host of
// kind 'gitea'.
const (
	JobGitea    = "gitea" // job type of a scheduled workflow
	SourceGitea = "gitea" // run source of a workflow run
	// GiteaGraceSeconds is the grace period a workflow's job starts
	// with: Gitea and Forgejo start scheduled runs when their own
	// scheduler ticks, and later still when the runners are busy.
	GiteaGraceSeconds = 1800
)

// The flavours of a repository's forge: the API is the same, the
// workflow folders and the names shown differ.
const (
	FlavourGitea   = "gitea"
	FlavourForgejo = "forgejo"
)

// IsGitea reports whether the job is a scheduled Gitea or Forgejo
// workflow.
func (j *Job) IsGitea() bool { return j.Type == JobGitea }

// GiteaRepo is a repository on a Gitea or a Forgejo whose scheduled
// workflows are monitored.
type GiteaRepo struct {
	ID int64
	// BaseURL is the Gitea or Forgejo the repository lives on
	// (https://codeberg.org), Flavour which of the two.
	BaseURL string
	Flavour string
	Owner   string
	Name    string
	// Token is the access token, sealed with the server's secret key
	// together with BaseURL; TokenHint is what may be shown of it.
	Token           []byte
	TokenHint       string
	IntervalSeconds int
	TeamID          int64
	// DefaultBranch is the branch whose workflows are read, WebURL the
	// repository's page, as the last poll found them.
	DefaultBranch string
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
	Failures  int
	CreatedAt time.Time
	// Jobs counts the repository's jobs (its crons) still present.
	Jobs int
}

// FullName is owner/name.
func (g *GiteaRepo) FullName() string { return g.Owner + "/" + g.Name }

// Label is the repository as people know it: its forge's host (and path,
// for one served under a path), then owner/name.
func (g *GiteaRepo) Label() string {
	host := strings.TrimPrefix(strings.TrimPrefix(g.BaseURL, "https://"), "http://")
	return host + "/" + g.FullName()
}

const giteaRepoCols = `g.id, g.base_url, g.flavour, g.owner, g.name, g.token, g.token_hint, g.interval_seconds, g.team_id,
	g.default_branch, g.web_url, g.last_poll_at, g.last_success_at, g.last_error, g.last_warning, g.last_duration_ms,
	g.next_poll_at, g.failures, g.created_at,
	(SELECT COUNT(*) FROM gitea_workflows w JOIN jobs j ON j.id = w.job_id WHERE w.repo_id = g.id AND j.removed_at IS NULL)`

func scanGiteaRepo(sc interface{ Scan(...any) error }) (*GiteaRepo, error) {
	var g GiteaRepo
	var polled, success, dur, next sql.NullInt64
	var created int64
	if err := sc.Scan(&g.ID, &g.BaseURL, &g.Flavour, &g.Owner, &g.Name, &g.Token, &g.TokenHint, &g.IntervalSeconds, &g.TeamID,
		&g.DefaultBranch, &g.WebURL, &polled, &success, &g.LastError, &g.LastWarning, &dur, &next, &g.Failures, &created, &g.Jobs); err != nil {
		return nil, err
	}
	g.LastPollAt, g.LastSuccessAt, g.LastDurationMs, g.NextPollAt = timePtr(polled), timePtr(success), int64Ptr(dur), timePtr(next)
	g.CreatedAt = time.Unix(created, 0).UTC()
	return &g, nil
}

// GiteaHostID returns the id of the virtual host the workflows' jobs
// belong to.
func (s *Store) GiteaHostID(ctx context.Context) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM hosts WHERE kind = 'gitea' ORDER BY id LIMIT 1`).Scan(&id)
	return id, err
}

func uniqueRepo(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return ErrRepoExists
	}
	return err
}

// CreateGiteaRepo adds a repository.
func (s *Store) CreateGiteaRepo(ctx context.Context, g *GiteaRepo) (*GiteaRepo, error) {
	team := g.TeamID
	if team == 0 {
		team = DefaultTeamID
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO gitea_repos (base_url, flavour, owner, name, token, token_hint, interval_seconds, team_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, g.BaseURL, g.Flavour, g.Owner, g.Name, g.Token, g.TokenHint, g.IntervalSeconds, team, unix(time.Now()))
	if err != nil {
		return nil, uniqueRepo(err)
	}
	id, _ := res.LastInsertId()
	return s.GiteaRepoByID(ctx, id)
}

// GiteaRepoByID returns one repository.
func (s *Store) GiteaRepoByID(ctx context.Context, id int64) (*GiteaRepo, error) {
	g, err := scanGiteaRepo(s.DB.QueryRowContext(ctx, `SELECT `+giteaRepoCols+` FROM gitea_repos g WHERE g.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return g, err
}

// GiteaRepos lists the repositories by owner, name and forge.
func (s *Store) GiteaRepos(ctx context.Context) ([]GiteaRepo, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+giteaRepoCols+` FROM gitea_repos g ORDER BY g.owner, g.name, g.base_url, g.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GiteaRepo{}
	for rows.Next() {
		g, err := scanGiteaRepo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *g)
	}
	return out, rows.Err()
}

// CountGiteaRepos counts the repositories.
func (s *Store) CountGiteaRepos(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gitea_repos`).Scan(&n)
	return n, err
}

// UpdateGiteaRepo saves a repository's address, flavour, owner, name,
// token, interval and team. Its jobs move to its team with it. A new
// address, flavour, repository or token makes the next poll due at once.
func (s *Store) UpdateGiteaRepo(ctx context.Context, g *GiteaRepo) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	changed := `base_url != ? OR flavour != ? OR owner != ? OR name != ? OR token != ?`
	res, err := tx.ExecContext(ctx, `UPDATE gitea_repos SET
		next_poll_at = CASE WHEN `+changed+` THEN NULL ELSE next_poll_at END,
		failures = CASE WHEN `+changed+` THEN 0 ELSE failures END,
		base_url = ?, flavour = ?, owner = ?, name = ?, token = ?, token_hint = ?, interval_seconds = ?, team_id = ?
		WHERE id = ? AND EXISTS (SELECT 1 FROM teams WHERE id = ?)`,
		g.BaseURL, g.Flavour, g.Owner, g.Name, g.Token, g.BaseURL, g.Flavour, g.Owner, g.Name, g.Token,
		g.BaseURL, g.Flavour, g.Owner, g.Name, g.Token, g.TokenHint, g.IntervalSeconds, g.TeamID, g.ID, g.TeamID)
	if err != nil {
		return uniqueRepo(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE jobs SET team_id = ? WHERE id IN (SELECT job_id FROM gitea_workflows WHERE repo_id = ?)`, g.TeamID, g.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteGiteaRepo deletes a repository with its jobs, their runs and
// alerts.
func (s *Store) DeleteGiteaRepo(ctx context.Context, id int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM jobs WHERE id IN (SELECT job_id FROM gitea_workflows WHERE repo_id = ?)`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM gitea_repos WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// GiteaPoll is the outcome of a poll of a repository.
type GiteaPoll struct {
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
	// DefaultBranch and WebURL: what the poll found ("": unchanged).
	DefaultBranch string
	WebURL        string
}

// RecordGiteaPoll stores the outcome of a poll.
func (s *Store) RecordGiteaPoll(ctx context.Context, id int64, p GiteaPoll) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE gitea_repos SET last_poll_at = ?, last_duration_ms = ?, last_error = ?,
		last_warning = CASE WHEN ? = '' THEN ? ELSE last_warning END,
		last_success_at = CASE WHEN ? = '' THEN ? ELSE last_success_at END,
		default_branch = CASE WHEN ? != '' THEN ? ELSE default_branch END,
		web_url = CASE WHEN ? != '' THEN ? ELSE web_url END,
		next_poll_at = ?, failures = ?
		WHERE id = ?`,
		unix(p.At), p.Took.Milliseconds(), p.Err, p.Err, p.Warning, p.Err, unix(p.At), p.DefaultBranch, p.DefaultBranch,
		p.WebURL, p.WebURL, unix(p.Next), p.Failures, id)
	return err
}

// GiteaJob is one cron of a scheduled workflow, as a poll found it.
type GiteaJob struct {
	// File is the workflow's file name (what its runs name it by), Path
	// the file in the repository, Name the workflow's name.
	File    string
	Path    string
	Name    string
	HTMLURL string
	Cron    string
	// Timezone is the zone the cron is read in (an IANA name, UTC
	// unless the entry gives one).
	Timezone string
	// Disabled: Actions are turned off for the repository; no run is
	// expected.
	Disabled bool
}

// Key is the job's key: the repository, the workflow file and the cron
// (with its zone when it is not UTC).
func (j GiteaJob) Key(repoID int64) string {
	k := fmt.Sprintf("gt:%d:%s:%s", repoID, j.File, j.Cron)
	if j.Timezone != "" && j.Timezone != "UTC" {
		k += "@" + j.Timezone
	}
	return k
}

// SyncGiteaJobs upserts the jobs of a repository's scheduled workflows,
// in the repository's team, and marks the repository's other jobs as
// removed. A new job starts with GiteaGraceSeconds of grace; a job that
// comes back, or is turned on again, is checked from now on.
func (s *Store) SyncGiteaJobs(ctx context.Context, repoID int64, jobs []GiteaJob) error {
	hostID, err := s.GiteaHostID(ctx)
	if err != nil {
		return fmt.Errorf("gitea host: %w", err)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Read here: the repository may have been renamed or moved to
	// another team while it was polled.
	g := GiteaRepo{ID: repoID}
	err = tx.QueryRowContext(ctx, `SELECT owner, name, team_id FROM gitea_repos WHERE id = ?`, repoID).Scan(&g.Owner, &g.Name, &g.TeamID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	scope := `id IN (SELECT job_id FROM gitea_workflows WHERE repo_id = ?)`
	before, err := snapshotJobs(ctx, tx, scope, g.ID)
	if err != nil {
		return err
	}
	keep := []any{}
	for _, j := range jobs {
		zone := j.Timezone
		if zone == "" {
			zone = "UTC"
		}
		label := g.FullName() + ": " + j.Name
		var id int64
		err := tx.QueryRowContext(ctx, `INSERT INTO jobs (host_id, key, type, source, schedule, timezone, command, description,
			grace_seconds, first_seen_at, checked_until, suspended, team_id)
			VALUES (?, ?, ?, ?, ?, ?, '', ?, ?, ?, ?, ?, ?)
			ON CONFLICT (host_id, key) DO UPDATE SET source = excluded.source, description = excluded.description,
				suspended = excluded.suspended, team_id = excluded.team_id,
				checked_until = CASE WHEN jobs.removed_at IS NOT NULL OR (jobs.suspended = 1 AND excluded.suspended = 0)
					THEN excluded.checked_until ELSE jobs.checked_until END,
				removed_at = NULL
			RETURNING id`,
			hostID, j.Key(g.ID), JobGitea, j.Path, j.Cron, zone, label, GiteaGraceSeconds, now, now, b2i(j.Disabled), g.TeamID).Scan(&id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO gitea_workflows (job_id, repo_id, path, html_url) VALUES (?, ?, ?, ?)
			ON CONFLICT (job_id) DO UPDATE SET path = excluded.path, html_url = excluded.html_url`,
			id, g.ID, j.Path, j.HTMLURL); err != nil {
			return err
		}
		keep = append(keep, id)
	}
	q := `UPDATE jobs SET removed_at = ? WHERE removed_at IS NULL AND ` + scope
	args := []any{now, g.ID}
	if len(keep) > 0 {
		q += ` AND id NOT IN (?` + strings.Repeat(",?", len(keep)-1) + `)`
		args = append(args, keep...)
	}
	if _, err := tx.ExecContext(ctx, q, args...); err != nil {
		return err
	}
	after, err := snapshotJobs(ctx, tx, scope, g.ID)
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

// GiteaWorkflow says where a job of a workflow comes from.
type GiteaWorkflow struct {
	JobID   int64
	RepoID  int64
	Path    string
	HTMLURL string
}

// GiteaWorkflowOf returns where a job of a workflow comes from.
func (s *Store) GiteaWorkflowOf(ctx context.Context, jobID int64) (*GiteaWorkflow, error) {
	var w GiteaWorkflow
	err := s.DB.QueryRowContext(ctx, `SELECT job_id, repo_id, path, html_url FROM gitea_workflows WHERE job_id = ?`, jobID).
		Scan(&w.JobID, &w.RepoID, &w.Path, &w.HTMLURL)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &w, err
}

// GiteaSeen maps each workflow's job to the last successful poll of its
// repository: the missed run check never looks past it, since the runs up
// to then are stored.
func (s *Store) GiteaSeen(ctx context.Context) (map[int64]time.Time, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT w.job_id, g.last_success_at FROM gitea_workflows w JOIN gitea_repos g ON g.id = w.repo_id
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
