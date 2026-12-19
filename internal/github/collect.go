package github

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/cronexpr"
	"github.com/achedon12/croncrow/internal/store"
)

// Limits of a poll.
const (
	// MaxWorkflows bounds the workflows read of a repository.
	MaxWorkflows = 300
	// MaxJobs bounds the jobs (crons) of a repository.
	MaxJobs = 100
	// RunsPerPage and MaxRunPages bound the scheduled runs read: the
	// first page, and more only to catch up after polls were missed.
	RunsPerPage = 100
	MaxRunPages = 5
	// maxListBody bounds a list answer.
	maxListBody = 4 << 20
	// maxRepoBody bounds the repository's answer.
	maxRepoBody = 1 << 20
	// workflowsPerPage is the page size of the workflow list.
	workflowsPerPage = 100
)

// Run is a scheduled run of a workflow, for the job of one of its crons.
type Run struct {
	JobKey string
	// ID is GitHub's run id.
	ID        int64
	StartedAt time.Time
	EndedAt   *time.Time
	// ExitCode: 0 for a run that succeeded, 1 for one that failed, nil
	// while it runs or when its outcome means neither.
	ExitCode *int
	URL      string
}

// Result is what a poll read.
type Result struct {
	DefaultBranch string
	Jobs          []store.GitHubJob
	Runs          []Run
	// Warnings: what could not be read (invalid crons, unreadable files).
	Warnings []string
}

// Outcome maps a workflow run's status and conclusion: whether it ended,
// and its exit code. Success, neutral and skipped (the workflow decided
// there was nothing to do) succeed; failure, timed_out and startup_failure
// fail; cancelled, stale and action_required end without an outcome.
func Outcome(status, conclusion string) (ended bool, exit *int) {
	if status != "completed" {
		return false, nil
	}
	code := func(c int) *int { return &c }
	switch conclusion {
	case "success", "neutral", "skipped":
		return true, code(0)
	case "failure", "timed_out", "startup_failure":
		return true, code(1)
	}
	return true, nil
}

// cronOf returns the index of the cron whose latest slot at or before t is
// the latest: the one that most likely triggered a run created at t
// (GitHub starts scheduled runs late, never early). Run payloads do not
// say which cron triggered them.
func cronOf(scheds []*cronexpr.Schedule, t time.Time) int {
	if len(scheds) == 1 {
		return 0
	}
	t = t.UTC()
	best, bestAt := 0, time.Time{}
	for i, s := range scheds {
		for _, window := range []time.Duration{2 * time.Hour, 8 * 24 * time.Hour, 366 * 24 * time.Hour} {
			slots := s.Between(t.Add(-window), t, 5000)
			if len(slots) > 0 {
				if at := slots[len(slots)-1]; at.After(bestAt) {
					best, bestAt = i, at
				}
				break
			}
		}
	}
	return best
}

type apiRepo struct {
	DefaultBranch string `json:"default_branch"`
	Archived      bool   `json:"archived"`
}

type apiWorkflow struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	State   string `json:"state"`
	HTMLURL string `json:"html_url"`
}

type apiRun struct {
	ID           int64      `json:"id"`
	WorkflowID   int64      `json:"workflow_id"`
	Event        string     `json:"event"`
	Status       string     `json:"status"`
	Conclusion   string     `json:"conclusion"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	RunStartedAt *time.Time `json:"run_started_at"`
	RunAttempt   int        `json:"run_attempt"`
	HTMLURL      string     `json:"html_url"`
}

// repoPath is the API path of a repository.
func repoPath(owner, name string, rest ...string) []string {
	return append([]string{"repos", owner, name}, rest...)
}

// CheckRepo reads the repository: it exists and the token sees it. It
// returns its default branch.
func CheckRepo(ctx context.Context, s *Session, owner, name string) (string, error) {
	var r apiRepo
	if err := s.getJSON(ctx, repoPath(owner, name), nil, maxRepoBody, &r); err != nil {
		return "", err
	}
	if r.DefaultBranch == "" {
		return "", fmt.Errorf("the repository has no default branch")
	}
	return r.DefaultBranch, nil
}

// workflows lists the repository's workflows, up to MaxWorkflows.
func workflows(ctx context.Context, s *Session, owner, name string, perPage int) ([]apiWorkflow, bool, error) {
	var out []apiWorkflow
	for page := 1; len(out) < MaxWorkflows; page++ {
		var list struct {
			TotalCount int           `json:"total_count"`
			Workflows  []apiWorkflow `json:"workflows"`
		}
		q := url.Values{"per_page": {strconv.Itoa(perPage)}, "page": {strconv.Itoa(page)}}
		if err := s.getJSON(ctx, repoPath(owner, name, "actions", "workflows"), q, maxListBody, &list); err != nil {
			return nil, false, err
		}
		out = append(out, list.Workflows...)
		if len(list.Workflows) < perPage || len(out) >= list.TotalCount {
			return out, false, nil
		}
	}
	return out[:MaxWorkflows], true, nil
}

// workflowFile reads a workflow file on a branch.
func workflowFile(ctx context.Context, s *Session, owner, name, path, ref string) ([]byte, error) {
	segs := repoPath(owner, name, "contents")
	segs = append(segs, strings.Split(path, "/")...)
	return s.get(ctx, segs, url.Values{"ref": {ref}}, mediaRaw, MaxWorkflowFile)
}

// CheckAccess checks what a poll needs, with few requests: the
// repository, its workflows (Actions: read) and one workflow file
// (Contents: read).
func CheckAccess(ctx context.Context, s *Session, owner, name string) error {
	branch, err := CheckRepo(ctx, s, owner, name)
	if err != nil {
		return err
	}
	list, _, err := workflows(ctx, s, owner, name, 1)
	if err != nil {
		return fmt.Errorf("the workflows cannot be listed: %w", err)
	}
	for _, w := range list {
		if strings.HasPrefix(w.Path, ".github/workflows/") {
			if _, err := workflowFile(ctx, s, owner, name, w.Path, branch); err != nil && !IsNotFound(err) {
				return fmt.Errorf("the workflow files cannot be read: %w", err)
			}
		}
	}
	return nil
}

// Collect reads a repository: its scheduled workflows and their crons,
// and their scheduled runs. since is the last successful poll (nil: the
// first): when it is far behind, more pages of runs are read to catch up.
func Collect(ctx context.Context, s *Session, g *store.GitHubRepo, since *time.Time) (*Result, error) {
	res := &Result{}
	branch, err := CheckRepo(ctx, s, g.Owner, g.Name)
	if err != nil {
		return nil, err
	}
	res.DefaultBranch = branch
	list, truncated, err := workflows(ctx, s, g.Owner, g.Name, workflowsPerPage)
	if err != nil {
		return nil, fmt.Errorf("the workflows cannot be listed: %w", err)
	}
	if truncated {
		res.Warnings = append(res.Warnings, fmt.Sprintf("only the first %d workflows are read", MaxWorkflows))
	}
	scheds := map[int64][]*cronexpr.Schedule{}
	keys := map[int64][]string{}
	for _, w := range list {
		// Dynamic workflows (code scanning, Dependabot…) have no file
		// of their own, and deleted ones no longer run.
		if w.State == "deleted" || !strings.HasPrefix(w.Path, ".github/workflows/") {
			continue
		}
		file, err := workflowFile(ctx, s, g.Owner, g.Name, w.Path, branch)
		if IsNotFound(err) {
			continue // not on the default branch: GitHub only schedules from there
		}
		if err != nil {
			var rl *RateLimitError
			if errors.As(err, &rl) {
				return nil, err
			}
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: %v", w.Path, err))
			continue
		}
		crons, invalid, err := Schedules(file)
		if err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: %v", w.Path, err))
			continue
		}
		for _, c := range invalid {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: invalid cron %q", w.Path, c))
		}
		for _, c := range crons {
			if len(res.Jobs) == MaxJobs {
				res.Warnings = append(res.Warnings, fmt.Sprintf("only the first %d crons are monitored", MaxJobs))
				break
			}
			j := store.GitHubJob{WorkflowID: w.ID, Name: cut(w.Name, 200), Path: cut(w.Path, 300), HTMLURL: webLink(w.HTMLURL), Cron: c, Disabled: w.State != "active"}
			if j.Name == "" {
				j.Name = j.Path
			}
			res.Jobs = append(res.Jobs, j)
			scheds[w.ID] = append(scheds[w.ID], cronexpr.MustParse(c))
			keys[w.ID] = append(keys[w.ID], j.Key(g.ID))
		}
	}
	if len(res.Jobs) == 0 {
		return res, nil
	}
	runs, err := scheduledRuns(ctx, s, g, since)
	if err != nil {
		return nil, fmt.Errorf("the runs cannot be listed: %w", err)
	}
	for _, r := range runs {
		ss, ok := scheds[r.WorkflowID]
		if !ok || r.Event != "schedule" || r.ID <= 0 {
			continue
		}
		run := Run{JobKey: keys[r.WorkflowID][cronOf(ss, r.CreatedAt)], ID: r.ID, URL: webLink(r.HTMLURL), StartedAt: r.CreatedAt.UTC()}
		// A re-run starts again later: the first attempt's creation
		// is what matches the schedule.
		if r.RunStartedAt != nil && r.RunAttempt <= 1 && !r.RunStartedAt.Before(r.CreatedAt) {
			run.StartedAt = r.RunStartedAt.UTC()
		}
		ended, exit := Outcome(r.Status, r.Conclusion)
		if ended {
			end := r.UpdatedAt.UTC()
			if end.Before(run.StartedAt) {
				end = run.StartedAt
			}
			run.EndedAt, run.ExitCode = &end, exit
		}
		res.Runs = append(res.Runs, run)
	}
	// Oldest first, as an agent would have sent them.
	sort.SliceStable(res.Runs, func(a, b int) bool { return res.Runs[a].StartedAt.Before(res.Runs[b].StartedAt) })
	return res, nil
}

// scheduledRuns lists the repository's scheduled runs, newest first: one
// page, more while the pages are full and reach back no further than
// since (up to MaxRunPages).
func scheduledRuns(ctx context.Context, s *Session, g *store.GitHubRepo, since *time.Time) ([]apiRun, error) {
	var out []apiRun
	for page := 1; page <= MaxRunPages; page++ {
		var list struct {
			Runs []apiRun `json:"workflow_runs"`
		}
		q := url.Values{"event": {"schedule"}, "per_page": {strconv.Itoa(RunsPerPage)}, "page": {strconv.Itoa(page)}}
		if err := s.getJSON(ctx, repoPath(g.Owner, g.Name, "actions", "runs"), q, maxListBody, &list); err != nil {
			return nil, err
		}
		out = append(out, list.Runs...)
		if since == nil || len(list.Runs) < RunsPerPage {
			break
		}
		if oldest := list.Runs[len(list.Runs)-1].CreatedAt; oldest.Before(since.Add(-time.Hour)) {
			break
		}
	}
	return out, nil
}

// webLink keeps a link of GitHub's answer only when it is a plain https
// (or loopback http) URL, so the interface can link to it safely.
func webLink(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || len(s) > 500 {
		return ""
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !isLoopback(u.Hostname())) {
		return ""
	}
	return u.String()
}
