package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/hygiene"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// Crontab hygiene (docs/hygiene.md): the usual mistakes of the crontab
// lines the caller sees, computed from the stored inventory when read.

// Bounds of the hygiene checks.
const (
	// At most this many jobs of each checked type are looked at.
	maxHygieneJobs = 20000
	// At most this many findings in a response.
	maxHygieneItems = 2000
	// A scan is kept this long for the same scope.
	hygieneTTL = 30 * time.Second
	// Scans kept at once (one per scope).
	maxHygieneScans = 64
	// The runs of a job that make its median duration.
	hygieneMedianRuns = 20
)

// hygieneJob is a checked job as the findings show it.
type hygieneJob struct {
	JobID    int64  `json:"job_id"`
	JobLabel string `json:"job_label"`
	HostID   int64  `json:"host_id"`
	Hostname string `json:"hostname"`
	TeamID   int64  `json:"team_id"`
	Type     string `json:"type"`
	Source   string `json:"source"`
	Line     int    `json:"line"`
	User     string `json:"user"`
	Schedule string `json:"schedule"`
	Command  string `json:"command"`
	Tracked  bool   `json:"full_tracking"`
}

// hygieneItemDTO is a finding of a job, ignored or not.
type hygieneItemDTO struct {
	hygieneJob
	hygiene.Finding
	Ignored *store.HygieneIgnore `json:"ignored"`
}

// hygieneScan is what the checks found among the jobs of a scope, before
// the ignored checks are looked at.
type hygieneScan struct {
	at    time.Time
	items []hygieneItemDTO
	// jobs: how many jobs were checked; skipped: per check, how many of
	// them it could not run on; truncated: some jobs were left out.
	jobs      int
	skipped   map[string]int
	skippedBy map[int64][]string
	truncated bool
	// checked: the jobs looked at.
	checked map[int64]bool
}

// hygieneCache keeps the scans for a short while: they read every cron
// line and their durations.
type hygieneCache struct {
	mu    sync.Mutex
	scans map[string]*hygieneScan
}

func scopeKey(sc store.Scope) string {
	teams := sc.Teams()
	slices.Sort(teams)
	return fmt.Sprint(sc.Limited(), teams)
}

// hygieneScanOf returns the scan of a scope, from the cache when recent.
func (s *Server) hygieneScanOf(ctx context.Context, sc store.Scope) (*hygieneScan, error) {
	key := scopeKey(sc)
	now := time.Now()
	s.hygieneCache.mu.Lock()
	if scan := s.hygieneCache.scans[key]; scan != nil && now.Sub(scan.at) < hygieneTTL {
		s.hygieneCache.mu.Unlock()
		return scan, nil
	}
	s.hygieneCache.mu.Unlock()
	scan, err := s.scanHygiene(ctx, sc, now)
	if err != nil {
		return nil, err
	}
	s.hygieneCache.mu.Lock()
	if s.hygieneCache.scans == nil || len(s.hygieneCache.scans) >= maxHygieneScans {
		s.hygieneCache.scans = map[string]*hygieneScan{}
	}
	s.hygieneCache.scans[key] = scan
	s.hygieneCache.mu.Unlock()
	return scan, nil
}

// scanHygiene runs the checks on the cron and anacron jobs of a scope.
func (s *Server) scanHygiene(ctx context.Context, sc store.Scope, now time.Time) (*hygieneScan, error) {
	scan := &hygieneScan{at: now, items: []hygieneItemDTO{}, skipped: map[string]int{}, skippedBy: map[int64][]string{},
		checked: map[int64]bool{}}
	var jobs []store.Job
	for _, typ := range []string{protocol.JobCron, protocol.JobAnacron} {
		list, total, err := s.Store.JobsPage(ctx, store.JobFilter{Type: typ, Scope: sc, Limit: maxHygieneJobs})
		if err != nil {
			return nil, err
		}
		scan.truncated = scan.truncated || total > len(list)
		jobs = append(jobs, list...)
	}
	scan.jobs = len(jobs)
	var cronIDs []int64
	for i := range jobs {
		if jobs[i].Type == protocol.JobCron {
			cronIDs = append(cronIDs, jobs[i].ID)
		}
	}
	medians, err := s.Store.MedianDurations(ctx, cronIDs, hygieneMedianRuns)
	if err != nil {
		return nil, err
	}
	checked := make(map[int64]hygiene.Job, len(jobs))
	byHost := map[int64][]calendarJobDTO{}
	for i := range jobs {
		j := &jobs[i]
		hj := hygiene.Job{ID: j.ID, Type: j.Type, Source: j.Source, User: j.User, Schedule: j.Schedule, Command: j.Command,
			FullTracking: j.FullTracking, Env: j.CronEnv, Location: j.Zone()}
		if m, ok := medians[j.ID]; ok && m.Runs >= overlapMinRuns {
			hj.Median = m.Median
		}
		checked[j.ID] = hj
		scan.checked[j.ID] = true
		findings, skipped := hygiene.Check(hj, now)
		for _, f := range findings {
			scan.items = append(scan.items, hygieneItemDTO{hygieneJob: hygieneJobOf(j), Finding: f})
		}
		for _, c := range skipped {
			scan.skipped[c]++
		}
		if len(skipped) > 0 {
			scan.skippedBy[j.ID] = skipped
		}
		if cj, ok := sameMinuteRuns(j, now); ok {
			byHost[j.HostID] = append(byHost[j.HostID], cj)
		}
	}
	// Many jobs of a host starting in the same minute: the calendar's
	// collisions over the next day, with a higher bar.
	byID := make(map[int64]*store.Job, len(jobs))
	for i := range jobs {
		byID[jobs[i].ID] = &jobs[i]
	}
	hosts := make([]int64, 0, len(byHost))
	for h := range byHost {
		hosts = append(hosts, h)
	}
	slices.Sort(hosts)
	for _, h := range hosts {
		best := map[int64]collisionDTO{}
		for _, c := range collisions(byHost[h]) {
			if len(c.Jobs) < hygiene.SameMinuteMin {
				continue
			}
			for _, id := range c.Jobs {
				if b, ok := best[id]; !ok || len(c.Jobs) > len(b.Jobs) {
					best[id] = c
				}
			}
		}
		for _, cj := range byHost[h] {
			c, ok := best[cj.ID]
			if !ok {
				continue
			}
			f := hygiene.SameMinute(checked[cj.ID], len(c.Jobs), c.At)
			scan.items = append(scan.items, hygieneItemDTO{hygieneJob: hygieneJobOf(byID[cj.ID]), Finding: f})
		}
	}
	return scan, nil
}

// sameMinuteRuns returns the starts of a cron job over the next day, for
// the same-minute check; false for a job that starts more often than
// every frequentInterval (always among the others) or not at all.
func sameMinuteRuns(j *store.Job, now time.Time) (calendarJobDTO, bool) {
	if j.Type != protocol.JobCron {
		return calendarJobDTO{}, false
	}
	sched, err := j.ParseSchedule()
	if err != nil || sched.IsReboot() {
		return calendarJobDTO{}, false
	}
	from := now.In(j.Zone())
	end := from.Add(24 * time.Hour)
	// At most one start per frequentInterval: a day has 144 of them.
	runs := sched.NextN(from, int(24*time.Hour/frequentInterval)+1)
	if len(runs) == 0 {
		return calendarJobDTO{}, false
	}
	out := calendarJobDTO{ID: j.ID}
	for i, t := range runs {
		if i > 0 && t.Sub(runs[i-1]) < frequentInterval {
			return calendarJobDTO{}, false
		}
		if !t.Before(end) {
			break
		}
		out.Runs = append(out.Runs, t.UTC())
	}
	return out, len(out.Runs) > 0
}

func hygieneJobOf(j *store.Job) hygieneJob {
	return hygieneJob{JobID: j.ID, JobLabel: j.Label(), HostID: j.HostID, Hostname: j.Hostname, TeamID: j.TeamID, Type: j.Type,
		Source: j.Source, Line: j.Line, User: j.User, Schedule: j.Schedule, Command: j.Command, Tracked: j.FullTracking}
}

// withIgnores returns the items of a scan with their ignored checks.
func (s *Server) withIgnores(ctx context.Context, items []hygieneItemDTO) ([]hygieneItemDTO, error) {
	ids := make([]int64, 0, len(items))
	seen := map[int64]bool{}
	for _, it := range items {
		if !seen[it.JobID] {
			seen[it.JobID] = true
			ids = append(ids, it.JobID)
		}
	}
	ignores, err := s.Store.HygieneIgnores(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]hygieneItemDTO, len(items))
	for i, it := range items {
		if in, ok := ignores[it.JobID][it.Check]; ok {
			it.Ignored = &in
		}
		out[i] = it
	}
	return out, nil
}

// severityRank orders the severities, the most serious first.
var severityRank = map[string]int{hygiene.SeverityError: 0, hygiene.SeverityWarning: 1, hygiene.SeverityInfo: 2}

func sortHygiene(items []hygieneItemDTO) {
	order := map[string]int{}
	for i, c := range hygiene.Checks {
		order[c] = i
	}
	sort.SliceStable(items, func(a, b int) bool {
		x, y := items[a], items[b]
		if severityRank[x.Severity] != severityRank[y.Severity] {
			return severityRank[x.Severity] < severityRank[y.Severity]
		}
		if order[x.Check] != order[y.Check] {
			return order[x.Check] < order[y.Check]
		}
		if x.Hostname != y.Hostname {
			return x.Hostname < y.Hostname
		}
		return x.JobID < y.JobID
	})
}

type hygieneHostCount struct {
	HostID   int64  `json:"host_id"`
	Hostname string `json:"hostname"`
	Count    int    `json:"count"`
}

type hygieneListDTO struct {
	Items []hygieneItemDTO `json:"items"`
	// Total: the findings matching the filters (Items stops at
	// maxHygieneItems); Ignored: how many of them are ignored, left out
	// unless asked for.
	Total     int  `json:"total"`
	Ignored   int  `json:"ignored"`
	Truncated bool `json:"truncated"`
	// The findings not ignored, whatever the filters: per check, per
	// severity and per host (most first).
	ByCheck    map[string]int     `json:"by_check"`
	BySeverity map[string]int     `json:"by_severity"`
	ByHost     []hygieneHostCount `json:"by_host"`
	// Jobs: the jobs checked; Skipped: per check, the jobs it could not
	// look at (the PATH check, for agents older than 0.9.0).
	Jobs    int            `json:"jobs"`
	Skipped map[string]int `json:"skipped"`
}

// listHygiene lists the findings among the jobs the caller sees:
// ?host=, ?check=, ?severity= narrow them, ?include_ignored=1 adds the
// ignored ones, ?team= narrows to a team.
func (s *Server) listHygiene(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.teamParam(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	var host int64
	if v := q.Get("host"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusBadRequest, "host must be a host id")
			return
		}
		host = id
	}
	check, severity := q.Get("check"), q.Get("severity")
	if check != "" && !hygiene.IsCheck(check) {
		writeError(w, http.StatusBadRequest, "unknown check")
		return
	}
	if _, ok := severityRank[severity]; severity != "" && !ok {
		writeError(w, http.StatusBadRequest, "severity must be info, warning or error")
		return
	}
	withIgnored := q.Get("include_ignored") == "1" || q.Get("include_ignored") == "true"
	scan, err := s.hygieneScanOf(r.Context(), sc)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	all, err := s.withIgnores(r.Context(), scan.items)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	sortHygiene(all)
	out := hygieneListDTO{Items: []hygieneItemDTO{}, ByCheck: map[string]int{}, BySeverity: map[string]int{}, ByHost: []hygieneHostCount{},
		Jobs: scan.jobs, Skipped: scan.skipped, Truncated: scan.truncated}
	hostCount := map[int64]*hygieneHostCount{}
	for _, it := range all {
		if it.Ignored == nil {
			out.ByCheck[it.Check]++
			out.BySeverity[it.Severity]++
			hc := hostCount[it.HostID]
			if hc == nil {
				hc = &hygieneHostCount{HostID: it.HostID, Hostname: it.Hostname}
				hostCount[it.HostID] = hc
			}
			hc.Count++
		}
		if (host != 0 && it.HostID != host) || (check != "" && it.Check != check) || (severity != "" && it.Severity != severity) {
			continue
		}
		if it.Ignored != nil {
			out.Ignored++
			if !withIgnored {
				continue
			}
		}
		out.Total++
		if len(out.Items) < maxHygieneItems {
			out.Items = append(out.Items, it)
		} else {
			out.Truncated = true
		}
	}
	for _, hc := range hostCount {
		out.ByHost = append(out.ByHost, *hc)
	}
	sort.Slice(out.ByHost, func(a, b int) bool {
		if out.ByHost[a].Count != out.ByHost[b].Count {
			return out.ByHost[a].Count > out.ByHost[b].Count
		}
		return out.ByHost[a].Hostname < out.ByHost[b].Hostname
	})
	writeJSON(w, http.StatusOK, out)
}

type jobHygieneDTO struct {
	// Checked: the job's type is checked (crontab lines and anacron).
	Checked bool             `json:"checked"`
	Items   []hygieneItemDTO `json:"items"`
	// Skipped: the checks that could not look at the job.
	Skipped []string `json:"skipped"`
}

// jobHygiene lists the findings of one job, ignored ones included.
func (s *Server) jobHygiene(w http.ResponseWriter, r *http.Request) {
	j, ok := s.jobFor(w, r, store.TeamViewer)
	if !ok {
		return
	}
	out := jobHygieneDTO{Checked: hygiene.Checked(j.Type) && j.RemovedAt == nil, Items: []hygieneItemDTO{}, Skipped: []string{}}
	if !out.Checked {
		writeJSON(w, http.StatusOK, out)
		return
	}
	sc, ok := s.scopeOf(w, r)
	if !ok {
		return
	}
	scan, err := s.hygieneScanOf(r.Context(), sc)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	var mine []hygieneItemDTO
	for _, it := range scan.items {
		if it.JobID == j.ID {
			mine = append(mine, it)
		}
	}
	skipped := scan.skippedBy[j.ID]
	if !scan.checked[j.ID] {
		// Past the scan's bound: its own checks, without the others of
		// its host.
		var findings []hygiene.Finding
		findings, skipped = hygiene.Check(hygiene.Job{ID: j.ID, Type: j.Type, Source: j.Source, User: j.User, Schedule: j.Schedule,
			Command: j.Command, FullTracking: j.FullTracking, Env: j.CronEnv, Location: j.Zone()}, time.Now())
		for _, f := range findings {
			mine = append(mine, hygieneItemDTO{hygieneJob: hygieneJobOf(j), Finding: f})
		}
	}
	if mine, err = s.withIgnores(r.Context(), mine); err != nil {
		s.internalError(w, r, err)
		return
	}
	sortHygiene(mine)
	out.Items = append(out.Items, mine...)
	out.Skipped = append(out.Skipped, skipped...)
	writeJSON(w, http.StatusOK, out)
}

// hygieneCheckFor loads the job of the request's {id} for an editor of
// its team and its {check}.
func (s *Server) hygieneCheckFor(w http.ResponseWriter, r *http.Request) (*store.Job, string, bool) {
	j, ok := s.jobFor(w, r, store.TeamEditor)
	if !ok {
		return nil, "", false
	}
	check := r.PathValue("check")
	if !hygiene.IsCheck(check) {
		writeError(w, http.StatusNotFound, "unknown check")
		return nil, "", false
	}
	auditTarget(r, "job", j.ID, cleanText(j.Label(), 200))
	auditDetail(r, "check: %s", check)
	return j, check, true
}

type hygieneIgnoreRequest struct {
	Note string `json:"note"`
}

// ignoreHygiene ignores a check for a job: its finding leaves the list.
func (s *Server) ignoreHygiene(w http.ResponseWriter, r *http.Request) {
	var req hygieneIgnoreRequest
	if !readJSON(w, r, 4096, &req) {
		return
	}
	if !utf8.ValidString(req.Note) || utf8.RuneCountInString(req.Note) > store.MaxHygieneNote {
		writeError(w, http.StatusBadRequest, "note must be at most 500 characters")
		return
	}
	req.Note = cleanText(req.Note, 4*store.MaxHygieneNote)
	j, check, ok := s.hygieneCheckFor(w, r)
	if !ok {
		return
	}
	_, name := actor(r)
	now := time.Now().UTC().Truncate(time.Second)
	if err := s.Store.IgnoreHygiene(r.Context(), j.ID, check, req.Note, name, now); err != nil {
		s.internalError(w, r, err)
		return
	}
	if req.Note != "" {
		auditDetail(r, "note: %s", req.Note)
	}
	writeJSON(w, http.StatusOK, store.HygieneIgnore{Note: req.Note, Actor: name, At: now})
}

// unignoreHygiene checks a job for a check again.
func (s *Server) unignoreHygiene(w http.ResponseWriter, r *http.Request) {
	j, check, ok := s.hygieneCheckFor(w, r)
	if !ok {
		return
	}
	if err := s.Store.UnignoreHygiene(r.Context(), j.ID, check); err != nil {
		s.notFoundOr(w, r, err, "this check is not ignored for this job")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
