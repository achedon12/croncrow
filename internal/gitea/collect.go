package gitea

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/cronexpr"
	"github.com/achedon12/croncrow/internal/github"
	"github.com/achedon12/croncrow/internal/store"
)

// Limits of a poll.
const (
	// MaxWorkflows bounds the workflow files read of a repository.
	MaxWorkflows = 100
	// MaxJobs bounds the jobs (crons) of a repository.
	MaxJobs = 100
	// RunsPerPage and MaxRunPages bound the scheduled runs read: the
	// first page, and more only to catch up after polls were missed.
	// 50 is what Gitea and Forgejo serve at most by default.
	RunsPerPage = 50
	MaxRunPages = 5
	// maxListBody bounds a list answer.
	maxListBody = 4 << 20
	// maxRepoBody bounds the repository's answer.
	maxRepoBody = 1 << 20
	// maxFileBody bounds a workflow file's answer: the file in base64,
	// and the fields around it.
	maxFileBody = github.MaxWorkflowFile*4/3 + 64<<10
	// maxCronLength bounds one cron expression.
	maxCronLength = 100
)

// ErrRunsUnsupported: the forge has no API to list a repository's
// Actions runs (it came with Gitea 1.24 and Forgejo 9.0).
var ErrRunsUnsupported = errors.New("this Gitea or Forgejo cannot list Actions runs (404): Croncrow needs Gitea 1.24 or later, or Forgejo 9.0 or later, and Actions turned on for the repository")

// WorkflowDirs are the folders the forge reads workflows from, in its
// order: it uses the first that exists, even when it holds none.
func WorkflowDirs(flavour string) []string {
	if flavour == store.FlavourForgejo {
		return []string{".forgejo/workflows", ".gitea/workflows", ".github/workflows"}
	}
	return []string{".gitea/workflows", ".github/workflows"}
}

// ValidFlavour reports whether f is a known flavour.
func ValidFlavour(f string) bool { return f == store.FlavourGitea || f == store.FlavourForgejo }

// segment is an owner or a repository name as Gitea and Forgejo allow
// them: letters, digits, '-', '_' and '.', not starting with a dot.
var segment = regexp.MustCompile(`^[A-Za-z0-9_\-][A-Za-z0-9_.\-]{0,99}$`)

// ValidOwner and ValidName check an owner and a repository's name.
func ValidOwner(s string) bool { return segment.MatchString(s) && !strings.Contains(s, "..") }

// ValidName checks a repository's name (see ValidOwner).
func ValidName(s string) bool {
	return segment.MatchString(s) && !strings.Contains(s, "..") && !strings.HasSuffix(strings.ToLower(s), ".git")
}

// Run is a scheduled run of a workflow, for the job of one of its crons.
type Run struct {
	JobKey string
	// ID is the forge's run id.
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
	// WebURL is the repository's page.
	WebURL string
	Jobs   []store.GiteaJob
	Runs   []Run
	// Warnings: what could not be read (invalid crons, unreadable files).
	Warnings []string
}

// Outcome maps a run's status and conclusion: whether it ended, and its
// exit code. Gitea answers like GitHub (a status, and a conclusion once
// completed); Forgejo gives one status: success and skipped succeed,
// failure fails, cancelled ends without an outcome, the others (waiting,
// running, blocked, unknown) have not ended.
func Outcome(status, conclusion string) (ended bool, exit *int) {
	if status == "completed" || conclusion != "" {
		return github.Outcome("completed", conclusion)
	}
	code := func(c int) *int { return &c }
	switch status {
	case "success", "skipped":
		return true, code(0)
	case "failure":
		return true, code(1)
	case "cancelled":
		return true, nil
	}
	return false, nil
}

// ValidCron reports whether expr is a cron the forge runs and Croncrow can
// expect runs of: five fields, or an @-macro other than @reboot and
// @every (whose slots depend on when the forge last restarted).
func ValidCron(expr string) bool {
	if expr == "" || len(expr) > maxCronLength {
		return false
	}
	if !strings.HasPrefix(expr, "@") && len(strings.Fields(expr)) != 5 {
		return false
	}
	s, err := cronexpr.Parse(expr)
	return err == nil && !s.IsReboot() && s.Every() == 0
}

// readEntry reads a schedule entry: its cron and the zone it runs in (a
// TZ= or CRON_TZ= prefix, overridden on Forgejo by the entry's timezone
// key; UTC otherwise). problem says what is wrong ("": nothing).
func readEntry(e github.ScheduleEntry, flavour string) (cron, zone string, loc *time.Location, problem string) {
	cron, zone = e.Cron, "UTC"
	head, rest, _ := strings.Cut(cron, " ")
	for _, p := range []string{"TZ=", "CRON_TZ="} {
		if z, ok := strings.CutPrefix(head, p); ok {
			cron, zone = rest, z
		}
	}
	if flavour == store.FlavourForgejo && e.Timezone != "" {
		zone = e.Timezone
	}
	if !ValidCron(cron) {
		return "", "", nil, fmt.Sprintf("invalid cron %q", cut(e.Cron, maxCronLength))
	}
	loc, err := time.LoadLocation(zone)
	if err != nil || zone == "Local" || len(zone) > 64 {
		return "", "", nil, fmt.Sprintf("unknown time zone %q", cut(zone, 64))
	}
	return cron, zone, loc, ""
}

type apiRepo struct {
	DefaultBranch string `json:"default_branch"`
	HTMLURL       string `json:"html_url"`
	Empty         bool   `json:"empty"`
	// HasActions is nil on forges too old to say.
	HasActions *bool `json:"has_actions"`
}

type apiEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Type    string `json:"type"`
	Size    int64  `json:"size"`
	HTMLURL string `json:"html_url"`
}

type apiFile struct {
	Type     string `json:"type"`
	Size     int64  `json:"size"`
	Encoding string `json:"encoding"`
	Content  string `json:"content"`
}

// apiTime is a time of the API: empty, null, unreadable and the zero
// times both forges write for "not yet" (year 1 or 1970) read as zero.
type apiTime struct{ time.Time }

func (t *apiTime) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) != nil || s == "" {
		return nil
	}
	if v, err := time.Parse(time.RFC3339, s); err == nil && v.Year() > 1970 {
		t.Time = v.UTC()
	}
	return nil
}

// apiRun is a run as Gitea (path, event, status and conclusion, *_at)
// or Forgejo (workflow_id, trigger_event, a single status, created…)
// write it.
type apiRun struct {
	ID         int64   `json:"id"`
	Status     string  `json:"status"`
	Conclusion string  `json:"conclusion"`
	Event      string  `json:"event"`
	HTMLURL    string  `json:"html_url"`
	Path       string  `json:"path"`
	CreatedAt  apiTime `json:"created_at"`
	StartedAt  apiTime `json:"started_at"`
	EndedAt    apiTime `json:"completed_at"`
	UpdatedAt  apiTime `json:"updated_at"`
	RunAttempt int     `json:"run_attempt"`

	WorkflowID   string  `json:"workflow_id"`
	TriggerEvent string  `json:"trigger_event"`
	Created      apiTime `json:"created"`
	Started      apiTime `json:"started"`
	Stopped      apiTime `json:"stopped"`
	Updated      apiTime `json:"updated"`
}

// file is the workflow file a run comes from.
func (r *apiRun) file() string {
	f := r.WorkflowID
	if f == "" {
		// Gitea: "nightly.yml@refs/heads/main".
		f, _, _ = strings.Cut(r.Path, "@")
	}
	return path.Base(f)
}

func (r *apiRun) scheduled() bool { return r.Event == "schedule" || r.TriggerEvent == "schedule" }

func first(ts ...apiTime) time.Time {
	for _, t := range ts {
		if !t.IsZero() {
			return t.Time
		}
	}
	return time.Time{}
}

func repoPath(owner, name string, rest ...string) []string {
	return append([]string{"repos", owner, name}, rest...)
}

// CheckRepo reads the repository: it exists and the token sees it.
func CheckRepo(ctx context.Context, s *Session, owner, name string) (*apiRepo, error) {
	var r apiRepo
	if err := s.getJSON(ctx, repoPath(owner, name), nil, maxRepoBody, &r); err != nil {
		return nil, err
	}
	if r.DefaultBranch == "" && !r.Empty {
		return nil, errors.New("the repository has no default branch")
	}
	return &r, nil
}

// workflowFiles lists the workflow files of the first workflow folder
// that exists on branch (its top level, as the contents API lists it),
// sorted by name, with the folder.
func workflowFiles(ctx context.Context, s *Session, owner, name, branch, flavour string) (string, []apiEntry, error) {
	for _, dir := range WorkflowDirs(flavour) {
		var list []apiEntry
		segs := append(repoPath(owner, name, "contents"), strings.Split(dir, "/")...)
		body, err := s.get(ctx, segs, url.Values{"ref": {branch}}, maxListBody)
		if IsNotFound(err) {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		if json.Unmarshal(body, &list) != nil {
			continue // a file, not a folder
		}
		var out []apiEntry
		for _, e := range list {
			if e.Type == "file" && (strings.HasSuffix(e.Name, ".yml") || strings.HasSuffix(e.Name, ".yaml")) && e.Name == path.Base(e.Name) {
				out = append(out, e)
			}
		}
		sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
		return dir, out, nil
	}
	return "", nil, nil
}

// workflowFile reads a workflow file on a branch.
func workflowFile(ctx context.Context, s *Session, owner, name, filePath, ref string) ([]byte, error) {
	segs := append(repoPath(owner, name, "contents"), strings.Split(filePath, "/")...)
	var f apiFile
	if err := s.getJSON(ctx, segs, url.Values{"ref": {ref}}, maxFileBody, &f); err != nil {
		return nil, err
	}
	if f.Size > github.MaxWorkflowFile {
		return nil, fmt.Errorf("the workflow file is larger than %d KiB", github.MaxWorkflowFile>>10)
	}
	if f.Type != "file" || f.Encoding != "base64" {
		return nil, errors.New("the forge did not send the file's content")
	}
	b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(f.Content), ""))
	if err != nil {
		return nil, errors.New("the file's content cannot be decoded")
	}
	return b, nil
}

// runsPage reads a page of the repository's scheduled runs, newest first.
func runsPage(ctx context.Context, s *Session, owner, name string, page, limit int) ([]apiRun, error) {
	var list struct {
		Runs []apiRun `json:"workflow_runs"`
	}
	q := url.Values{"event": {"schedule"}, "limit": {strconv.Itoa(limit)}, "page": {strconv.Itoa(page)}}
	if err := s.getJSON(ctx, repoPath(owner, name, "actions", "runs"), q, maxListBody, &list); err != nil {
		if IsNotFound(err) {
			return nil, ErrRunsUnsupported
		}
		return nil, err
	}
	return list.Runs, nil
}

// CheckAccess checks what a poll needs, with few requests: the
// repository, its workflow folder and its runs (read:repository).
func CheckAccess(ctx context.Context, s *Session, g *store.GiteaRepo) error {
	r, err := CheckRepo(ctx, s, g.Owner, g.Name)
	if err != nil {
		return err
	}
	if r.Empty {
		return nil
	}
	if _, _, err := workflowFiles(ctx, s, g.Owner, g.Name, r.DefaultBranch, g.Flavour); err != nil {
		return fmt.Errorf("the workflow files cannot be listed: %w", err)
	}
	if r.HasActions != nil && !*r.HasActions {
		return nil
	}
	if _, err := runsPage(ctx, s, g.Owner, g.Name, 1, 1); err != nil {
		return fmt.Errorf("the runs cannot be listed: %w", err)
	}
	return nil
}

// workflow is a workflow file's crons, with what matching its runs needs.
type workflow struct {
	keys   []string
	scheds []*cronexpr.Schedule
	locs   []*time.Location
}

// Collect reads a repository: its scheduled workflows and their crons,
// and their scheduled runs. since is the last successful poll (nil: the
// first): when it is far behind, more pages of runs are read to catch up.
func Collect(ctx context.Context, s *Session, g *store.GiteaRepo, since *time.Time) (*Result, error) {
	res := &Result{}
	repo, err := CheckRepo(ctx, s, g.Owner, g.Name)
	if err != nil {
		return nil, err
	}
	res.DefaultBranch, res.WebURL = repo.DefaultBranch, webLink(repo.HTMLURL)
	if repo.Empty {
		return res, nil
	}
	dir, files, err := workflowFiles(ctx, s, g.Owner, g.Name, repo.DefaultBranch, g.Flavour)
	if err != nil {
		return nil, fmt.Errorf("the workflow files cannot be listed: %w", err)
	}
	if len(files) > MaxWorkflows {
		files = files[:MaxWorkflows]
		res.Warnings = append(res.Warnings, fmt.Sprintf("only the first %d workflow files are read", MaxWorkflows))
	}
	disabled := repo.HasActions != nil && !*repo.HasActions
	byFile := map[string]*workflow{}
	full := false
	for _, f := range files {
		filePath := dir + "/" + f.Name
		file, err := workflowFile(ctx, s, g.Owner, g.Name, filePath, repo.DefaultBranch)
		if err != nil {
			var rl *RateLimitError
			if errors.As(err, &rl) {
				return nil, err
			}
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: %v", filePath, err))
			continue
		}
		wf, err := github.ParseWorkflow(file)
		if err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: %v", filePath, err))
			continue
		}
		name := cut(wf.Name, 200)
		if name == "" {
			name = f.Name
		}
		seen := map[string]bool{}
		for _, e := range wf.Entries {
			if e.NotCron != "" {
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s: %s", filePath, e.NotCron))
				continue
			}
			cron, zone, loc, problem := readEntry(e, g.Flavour)
			if problem != "" {
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s: %s", filePath, problem))
				continue
			}
			j := store.GiteaJob{File: f.Name, Path: filePath, Name: name, HTMLURL: webLink(f.HTMLURL), Cron: cron, Timezone: zone, Disabled: disabled}
			key := j.Key(g.ID)
			if seen[key] {
				continue
			}
			if len(seen) == github.MaxCronsPerWorkflow {
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s: %s (too many crons)", filePath, cron))
				continue
			}
			if len(res.Jobs) == MaxJobs {
				if !full {
					res.Warnings = append(res.Warnings, fmt.Sprintf("only the first %d crons are monitored", MaxJobs))
					full = true
				}
				break
			}
			seen[key] = true
			res.Jobs = append(res.Jobs, j)
			w := byFile[f.Name]
			if w == nil {
				w = &workflow{}
				byFile[f.Name] = w
			}
			w.keys, w.scheds, w.locs = append(w.keys, key), append(w.scheds, cronexpr.MustParse(cron)), append(w.locs, loc)
		}
	}
	if disabled && len(res.Jobs) > 0 {
		res.Warnings = append(res.Warnings, "Actions are turned off for this repository: no run is expected")
	}
	if len(res.Jobs) == 0 || disabled {
		return res, nil
	}
	runs, err := scheduledRuns(ctx, s, g, since)
	if err != nil {
		if errors.Is(err, ErrRunsUnsupported) {
			return nil, err
		}
		return nil, fmt.Errorf("the runs cannot be listed: %w", err)
	}
	for i := range runs {
		r := &runs[i]
		w := byFile[r.file()]
		if w == nil || !r.scheduled() || r.ID <= 0 {
			continue
		}
		created := first(r.CreatedAt, r.Created)
		if created.IsZero() {
			continue
		}
		run := Run{JobKey: w.keys[cronOf(w, created)], ID: r.ID, URL: webLink(r.HTMLURL), StartedAt: created}
		// A re-run starts again later: the first attempt's creation is
		// what matches the schedule.
		if started := first(r.StartedAt, r.Started); !started.IsZero() && r.RunAttempt <= 1 && !started.Before(created) {
			run.StartedAt = started
		}
		if ended, exit := Outcome(r.Status, r.Conclusion); ended {
			end := first(r.EndedAt, r.Stopped, r.UpdatedAt, r.Updated)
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

// cronOf returns the index of the cron whose latest slot at or before t
// is the latest: the one that most likely triggered a run created at t
// (the forges start scheduled runs late, never early, and runs do not
// say which cron triggered them).
func cronOf(w *workflow, t time.Time) int {
	if len(w.scheds) == 1 {
		return 0
	}
	best, bestAt := 0, time.Time{}
	for i, s := range w.scheds {
		for _, window := range []time.Duration{2 * time.Hour, 8 * 24 * time.Hour, 366 * 24 * time.Hour} {
			slots := s.Between(t.Add(-window).In(w.locs[i]), t.In(w.locs[i]), 5000)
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

// scheduledRuns lists the repository's scheduled runs, newest first: one
// page, more while the pages are full and reach back no further than
// since (up to MaxRunPages).
func scheduledRuns(ctx context.Context, s *Session, g *store.GiteaRepo, since *time.Time) ([]apiRun, error) {
	var out []apiRun
	for page := 1; page <= MaxRunPages; page++ {
		list, err := runsPage(ctx, s, g.Owner, g.Name, page, RunsPerPage)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
		if since == nil || len(list) < RunsPerPage {
			break
		}
		last := list[len(list)-1]
		if oldest := first(last.CreatedAt, last.Created); oldest.Before(since.Add(-time.Hour)) {
			break
		}
	}
	return out, nil
}

// webLink keeps a link of the forge's answer only when it is a plain
// https URL, so the interface can link to it safely.
func webLink(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(s) > 500 {
		return ""
	}
	return u.String()
}

// cut shortens s to at most n bytes, on a character boundary.
func cut(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}
