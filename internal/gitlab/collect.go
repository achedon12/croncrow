package gitlab

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/cronexpr"
	"github.com/achedon12/croncrow/internal/store"
)

// Limits of a poll.
const (
	// MaxSchedules bounds the pipeline schedules read of a project.
	MaxSchedules = 100
	// PipelinesPerPage and MaxPipelinePages bound the scheduled pipelines
	// read: the first page, and more only to catch up after polls were
	// missed.
	PipelinesPerPage = 100
	MaxPipelinePages = 5
	// maxListBody bounds a list answer.
	maxListBody = 4 << 20
	// maxProjectBody bounds the project's answer.
	maxProjectBody = 1 << 20
	// schedulesPerPage is the page size of the schedule list.
	schedulesPerPage = 100
	// maxCronLength bounds a schedule's cron.
	maxCronLength = 100
)

// projectPath is a project's full path: a namespace (a user or a group and
// its subgroups) then the project, each part as GitLab allows it.
var projectPath = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.\-]*(?:/[A-Za-z0-9_][A-Za-z0-9_.\-]*){1,20}$`)

// ValidPath reports whether s is a project's full path (group/project).
func ValidPath(s string) bool {
	return len(s) <= 255 && projectPath.MatchString(s) && !strings.Contains(s, "..") && !strings.HasSuffix(s, ".git")
}

// Run is a scheduled pipeline, for the job of its schedule.
type Run struct {
	JobKey string
	// ID is GitLab's pipeline id.
	ID        int64
	StartedAt time.Time
	EndedAt   *time.Time
	// ExitCode: 0 for a pipeline that succeeded, 1 for one that failed,
	// nil while it runs or when its outcome means neither.
	ExitCode *int
	URL      string
}

// Result is what a poll read.
type Result struct {
	// WebURL is the project's page.
	WebURL string
	Jobs   []store.GitLabJob
	Runs   []Run
	// Warnings: what could not be read (invalid crons, unknown zones).
	Warnings []string
}

// Outcome maps a pipeline's status: whether it ended, and its exit code.
// success and skipped (every job of the pipeline was skipped) succeed;
// failed fails; canceled ends without an outcome; the others (created,
// waiting_for_resource, preparing, pending, running, manual, scheduled)
// have not ended.
func Outcome(status string) (ended bool, exit *int) {
	code := func(c int) *int { return &c }
	switch status {
	case "success", "skipped":
		return true, code(0)
	case "failed":
		return true, code(1)
	case "canceled", "canceling":
		return true, nil
	}
	return false, nil
}

// ValidCron reports whether a schedule's cron is one Croncrow can expect
// runs of.
func ValidCron(expr string) bool {
	if expr == "" || len(expr) > maxCronLength {
		return false
	}
	s, err := cronexpr.Parse(expr)
	return err == nil && !s.IsReboot()
}

// normalRef is a schedule's or pipeline's ref without the refs/heads/ or
// refs/tags/ that GitLab may write.
func normalRef(ref string) string {
	return strings.TrimPrefix(strings.TrimPrefix(ref, "refs/heads/"), "refs/tags/")
}

type apiProject struct {
	ID                int64  `json:"id"`
	PathWithNamespace string `json:"path_with_namespace"`
	WebURL            string `json:"web_url"`
}

type apiSchedule struct {
	ID           int64  `json:"id"`
	Description  string `json:"description"`
	Ref          string `json:"ref"`
	Cron         string `json:"cron"`
	CronTimezone string `json:"cron_timezone"`
	Active       bool   `json:"active"`
}

type apiPipeline struct {
	ID        int64     `json:"id"`
	Ref       string    `json:"ref"`
	Status    string    `json:"status"`
	Source    string    `json:"source"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	WebURL    string    `json:"web_url"`
}

// project reads the project: it exists and the token sees it.
func project(ctx context.Context, s *Session, path string) (*apiProject, error) {
	var p apiProject
	if _, err := s.getJSON(ctx, []string{"projects", path}, nil, maxProjectBody, &p); err != nil {
		return nil, err
	}
	if p.ID <= 0 {
		return nil, fmt.Errorf("GitLab's answer has no project id")
	}
	return &p, nil
}

func projectID(p *apiProject) string { return strconv.FormatInt(p.ID, 10) }

// schedules lists the project's pipeline schedules, up to MaxSchedules.
func schedules(ctx context.Context, s *Session, p *apiProject, perPage int) ([]apiSchedule, bool, error) {
	var out []apiSchedule
	for n := 1; len(out) < MaxSchedules; n++ {
		var list []apiSchedule
		q := url.Values{"per_page": {strconv.Itoa(perPage)}, "page": {strconv.Itoa(n)}}
		next, err := s.getJSON(ctx, []string{"projects", projectID(p), "pipeline_schedules"}, q, maxListBody, &list)
		if err != nil {
			return nil, false, err
		}
		out = append(out, list...)
		if len(list) < perPage || next == "" {
			return out, false, nil
		}
	}
	return out[:MaxSchedules], true, nil
}

// CheckAccess checks what a poll needs, with few requests: the project,
// its pipeline schedules and its pipelines (read_api).
func CheckAccess(ctx context.Context, s *Session, path string) error {
	p, err := project(ctx, s, path)
	if err != nil {
		return err
	}
	if _, _, err := schedules(ctx, s, p, 1); err != nil {
		return fmt.Errorf("the pipeline schedules cannot be listed: %w", err)
	}
	var list []apiPipeline
	q := url.Values{"source": {"schedule"}, "per_page": {"1"}}
	if _, err := s.getJSON(ctx, []string{"projects", projectID(p), "pipelines"}, q, maxListBody, &list); err != nil {
		return fmt.Errorf("the pipelines cannot be listed: %w", err)
	}
	return nil
}

// schedule is a job a poll found, with what matching its pipelines needs.
type schedule struct {
	key   string
	ref   string
	sched *cronexpr.Schedule
	loc   *time.Location
}

// Collect reads a project: its pipeline schedules, and the pipelines they
// started. since is the last successful poll (nil: the first): when it is
// far behind, more pages of pipelines are read to catch up.
func Collect(ctx context.Context, s *Session, g *store.GitLabProject, since *time.Time) (*Result, error) {
	res := &Result{}
	p, err := project(ctx, s, g.Path)
	if err != nil {
		return nil, err
	}
	res.WebURL = webLink(p.WebURL)
	list, truncated, err := schedules(ctx, s, p, schedulesPerPage)
	if err != nil {
		return nil, fmt.Errorf("the pipeline schedules cannot be listed: %w", err)
	}
	if truncated {
		res.Warnings = append(res.Warnings, fmt.Sprintf("only the first %d pipeline schedules are read", MaxSchedules))
	}
	var known []schedule
	for _, sc := range list {
		if sc.ID <= 0 {
			continue
		}
		name := cut(strings.TrimSpace(sc.Description), 200)
		if name == "" {
			name = "#" + strconv.FormatInt(sc.ID, 10)
		}
		cron := strings.Join(strings.Fields(sc.Cron), " ")
		if !ValidCron(cron) {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: invalid cron %q", name, cut(sc.Cron, maxCronLength)))
			continue
		}
		zone := sc.CronTimezone
		if zone == "" {
			zone = "UTC"
		}
		loc, err := time.LoadLocation(zone)
		if err != nil || len(zone) > 64 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: unknown time zone %q", name, cut(zone, 64)))
			continue
		}
		j := store.GitLabJob{ScheduleID: sc.ID, Description: name, Ref: cut(normalRef(sc.Ref), 255), Cron: cron, Timezone: zone,
			Inactive: !sc.Active}
		if res.WebURL != "" {
			j.WebURL = res.WebURL + "/-/pipeline_schedules"
		}
		res.Jobs = append(res.Jobs, j)
		known = append(known, schedule{key: j.Key(g.ID), ref: j.Ref, sched: cronexpr.MustParse(cron), loc: loc})
	}
	if len(res.Jobs) == 0 {
		return res, nil
	}
	pipelines, err := scheduledPipelines(ctx, s, p, since)
	if err != nil {
		return nil, fmt.Errorf("the pipelines cannot be listed: %w", err)
	}
	for _, pl := range pipelines {
		if pl.ID <= 0 || (pl.Source != "" && pl.Source != "schedule") {
			continue
		}
		key := scheduleOf(known, normalRef(pl.Ref), pl.CreatedAt)
		if key == "" {
			continue
		}
		run := Run{JobKey: key, ID: pl.ID, URL: webLink(pl.WebURL), StartedAt: pl.CreatedAt.UTC()}
		if ended, exit := Outcome(pl.Status); ended {
			end := pl.UpdatedAt.UTC()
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

// scheduleOf returns the key of the schedule that most likely started a
// pipeline on ref created at t: the schedule of that ref whose latest
// slot at or before t is the latest (GitLab starts scheduled pipelines
// late, never early). Pipelines do not say which schedule started them.
// "" when no schedule runs on ref.
func scheduleOf(known []schedule, ref string, t time.Time) string {
	best, bestAt := "", time.Time{}
	for _, k := range known {
		if k.ref != ref {
			continue
		}
		if best == "" {
			best = k.key
		}
		for _, window := range []time.Duration{2 * time.Hour, 8 * 24 * time.Hour, 366 * 24 * time.Hour} {
			slots := k.sched.Between(t.Add(-window).In(k.loc), t.In(k.loc), 5000)
			if len(slots) > 0 {
				if at := slots[len(slots)-1]; at.After(bestAt) {
					best, bestAt = k.key, at
				}
				break
			}
		}
	}
	return best
}

// scheduledPipelines lists the project's scheduled pipelines, newest
// first: one page, more while the pages are full and reach back no
// further than since (up to MaxPipelinePages).
func scheduledPipelines(ctx context.Context, s *Session, p *apiProject, since *time.Time) ([]apiPipeline, error) {
	var out []apiPipeline
	for n := 1; n <= MaxPipelinePages; n++ {
		var list []apiPipeline
		q := url.Values{"source": {"schedule"}, "order_by": {"id"}, "sort": {"desc"},
			"per_page": {strconv.Itoa(PipelinesPerPage)}, "page": {strconv.Itoa(n)}}
		next, err := s.getJSON(ctx, []string{"projects", projectID(p), "pipelines"}, q, maxListBody, &list)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
		if since == nil || len(list) < PipelinesPerPage || next == "" {
			break
		}
		if oldest := list[len(list)-1].CreatedAt; oldest.Before(since.Add(-time.Hour)) {
			break
		}
	}
	return out, nil
}

// webLink keeps a link of GitLab's answer only when it is a plain https
// URL, so the interface can link to it safely.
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
