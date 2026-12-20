package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/backup"
	"github.com/achedon12/croncrow/internal/cronexpr"
	"github.com/achedon12/croncrow/internal/monitor"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
	"github.com/achedon12/croncrow/internal/version"
)

// --- DTOs (see docs/api.md) ---------------------------------------------------

type hostDTO struct {
	ID                int64      `json:"id"`
	Hostname          string     `json:"hostname"`
	OS                string     `json:"os"`
	Kernel            string     `json:"kernel"`
	Arch              string     `json:"arch"`
	Timezone          string     `json:"timezone"`
	AgentVersion      string     `json:"agent_version"`
	LogSource         string     `json:"log_source"`
	AllowCrontabEdits bool       `json:"allow_crontab_edits"`
	AllowRunNow       bool       `json:"allow_run_now"`
	Status            string     `json:"status"`
	LastSeenAt        *time.Time `json:"last_seen_at"`
	CreatedAt         time.Time  `json:"created_at"`
	JobCount          int        `json:"job_count"`
	FailingCount      int        `json:"failing_count"`
	MissedCount       int        `json:"missed_count"`
	SpoolSize         int        `json:"spool_size"`
	HeartbeatInterval int        `json:"heartbeat_interval"`
	// AgentOutdated: the agent is older than the server; UpgradeCommand
	// (set then) reruns the installer, which upgrades it in place: the
	// PowerShell one on a Windows host.
	AgentOutdated  bool   `json:"agent_outdated"`
	UpgradeCommand string `json:"upgrade_command,omitempty"`
	// Tags apply to the host's own alerts and to all its jobs.
	Tags []string `json:"tags"`
	Jobs []jobDTO `json:"jobs,omitempty"`
	// SSH: polled over SSH by the server, without an agent (see
	// /api/ssh-hosts/{id}).
	SSH bool `json:"ssh"`
	// TeamID: the team of the host and of its jobs.
	TeamID int64 `json:"team_id"`
	// HealthAt: the agent's latest health report (nil: none, an agent
	// older than 0.8.0); Health is that report, on a single host.
	HealthAt *time.Time `json:"health_at"`
	Health   *healthDTO `json:"health,omitempty"`
	// DiskAlertPercent: the disk alert threshold (nil: off);
	// DiskAlerting: a file system is over it.
	DiskAlertPercent *int `json:"disk_alert_percent"`
	DiskAlerting     bool `json:"disk_alerting"`
	// DiskForecastDays: the disk forecast alert, in days (nil: off).
	DiskForecastDays *int `json:"disk_forecast_days"`
}

// semver reads major.minor.patch, ignoring a leading v and a pre-release
// or build suffix.
func semver(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || len(p) > 6 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// agentOutdated reports whether an agent's version is older than the
// server's. Unknown when either is not a release (a development build).
func agentOutdated(agent, server string) bool {
	a, ok1 := semver(agent)
	s, ok2 := semver(server)
	if !ok1 || !ok2 {
		return false
	}
	for i := range a {
		if a[i] != s[i] {
			return a[i] < s[i]
		}
	}
	return false
}

// UpgradeCommand reruns the installer: with a configuration in place, it
// only replaces the binary and restarts the service.
func UpgradeCommand(base string) string {
	return fmt.Sprintf("curl -fsSL %s | sudo sh", shellQuote(base+"/install.sh"))
}

// WindowsUpgradeCommand reruns the Windows installer, in PowerShell as an
// administrator: with a configuration in place, it only replaces the
// binary and restarts the service.
func WindowsUpgradeCommand(base string) string {
	return fmt.Sprintf("& ([scriptblock]::Create((irm %s)))", psQuote(base+"/install-windows.ps1"))
}

// isWindows reports whether a host's agent runs on Windows.
func isWindows(h *store.Host) bool { return strings.HasPrefix(h.OS, "Windows") }

// toHost converts a host, with the upgrade command when its agent is older
// than the server.
func (s *Server) toHost(r *http.Request, h *store.Host) hostDTO {
	d := toHost(h)
	if d.AgentOutdated = agentOutdated(h.AgentVersion, version.Version); d.AgentOutdated {
		d.UpgradeCommand = UpgradeCommand(s.baseURL(r))
		if isWindows(h) {
			d.UpgradeCommand = WindowsUpgradeCommand(s.baseURL(r))
		}
	}
	return d
}

func toHost(h *store.Host) hostDTO {
	status := "online"
	if h.Offline {
		status = "offline"
	}
	return hostDTO{
		ID: h.ID, Hostname: h.Hostname, OS: h.OS, Kernel: h.Kernel, Arch: h.Arch, Timezone: h.Timezone,
		AgentVersion: h.AgentVersion, LogSource: h.LogSource, AllowCrontabEdits: h.AllowCrontabEdits, AllowRunNow: h.AllowRunNow, Status: status,
		LastSeenAt: h.LastSeenAt, CreatedAt: h.CreatedAt, JobCount: h.JobCount, FailingCount: h.FailingCount,
		MissedCount: h.MissedCount, SpoolSize: h.SpoolSize, HeartbeatInterval: h.HeartbeatInterval, Tags: h.Tags, SSH: h.SSH, TeamID: h.TeamID,
		HealthAt: h.HealthAt, DiskAlertPercent: h.DiskAlertPercent, DiskAlerting: h.DiskAlerting, DiskForecastDays: h.DiskForecastDays,
	}
}

type runDTO struct {
	ID              int64      `json:"id"`
	JobID           int64      `json:"job_id"`
	Source          string     `json:"source"`
	Status          string     `json:"status"`
	ScheduledAt     *time.Time `json:"scheduled_at"`
	StartedAt       time.Time  `json:"started_at"`
	EndedAt         *time.Time `json:"ended_at"`
	DurationMs      *int64     `json:"duration_ms"`
	ExitCode        *int       `json:"exit_code"`
	OutputSize      int        `json:"output_size"`
	OutputTruncated bool       `json:"output_truncated"`
	Output          *string    `json:"output,omitempty"`
	Job             *jobRef    `json:"job,omitempty"`
	// Manual: started by "Run now".
	Manual bool `json:"manual"`
	// FailureReason: the output assertion that failed the run.
	FailureReason *failureReason `json:"failure_reason"`
	// Resource usage of a fully tracked run (null: not reported).
	CPUUserMs    *int64 `json:"cpu_user_ms"`
	CPUSystemMs  *int64 `json:"cpu_system_ms"`
	MaxRSSBytes  *int64 `json:"max_rss_bytes"`
	IOReadBytes  *int64 `json:"io_read_bytes"`
	IOWriteBytes *int64 `json:"io_write_bytes"`
	// ExternalURL: the run's page elsewhere (a workflow run on GitHub),
	// left out when there is none.
	ExternalURL string `json:"external_url,omitempty"`
	// DurationAnomaly: "long" or "short" when the run took far more or
	// far less than its job's usual (null: usual, or not compared), and
	// ExpectedDurationMs that usual (the median it was compared with,
	// null when it was not compared).
	DurationAnomaly    *string `json:"duration_anomaly"`
	ExpectedDurationMs *int64  `json:"expected_duration_ms"`
	// NoteCount: how many notes the run has.
	NoteCount int `json:"note_count"`
	// InFreeze: the run started during a freeze period of a holiday
	// calendar covering its job.
	InFreeze bool `json:"in_freeze"`
}

// failureReason is an output assertion that failed a run: the output did
// not match the success pattern ("missing"), or matched the failure one
// ("matched").
type failureReason struct {
	Rule    string `json:"rule"`
	Pattern string `json:"pattern"`
}

func toRun(r *store.Run) runDTO {
	d := runDTO{
		ID: r.ID, JobID: r.JobID, Source: r.Source, Status: r.Status, ScheduledAt: r.ScheduledAt, StartedAt: r.StartedAt,
		EndedAt: r.EndedAt, DurationMs: r.DurationMs, ExitCode: r.ExitCode, OutputSize: r.OutputSize,
		OutputTruncated: r.OutputTruncated, Output: r.Output, Manual: r.Manual,
		CPUUserMs: r.CPUUserMs, CPUSystemMs: r.CPUSystemMs, MaxRSSBytes: r.MaxRSSBytes, IOReadBytes: r.IOReadBytes, IOWriteBytes: r.IOWriteBytes,
		ExternalURL: r.ExternalURL, DurationAnomaly: r.DurationAnomaly, ExpectedDurationMs: r.ExpectedDurationMs,
		NoteCount: r.NoteCount, InFreeze: r.InFreeze,
	}
	if rule, pattern, ok := store.SplitReason(r.FailureReason); ok {
		d.FailureReason = &failureReason{Rule: rule, Pattern: pattern}
	}
	return d
}

type jobRef struct {
	ID       int64  `json:"id"`
	HostID   int64  `json:"host_id"`
	Hostname string `json:"hostname"`
	Label    string `json:"label"`
	Type     string `json:"type"`
}

type jobDTO struct {
	ID                  int64        `json:"id"`
	HostID              int64        `json:"host_id"`
	Hostname            string       `json:"hostname"`
	HostStatus          string       `json:"host_status"`
	Key                 string       `json:"key"`
	Label               string       `json:"label"`
	Type                string       `json:"type"`
	Source              string       `json:"source"`
	Line                int          `json:"line"`
	User                string       `json:"user"`
	Schedule            string       `json:"schedule"`
	Timezone            string       `json:"timezone"`
	Command             string       `json:"command"`
	Unit                *string      `json:"unit"`
	Service             *string      `json:"service"`
	Description         *string      `json:"description"`
	Status              string       `json:"status"`
	LastRun             *runDTO      `json:"last_run"`
	NextRunAt           *time.Time   `json:"next_run_at"`
	NextRuns            *[]time.Time `json:"next_runs,omitempty"` // job detail only, [] when none
	FullTracking        bool         `json:"full_tracking"`
	FullTrackingPending bool         `json:"full_tracking_pending"`
	TrackingError       string       `json:"tracking_error"`
	Trackable           bool         `json:"trackable"`
	GraceMinutes        int          `json:"grace_minutes"`
	GraceIsDefault      bool         `json:"grace_is_default"`
	Muted               bool         `json:"muted"`
	FirstSeenAt         time.Time    `json:"first_seen_at"`
	Removed             bool         `json:"removed"`
	Check               *checkDTO    `json:"check,omitempty"`
	// GitHub: the repository and workflow of a GitHub job (job detail).
	GitHub *githubInfo `json:"github,omitempty"`
	// GitLab: the project and pipeline schedule of a GitLab job (job
	// detail).
	GitLab *gitlabInfo `json:"gitlab,omitempty"`
	// Gitea: the repository and workflow of a Gitea or Forgejo job (job
	// detail).
	Gitea *giteaInfo `json:"gitea,omitempty"`
	// BadgeURL: the public status badge, when it is on (sessions only).
	BadgeURL            string  `json:"badge_url,omitempty"`
	MaxRuntimeMinutes   *int    `json:"max_runtime_minutes"`
	SlowFactor          float64 `json:"slow_factor"`
	SlowFactorIsDefault bool    `json:"slow_factor_is_default"`
	// Resource alerts: the most memory (MB) and CPU time (seconds) a run
	// may use (null: no limit).
	MaxMemoryMB   *int `json:"max_memory_mb"`
	MaxCPUSeconds *int `json:"max_cpu_seconds"`
	// AnomalyAlert: which duration anomalies are alerted: "" (off),
	// "long" or "both".
	AnomalyAlert string `json:"anomaly_alert"`
	// SkipHolidays: the job is not expected on the holidays of the
	// calendars covering it.
	SkipHolidays bool `json:"skip_holidays"`
	// Overrunning: the latest run is still going past the maximum runtime.
	Overrunning bool `json:"overrunning"`
	// MedianDurationMs: of the last 20 finished runs (job detail only).
	MedianDurationMs *int64 `json:"median_duration_ms,omitempty"`
	// ScheduleWarnings: possible mistakes in a cron schedule (hints only).
	ScheduleWarnings []cronexpr.Warning `json:"schedule_warnings"`
	// Tags: the job's own; EffectiveTags: those and its host's.
	Tags          []string `json:"tags"`
	EffectiveTags []string `json:"effective_tags"`
	// Kubernetes CronJobs and Ofelia jobs.
	Suspended bool    `json:"suspended"`
	Container *string `json:"container"`
	Image     *string `json:"image"`
	// ProhibitOverlap (0.9.0): a Nomad periodic job that does not start
	// while its previous run is still going.
	ProhibitOverlap bool `json:"prohibit_overlap"`
	// Run now: whether it applies, and the latest request (job detail).
	Runnable bool          `json:"runnable"`
	RunNow   *store.RunNow `json:"run_now,omitempty"`
	// Output assertions ("" when unset).
	OutputSuccessPattern string `json:"output_success_pattern"`
	OutputFailurePattern string `json:"output_failure_pattern"`
	// ActiveIncident: the job's incident not resolved yet (job detail).
	ActiveIncident *incidentRef `json:"active_incident,omitempty"`
	// TeamID: the job's team; OwnTeam: its own, not its host's.
	TeamID  int64 `json:"team_id"`
	OwnTeam bool  `json:"own_team"`
	// Owner: who answers for the job, its own or a tag's (job detail).
	Owner *store.Owner `json:"owner,omitempty"`
	// ScheduleChangedAt: when the job's definition last changed (job
	// detail only; left out when it never did).
	ScheduleChangedAt *time.Time `json:"schedule_changed_at,omitempty"`
}

// incidentRef points to an incident.
type incidentRef struct {
	ID     int64  `json:"id"`
	Status string `json:"status"`
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// nextRuns returns upcoming activations: computed for cron expressions,
// as reported by systemd for timers, one period apart from the last ping
// for push checks with a period (and from the last run for "@every"
// schedules). None while a CronJob is suspended.
func nextRuns(j *store.Job, n int, now time.Time) []time.Time {
	if j.Suspended {
		return nil
	}
	if (j.IsPush() && j.PeriodSeconds != nil) || j.Period() > 0 {
		p := j.Period()
		if j.LastRunAt == nil || p <= 0 {
			return nil
		}
		next := j.LastRunAt.Add(p)
		if next.Before(now) {
			next = next.Add((now.Sub(next)/p + 1) * p)
		}
		out := make([]time.Time, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, next.Add(time.Duration(i)*p).UTC())
		}
		return out
	}
	if j.Type == protocol.JobTimer {
		if j.NextRunAt != nil {
			return []time.Time{*j.NextRunAt}
		}
		return nil
	}
	sched, err := j.ParseSchedule()
	if err != nil {
		return nil
	}
	out := sched.NextN(now.In(j.Zone()), n)
	for i := range out {
		out[i] = out[i].UTC()
	}
	return out
}

func (s *Server) toJob(r *http.Request, j *store.Job, withNext bool) jobDTO {
	ctx := r.Context()
	tz := j.Timezone
	if tz == "" {
		tz = j.HostTimezone
	}
	hostStatus := "online"
	if j.HostOffline {
		hostStatus = "offline"
	}
	d := jobDTO{
		ID: j.ID, HostID: j.HostID, Hostname: j.Hostname, HostStatus: hostStatus, Key: j.Key, Label: j.Label(), Type: j.Type,
		Source: j.Source, Line: j.Line, User: j.User, Schedule: j.Schedule, Timezone: tz, Command: j.Command,
		Unit: strPtr(j.Unit), Service: strPtr(j.Service), Description: strPtr(j.Description), Status: j.Status,
		FullTracking: j.FullTracking, FullTrackingPending: j.TrackingPending != nil, TrackingError: j.TrackingError,
		Trackable: j.Trackable, Muted: j.Muted, FirstSeenAt: j.FirstSeenAt, Removed: j.RemovedAt != nil,
		GraceMinutes:   int(s.Monitor.Grace(ctx, j) / time.Minute),
		GraceIsDefault: j.GraceSeconds == nil,
		Tags:           j.Tags, EffectiveTags: j.EffectiveTags(),
		Suspended: j.Suspended, Container: strPtr(j.Container), Image: strPtr(j.Image), ProhibitOverlap: j.ProhibitOverlap,
		Runnable: j.Runnable(), OutputSuccessPattern: j.OutputSuccessPattern, OutputFailurePattern: j.OutputFailurePattern,
		TeamID: j.TeamID, OwnTeam: j.OwnTeam,
	}
	if last, err := s.Store.LastRun(ctx, j.ID); err == nil && last != nil {
		r := toRun(last)
		d.LastRun = &r
		if j.MaxRuntimeSeconds != nil && last.Status == store.StatusRunning {
			d.Overrunning = time.Since(last.StartedAt) > time.Duration(*j.MaxRuntimeSeconds)*time.Second
		}
	}
	if j.MaxRuntimeSeconds != nil {
		m := *j.MaxRuntimeSeconds / 60
		d.MaxRuntimeMinutes = &m
	}
	d.SlowFactor, d.SlowFactorIsDefault = s.Monitor.SlowFactorOf(ctx, j), j.SlowFactor == nil
	d.MaxMemoryMB, d.MaxCPUSeconds, d.AnomalyAlert = j.MaxMemoryMB, j.MaxCPUSeconds, j.AnomalyAlert
	d.SkipHolidays = j.SkipHolidays
	n := 1
	if withNext {
		n = 5
	}
	next := nextRuns(j, n, time.Now())
	if len(next) > 0 {
		d.NextRunAt = &next[0]
	}
	var median time.Duration
	if withNext {
		if next == nil {
			next = []time.Time{}
		}
		d.NextRuns = &next
		if rn, err := s.Store.LatestRunNow(ctx, j.ID, time.Now()); err == nil {
			d.RunNow = rn
		}
		if inc, err := s.Store.ActiveIncident(ctx, j.ID); err == nil {
			d.ActiveIncident = &incidentRef{ID: inc.ID, Status: inc.Status}
		}
		if m, n, err := s.Store.MedianDuration(ctx, j.ID, 0, 20); err == nil && n > 0 {
			ms := m.Milliseconds()
			d.MedianDurationMs = &ms
			if n >= overlapMinRuns {
				median = m
			}
		}
	}
	d.ScheduleWarnings = scheduleWarnings(j, median)
	if j.IsPush() {
		d.Check = s.checkInfo(r, j)
	}
	if j.IsGitHub() && withNext {
		d.GitHub = s.githubJobInfo(ctx, j)
	}
	if j.IsGitLab() && withNext {
		d.GitLab = s.gitlabJobInfo(ctx, j)
	}
	if j.IsGitea() && withNext {
		d.Gitea = s.giteaJobInfo(ctx, j)
	}
	if sessionFrom(ctx) != nil {
		d.BadgeURL = s.badgeURL(r, j)
	}
	return d
}

// overlapMinRuns is how many finished runs the overlap hint needs before
// it trusts the job's median duration.
const overlapMinRuns = 5

// scheduleWarnings lints the cron schedule of a cron job or a push check
// (systemd timers, anacron and run-parts have none of their own). median is
// the job's usual duration, 0 when unknown.
func scheduleWarnings(j *store.Job, median time.Duration) []cronexpr.Warning {
	out := []cronexpr.Warning{}
	if j.Type != protocol.JobCron && !j.IsCI() && !(j.IsPush() && j.PeriodSeconds == nil) {
		return out
	}
	return append(out, cronexpr.Lint(j.Schedule, cronexpr.LintOptions{Location: j.Zone(), Median: median})...)
}

type alertDTO struct {
	ID         int64      `json:"id"`
	Kind       string     `json:"kind"`
	HostID     *int64     `json:"host_id"`
	Hostname   string     `json:"hostname"`
	JobID      *int64     `json:"job_id"`
	JobLabel   *string    `json:"job_label"`
	RunID      *int64     `json:"run_id"`
	Title      string     `json:"title"`
	Message    string     `json:"message"`
	CreatedAt  time.Time  `json:"created_at"`
	ResolvedAt *time.Time `json:"resolved_at"`
	Silenced   bool       `json:"silenced"`
	// Push: the alert is about a push check (its host is not a server).
	Push bool `json:"push"`
	// GitHub: the alert is about a GitHub workflow (its host is GitHub).
	GitHub bool `json:"github,omitempty"`
	// GitLab: the alert is about a GitLab pipeline schedule.
	GitLab bool `json:"gitlab,omitempty"`
	// Gitea: the alert is about a Gitea or Forgejo workflow.
	Gitea bool `json:"gitea,omitempty"`
	// IncidentID: the incident the alert belongs to.
	IncidentID *int64 `json:"incident_id"`
	TeamID     *int64 `json:"team_id"`
	// SLOID: the reliability objective an "slo" alert is about.
	SLOID *int64 `json:"slo_id"`
	// HasRunbook: the alert's job has a runbook (its own or a tag's).
	HasRunbook bool `json:"has_runbook"`
}

// --- overview -------------------------------------------------------------------

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tag, ok := queryTag(w, r)
	if !ok {
		return
	}
	scope, ok := s.teamParam(w, r)
	if !ok {
		return
	}
	hosts, err := s.Store.HostsIn(ctx, scope)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if tag != "" {
		// The hosts carrying the tag, or one of the jobs that do.
		tagged, err := s.Store.Jobs(ctx, store.JobFilter{Tag: tag, Scope: scope})
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		keep := map[int64]bool{}
		for i := range tagged {
			keep[tagged[i].HostID] = true
		}
		kept := hosts[:0]
		for _, h := range hosts {
			if keep[h.ID] || store.HasAnyTag(h.Tags, []string{tag}) {
				kept = append(kept, h)
			}
		}
		hosts = kept
	}
	type counts struct {
		Total   int `json:"total"`
		Online  int `json:"online"`
		Offline int `json:"offline"`
	}
	hc := counts{Total: len(hosts)}
	offline := []hostDTO{}
	for i := range hosts {
		if hosts[i].Offline {
			hc.Offline++
			offline = append(offline, s.toHost(r, &hosts[i]))
		} else {
			hc.Online++
		}
	}
	sc, err := s.Store.StatusCounts(ctx, tag, scope)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	total := 0
	for _, n := range sc {
		total += n
	}
	failures, err := s.Store.RecentRuns(ctx, []string{store.StatusFailed}, time.Now().AddDate(0, 0, -7), 10, tag, scope)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	recent := make([]runDTO, 0, len(failures))
	for i := range failures {
		f := &failures[i]
		d := toRun(f)
		d.Job = &jobRef{ID: f.JobID, HostID: f.HostID, Hostname: f.Hostname, Type: f.JobType,
			Label: store.LabelFor(f.JobType, f.JobCommand, f.JobUnit, f.JobDesc)}
		recent = append(recent, d)
	}
	missedJobs, err := s.Store.Jobs(ctx, store.JobFilter{Status: store.JobMissed, Tag: tag, Limit: 50, Scope: scope})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	missed := make([]jobRef, 0, len(missedJobs))
	for i := range missedJobs {
		j := &missedJobs[i]
		missed = append(missed, jobRef{ID: j.ID, HostID: j.HostID, Hostname: j.Hostname, Label: j.Label(), Type: j.Type})
	}
	openInc, ackInc, err := s.Store.IncidentCounts(ctx, scope)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hosts":     hc,
		"incidents": map[string]int{"open": openInc, "acknowledged": ackInc},
		"jobs": map[string]int{
			"total": total, "ok": sc[store.JobOK], "failing": sc[store.JobFailing], "missed": sc[store.JobMissed],
			"running": sc[store.JobRunning], "unknown": sc[store.JobUnknown],
		},
		"recent_failures": recent,
		"missed":          missed,
		"offline_hosts":   offline,
	})
}

// --- hosts ------------------------------------------------------------------------

func (s *Server) listHosts(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.teamParam(w, r)
	if !ok {
		return
	}
	hosts, err := s.Store.HostsIn(r.Context(), sc)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]hostDTO, 0, len(hosts))
	for i := range hosts {
		out = append(out, s.toHost(r, &hosts[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getHost(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r, store.TeamViewer)
	if !ok {
		return
	}
	sc, ok := s.scopeOf(w, r)
	if !ok {
		return
	}
	// The host's jobs the caller sees: those that moved to another team
	// of theirs too, not those of a team they are not in.
	jobs, err := s.Store.Jobs(r.Context(), store.JobFilter{HostID: h.ID, Scope: sc})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	d := s.toHost(r, h)
	if latest, at, err := s.Store.LatestHostHealth(r.Context(), h.ID); err != nil {
		s.internalError(w, r, err)
		return
	} else if latest != nil {
		d.Health = toHealth(latest, *at)
	}
	d.Jobs = make([]jobDTO, 0, len(jobs))
	for i := range jobs {
		d.Jobs = append(d.Jobs, s.toJob(r, &jobs[i], false))
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) deleteHost(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	done, err := s.removeHost(w, r, h, h.Hostname)
	if !done {
		return
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "host", h.ID, h.Hostname)
	w.WriteHeader(http.StatusNoContent)
}

// removeHost deletes a host, for every route that does (agent and SSH
// hosts): the caller must administer every team with a job on it, and
// when one of those teams requires an approval the deletion is held (202
// with the pending request). It returns false when it answered the
// request itself; otherwise the deletion ran and err is what it returned
// (store.ErrNotFound when the host was already gone), for the route to
// answer. target names the host in the request.
func (s *Server) removeHost(w http.ResponseWriter, r *http.Request, h *store.Host, target string) (bool, error) {
	if !s.mayDeleteHost(w, r, h.ID) {
		return false, nil
	}
	teams, err := s.hostTeams(r.Context(), h)
	if err != nil {
		s.internalError(w, r, err)
		return false, nil
	}
	if s.heldForApproval(w, r, store.ApprovalInput{TeamID: h.TeamID, Action: store.ApprovalDeleteHost, HostID: &h.ID, Target: target}, teams) {
		return false, nil
	}
	err = s.Store.DeleteHost(r.Context(), h.ID)
	if err == nil || errors.Is(err, store.ErrNotFound) {
		s.budgets.forget(h.ID)
	}
	return true, err
}

func (s *Server) patchHost(w http.ResponseWriter, r *http.Request) {
	cur, ok := s.hostFor(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	id := cur.ID
	var body map[string]json.RawMessage
	if !readJSON(w, r, 4096, &body) {
		return
	}
	var newTeam *int64
	if raw, ok := body["team_id"]; ok {
		var t int64
		if err := json.Unmarshal(raw, &t); err != nil || t <= 0 {
			writeError(w, http.StatusBadRequest, "team_id must be a team's id")
			return
		}
		// Moving a host takes admin rights in both teams.
		if !s.allow(w, r, t, store.TeamAdmin, "team") {
			return
		}
		newTeam = &t
	}
	if raw, ok := body["tags"]; ok {
		tags, err := readTags(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.Store.SetHostTags(r.Context(), id, tags); err != nil {
			s.internalError(w, r, err)
			return
		}
		auditDetail(r, "tags: %s", strings.Join(tags, ", "))
	}
	if raw, ok := body["disk_alert_percent"]; ok {
		p, valid := readDiskAlert(raw)
		if !valid {
			writeError(w, http.StatusBadRequest, "disk_alert_percent must be a whole percentage from 1 to 99, or null")
			return
		}
		if err := s.Store.SetHostDiskAlert(r.Context(), id, p); err != nil {
			s.internalError(w, r, err)
			return
		}
		if p == nil {
			auditDetail(r, "disk alert: off")
		} else {
			auditDetail(r, "disk alert: %d%%", *p)
		}
	}
	if raw, ok := body["disk_forecast_days"]; ok {
		d, valid := readForecastDays(raw)
		if !valid {
			writeError(w, http.StatusBadRequest, "disk_forecast_days must be a whole number of days from 1 to 90, or null")
			return
		}
		if err := s.Store.SetHostDiskForecastAlert(r.Context(), id, d); err != nil {
			s.internalError(w, r, err)
			return
		}
		if d == nil {
			auditDetail(r, "disk forecast alert: off")
		} else {
			auditDetail(r, "disk forecast alert: %d days", *d)
		}
	}
	if newTeam != nil && *newTeam != cur.TeamID {
		if err := s.Store.SetHostTeam(r.Context(), id, *newTeam); err != nil {
			s.notFoundOr(w, r, err, "team not found")
			return
		}
		auditDetail(r, "team: %d", *newTeam)
	}
	h, err := s.Store.HostByID(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "host", id, h.Hostname)
	writeJSON(w, http.StatusOK, s.toHost(r, h))
}

// --- tags -------------------------------------------------------------------------

// readTags reads a JSON list of tags (null clears them).
func readTags(raw json.RawMessage) ([]string, error) {
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, errors.New("tags must be a list of strings")
	}
	return store.NormalizeTags(list)
}

// queryTag reads the ?tag= filter: empty, or a valid tag.
func queryTag(w http.ResponseWriter, r *http.Request) (string, bool) {
	tag := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("tag")))
	if tag != "" && !store.ValidTag(tag) {
		writeError(w, http.StatusBadRequest, "tag must be 1 to 32 lowercase letters, digits, - or _")
		return "", false
	}
	return tag, true
}

func (s *Server) listTags(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.teamParam(w, r)
	if !ok {
		return
	}
	tags, err := s.Store.TagsIn(r.Context(), sc)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, tags)
}

// --- jobs -------------------------------------------------------------------------

var jobStatuses = map[string]bool{store.JobOK: true, store.JobFailing: true, store.JobMissed: true, store.JobRunning: true, store.JobUnknown: true}
var jobTypes = map[string]bool{protocol.JobCron: true, protocol.JobAnacron: true, protocol.JobRunParts: true, protocol.JobTimer: true,
	protocol.JobK8sCronJob: true, protocol.JobOfelia: true, protocol.JobSchTask: true, protocol.JobLaunchd: true, protocol.JobNomad: true, store.JobPush: true, store.JobGitHub: true, store.JobGitLab: true, store.JobGitea: true}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tag, ok := queryTag(w, r)
	if !ok {
		return
	}
	f := store.JobFilter{Type: q.Get("type"), Status: q.Get("status"), Query: strings.TrimSpace(q.Get("q")), Tag: tag}
	if f.Type != "" && !jobTypes[f.Type] {
		writeError(w, http.StatusBadRequest, "unknown type")
		return
	}
	if f.Status != "" && !jobStatuses[f.Status] {
		writeError(w, http.StatusBadRequest, "unknown status")
		return
	}
	if h := q.Get("host"); h != "" {
		id, err := strconv.ParseInt(h, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "host must be an id")
			return
		}
		f.HostID = id
	}
	f.Limit, f.Offset = page(r)
	if f.Scope, ok = s.teamParam(w, r); !ok {
		return
	}
	jobs, total, err := s.Store.JobsPage(r.Context(), f)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	items := make([]jobDTO, 0, len(jobs))
	for i := range jobs {
		items = append(items, s.toJob(r, &jobs[i], false))
	}
	writeJSON(w, http.StatusOK, paged[jobDTO]{Items: items, Total: total})
}

// loadJob loads the job of the request's {id}, if the caller's role in its
// team is at least need.
func (s *Server) loadJob(w http.ResponseWriter, r *http.Request, need string) *store.Job {
	j, ok := s.jobFor(w, r, need)
	if !ok {
		return nil
	}
	return j
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	j := s.loadJob(w, r, store.TeamViewer)
	if j == nil {
		return
	}
	d := s.toJob(r, j, true)
	owner, err := s.Store.OwnerOf(r.Context(), j)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !owner.IsZero() && s.ownerVisible(r, owner) {
		d.Owner = &owner
	}
	if d.ScheduleChangedAt, err = s.Store.LastJobChange(r.Context(), j.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) patchJob(w http.ResponseWriter, r *http.Request) {
	j := s.loadJob(w, r, store.TeamEditor)
	if j == nil {
		return
	}
	var body map[string]json.RawMessage
	if !readJSON(w, r, 8192, &body) {
		return
	}
	auditTarget(r, "job", j.ID, j.Label()+where(j))
	// The team and the owner are checked before anything is changed.
	team, moveTeam, ok := s.readJobTeam(w, r, j, body)
	if !ok {
		return
	}
	owner, setOwner, ok := s.readOwner(w, r, j, body)
	if !ok {
		return
	}
	// Output assertions are checked before anything is changed.
	success, failure, assert := j.OutputSuccessPattern, j.OutputFailurePattern, false
	for _, f := range []struct {
		key  string
		dest *string
	}{{"output_success_pattern", &success}, {"output_failure_pattern", &failure}} {
		raw, ok := body[f.key]
		if !ok {
			continue
		}
		assert = true
		var p *string
		if err := json.Unmarshal(raw, &p); err != nil {
			writeError(w, http.StatusBadRequest, f.key+" must be a string or null")
			return
		}
		*f.dest = ""
		if p != nil {
			*f.dest = *p
		}
		if err := store.ValidatePattern(*f.dest); err != nil {
			writeError(w, http.StatusBadRequest, f.key+": "+err.Error())
			return
		}
	}
	if assert {
		if err := s.Store.SetJobAssertions(r.Context(), j.ID, success, failure); err != nil {
			s.internalError(w, r, err)
			return
		}
		auditDetail(r, "success must contain: %s", orNone(success))
		auditDetail(r, "failure if contains: %s", orNone(failure))
	}
	for _, k := range []string{"grace_minutes", "max_runtime_minutes", "slow_factor", "max_memory_mb", "max_cpu_seconds", "anomaly_alert", "skip_holidays", "muted"} {
		if raw, ok := body[k]; ok && len(raw) <= 32 {
			auditDetail(r, "%s: %s", k, raw)
		}
	}
	if raw, ok := body["grace_minutes"]; ok {
		if string(raw) == "null" {
			if err := s.Store.SetJobGrace(r.Context(), j.ID, nil); err != nil {
				s.internalError(w, r, err)
				return
			}
		} else {
			var m int
			if err := json.Unmarshal(raw, &m); err != nil || m < 0 || m > 1440 {
				writeError(w, http.StatusBadRequest, "grace_minutes must be between 0 and 1440, or null for the default")
				return
			}
			secs := m * 60
			if err := s.Store.SetJobGrace(r.Context(), j.ID, &secs); err != nil {
				s.internalError(w, r, err)
				return
			}
		}
	}
	if raw, ok := body["max_runtime_minutes"]; ok {
		var secs *int
		if string(raw) != "null" {
			var m int
			if err := json.Unmarshal(raw, &m); err != nil || m < 1 || m > maxRuntimeMinutes {
				writeError(w, http.StatusBadRequest, "max_runtime_minutes must be between 1 and 10080, or null for none")
				return
			}
			v := m * 60
			secs = &v
		}
		if err := s.Store.SetJobMaxRuntime(r.Context(), j.ID, secs); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	for _, l := range []struct {
		key string
		max int
		set func(context.Context, int64, *int) error
	}{{"max_memory_mb", maxMemoryMB, s.Store.SetJobMaxMemory}, {"max_cpu_seconds", maxCPUSeconds, s.Store.SetJobMaxCPU}} {
		raw, ok := body[l.key]
		if !ok {
			continue
		}
		var v *int
		if string(raw) != "null" {
			var n int
			if err := json.Unmarshal(raw, &n); err != nil || n < 1 || n > l.max {
				writeError(w, http.StatusBadRequest, fmt.Sprintf("%s must be between 1 and %d, or null for none", l.key, l.max))
				return
			}
			v = &n
		}
		if err := l.set(r.Context(), j.ID, v); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if raw, ok := body["anomaly_alert"]; ok {
		var v string
		if err := json.Unmarshal(raw, &v); err != nil || !store.ValidAnomalyAlert(v) {
			writeError(w, http.StatusBadRequest, `anomaly_alert must be "" (off), "long" or "both"`)
			return
		}
		if err := s.Store.SetJobAnomalyAlert(r.Context(), j.ID, v); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if raw, ok := body["skip_holidays"]; ok {
		var v bool
		if err := json.Unmarshal(raw, &v); err != nil {
			writeError(w, http.StatusBadRequest, "skip_holidays must be a boolean")
			return
		}
		if err := s.Store.SetJobSkipHolidays(r.Context(), j.ID, v); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if raw, ok := body["slow_factor"]; ok {
		var f *float64
		if string(raw) != "null" {
			var v float64
			if err := json.Unmarshal(raw, &v); err != nil || !validSlowFactor(v) {
				writeError(w, http.StatusBadRequest, "slow_factor must be 0 (off) or between 1.5 and 100, or null for the default")
				return
			}
			f = &v
		}
		if err := s.Store.SetJobSlowFactor(r.Context(), j.ID, f); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if raw, ok := body["tags"]; ok {
		tags, err := readTags(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.Store.SetJobTags(r.Context(), j.ID, tags); err != nil {
			s.internalError(w, r, err)
			return
		}
		auditDetail(r, "tags: %s", strings.Join(tags, ", "))
	}
	if raw, ok := body["muted"]; ok {
		var m bool
		if err := json.Unmarshal(raw, &m); err != nil {
			writeError(w, http.StatusBadRequest, "muted must be a boolean")
			return
		}
		if err := s.Store.SetJobMuted(r.Context(), j.ID, m); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if setOwner {
		if err := s.Store.SetJobOwner(r.Context(), j.ID, owner); err != nil {
			s.internalError(w, r, err)
			return
		}
		auditDetail(r, "owner: %s", ownerText(owner))
	}
	if moveTeam {
		if err := s.Store.SetJobTeam(r.Context(), j.ID, team); err != nil {
			s.internalError(w, r, err)
			return
		}
		if team == nil {
			auditDetail(r, "team: the host's")
		} else {
			auditDetail(r, "team: %d", *team)
		}
	}
	j, err := s.Store.JobByID(r.Context(), j.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.toJob(r, j, true))
}

// maxRuntimeMinutes is the longest maximum runtime a job can be given (7
// days).
const maxRuntimeMinutes = 7 * 24 * 60

// Bounds of the resource alerts: 1 TB of memory, 30 days of CPU time.
const (
	maxMemoryMB   = 1024 * 1024
	maxCPUSeconds = 30 * 24 * 3600
)

func validSlowFactor(f float64) bool { return f == 0 || (f >= 1.5 && f <= 100) }

func (s *Server) fullTracking(w http.ResponseWriter, r *http.Request) {
	j := s.loadJob(w, r, store.TeamEditor)
	if j == nil {
		return
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !readJSON(w, r, 1024, &body) {
		return
	}
	if body.Enabled == nil {
		writeError(w, http.StatusBadRequest, "enabled is required")
		return
	}
	if msg, err := s.fullTrackingBlocker(r.Context(), j); err != nil {
		s.internalError(w, r, err)
		return
	} else if msg != "" {
		writeError(w, http.StatusConflict, msg)
		return
	}
	if s.heldForApproval(w, r, store.ApprovalInput{TeamID: j.TeamID, Action: store.ApprovalFullTracking, JobID: &j.ID, Target: j.Label() + where(j),
		Enabled: body.Enabled}, []int64{j.TeamID}) {
		return
	}
	if err := s.Store.QueueTrackingInstruction(r.Context(), j.HostID, j.ID, j.Key, *body.Enabled); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "job", j.ID, j.Label()+where(j))
	auditDetail(r, "full tracking: %t", *body.Enabled)
	writeJSON(w, http.StatusAccepted, map[string]string{"state": "pending"})
}

// fullTrackingBlocker says why full tracking of a job cannot change now
// ("" when it can).
func (s *Server) fullTrackingBlocker(ctx context.Context, j *store.Job) (string, error) {
	if !j.Trackable || j.RemovedAt != nil {
		return "full tracking is only available for crontab lines", nil
	}
	h, err := s.Store.HostByID(ctx, j.HostID)
	if err != nil {
		return "", err
	}
	if !h.AllowCrontabEdits {
		return "the agent on this host does not allow crontab edits (allow_crontab_edits: false)", nil
	}
	return "", nil
}

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request) {
	j := s.loadJob(w, r, store.TeamViewer)
	if j == nil {
		return
	}
	limit, offset := page(r)
	runs, total, err := s.Store.RunsForJob(r.Context(), j.ID, limit, offset)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	items := make([]runDTO, 0, len(runs))
	for i := range runs {
		items = append(items, toRun(&runs[i]))
	}
	writeJSON(w, http.StatusOK, paged[runDTO]{Items: items, Total: total})
}

func (s *Server) getRun(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	run, err := s.Store.RunByID(r.Context(), id, true)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "run not found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !s.runVisible(w, r, run) {
		return
	}
	writeJSON(w, http.StatusOK, toRun(run))
}

// --- alerts -----------------------------------------------------------------------

func (s *Server) listAlerts(w http.ResponseWriter, r *http.Request) {
	limit, offset := page(r)
	sc, ok := s.teamParam(w, r)
	if !ok {
		return
	}
	alerts, total, err := s.Store.AlertsIn(r.Context(), sc, limit, offset)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	items := make([]alertDTO, 0, len(alerts))
	for _, a := range alerts {
		d := alertDTO{ID: a.ID, Kind: a.Type, HostID: a.HostID, Hostname: a.Hostname, JobID: a.JobID, RunID: a.RunID,
			Title: a.Title, Message: a.Message, CreatedAt: a.CreatedAt, ResolvedAt: a.ResolvedAt, Silenced: a.Silenced, Push: a.JobType == store.JobPush, GitHub: a.JobType == store.JobGitHub, GitLab: a.JobType == store.JobGitLab, Gitea: a.JobType == store.JobGitea, IncidentID: a.IncidentID,
			TeamID: a.TeamID, SLOID: a.SLOID}
		if a.JobID != nil && a.JobType != "" {
			l := store.LabelFor(a.JobType, a.JobCommand, a.JobUnit, a.JobDesc)
			d.JobLabel = &l
		}
		items = append(items, d)
	}
	ids := make([]int64, 0, len(items))
	for _, d := range items {
		if d.JobID != nil {
			ids = append(ids, *d.JobID)
		}
	}
	has, err := s.Store.JobsWithRunbook(r.Context(), ids)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for i := range items {
		items[i].HasRunbook = items[i].JobID != nil && has[*items[i].JobID]
	}
	writeJSON(w, http.StatusOK, paged[alertDTO]{Items: items, Total: total})
}

// --- channels ---------------------------------------------------------------------

const secretMask = "••••"

func maskChannel(c store.Channel) store.Channel {
	cfg := map[string]string{}
	for k, v := range c.Config {
		cfg[k] = v
	}
	for _, k := range notify.SecretKeys {
		if cfg[k] != "" {
			cfg[k] = secretMask
		}
	}
	if cfg["url"] != "" {
		cfg["url"] = maskURL(cfg["url"], c.Type)
	}
	if cfg[notify.KeyHeaders] != "" {
		cfg[notify.KeyHeaders] = notify.MaskHeaders(cfg[notify.KeyHeaders], secretMask)
	}
	c.Config = cfg
	return c
}

// maxChannelBody bounds a channel's JSON body: a webhook's template and
// headers make most of it.
const maxChannelBody = 48 * 1024

type channelBody struct {
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	Config      map[string]string `json:"config"`
	Events      []string          `json:"events"`
	Tags        []string          `json:"tags"`
	ExcludeTags []string          `json:"exclude_tags"`
	Enabled     *bool             `json:"enabled"`
	// TeamID limits the channel to one team's alerts (null: every team).
	TeamID *int64 `json:"team_id"`
}

// apply copies the body into c. Values sent back masked, as the API
// returned them, keep the stored ones: a secret field sent as the mask, a
// webhook header whose value is the mask, or the URL sent exactly as
// masked (or left out, for the types whose URL is a secret). A kept secret
// is only ever sent where it was meant to go: it is refused when the URL
// changed (netguard.SameTarget), and nothing kept is carried over when the
// type changes.
func (b *channelBody) apply(c *store.Channel) error {
	old, oldType := c.Config, c.Type
	if old != nil && b.Type != oldType {
		// A secret is never carried over to another kind of service.
		old = nil
	}
	c.Name = strings.TrimSpace(b.Name)
	c.Type = b.Type
	c.TeamID = b.TeamID
	c.Config = map[string]string{}
	// kept: a secret sent to the URL's server (a token, header values,
	// an Apprise key or URLs) kept from the stored config.
	kept := false
	for k, v := range b.Config {
		v = strings.TrimSpace(v)
		if len(k) > 64 {
			continue
		}
		if len(v) > notify.ConfigLimit(k) {
			return fmt.Errorf("%s is too long (%d characters at most)", k, notify.ConfigLimit(k))
		}
		if k == notify.KeyHeaders {
			var err error
			var keptHeaders bool
			if v, keptHeaders, err = notify.RestoreHeaders(v, old[k], secretMask); err != nil {
				return err
			}
			kept = kept || keptHeaders
			c.Config[k] = v
			continue
		}
		if old != nil {
			switch {
			case v == secretMask:
				v = old[k]
				// A webhook's signing secret is never sent: it may stay.
				kept = kept || v != "" && k != "secret"
			case k == "url" && old["url"] != "" && v == maskURL(old["url"], oldType):
				v = old["url"]
			}
		}
		if k == "url" && strings.Contains(v, secretMask) {
			return errors.New("the URL contains a masked part: enter the full URL")
		}
		c.Config[k] = v
	}
	// A webhook URL that is a secret whole (Teams, Mattermost) is kept
	// when an update leaves it out.
	if old != nil && notify.SecretURL(c.Type) && c.Config["url"] == "" && old["url"] != "" {
		c.Config["url"] = old["url"]
	}
	if kept && !netguard.SameTarget(c.Config["url"], old["url"]) {
		return errors.New("the URL changed (scheme, host, port or path): enter the token, header values, key or URLs again")
	}
	c.Events = b.Events
	if c.Events == nil {
		c.Events = []string{}
	}
	var err error
	if c.Tags, err = store.NormalizeTags(b.Tags); err != nil {
		return fmt.Errorf("tags: %w", err)
	}
	if c.ExcludeTags, err = store.NormalizeTags(b.ExcludeTags); err != nil {
		return fmt.Errorf("exclude_tags: %w", err)
	}
	if store.HasAnyTag(c.Tags, c.ExcludeTags) {
		return errors.New("a tag cannot be both in tags and exclude_tags")
	}
	c.Enabled = b.Enabled == nil || *b.Enabled
	return nil
}

func (s *Server) listChannels(w http.ResponseWriter, r *http.Request) {
	cl, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	chs, err := s.Store.Channels(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]store.Channel, 0, len(chs))
	for _, c := range chs {
		// The channels of every team, and those of the caller's teams.
		if c.TeamID == nil || cl.sees(*c.TeamID) {
			out = append(out, maskChannel(c))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createChannel(w http.ResponseWriter, r *http.Request) {
	var b channelBody
	if !readJSON(w, r, maxChannelBody, &b) {
		return
	}
	c := &store.Channel{}
	if err := b.apply(c); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := notify.Validate(c); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.knownTeam(w, r, c.TeamID) {
		return
	}
	if err := s.Store.SaveChannel(r.Context(), c); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditChannel(r, c)
	writeJSON(w, http.StatusCreated, maskChannel(*c))
}

func (s *Server) loadChannel(w http.ResponseWriter, r *http.Request) *store.Channel {
	id, ok := pathID(w, r)
	if !ok {
		return nil
	}
	c, err := s.Store.ChannelByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "channel not found")
		return nil
	}
	if err != nil {
		s.internalError(w, r, err)
		return nil
	}
	return c
}

func (s *Server) updateChannel(w http.ResponseWriter, r *http.Request) {
	c := s.loadChannel(w, r)
	if c == nil {
		return
	}
	var b channelBody
	if !readJSON(w, r, maxChannelBody, &b) {
		return
	}
	if err := b.apply(c); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := notify.Validate(c); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.knownTeam(w, r, c.TeamID) {
		return
	}
	if err := s.Store.SaveChannel(r.Context(), c); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditChannel(r, c)
	writeJSON(w, http.StatusOK, maskChannel(*c))
}

func (s *Server) deleteChannel(w http.ResponseWriter, r *http.Request) {
	c := s.loadChannel(w, r)
	if c == nil {
		return
	}
	if err := s.Store.DeleteChannel(r.Context(), c.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "channel", c.ID, c.Name)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testChannel(w http.ResponseWriter, r *http.Request) {
	c := s.loadChannel(w, r)
	if c == nil {
		return
	}
	base := s.Monitor.Settings(r.Context()).PublicURL
	msg := notify.Message{Type: "test", Title: "Croncrow test notification", Text: "If you can read this, the channel works.", Time: time.Now().UTC(), ServerURL: base, Link: "/alerts"}
	if base != "" {
		msg.URL = base + "/alerts"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	err := s.Monitor.Sender.Send(ctx, c, msg)
	_ = s.Store.ChannelDelivered(r.Context(), c.ID, err)
	auditTarget(r, "channel", c.ID, c.Name)
	if err != nil {
		writeError(w, http.StatusBadGateway, s.publicDeliveryError(c.Name, err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- enrollment tokens ------------------------------------------------------------

// enrollmentScope is what the caller manages of enrollment tokens: the
// teams they are an admin of.
func (s *Server) enrollmentScope(w http.ResponseWriter, r *http.Request) (store.Scope, bool) {
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return store.Scope{}, false
	}
	if c.admin {
		return store.AllTeams(), true
	}
	return store.OnlyTeams(c.teamsWith(store.TeamAdmin)...), true
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.enrollmentScope(w, r)
	if !ok {
		return
	}
	toks, err := s.Store.EnrollmentTokens(r.Context(), sc)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	type dto struct {
		ID          int64      `json:"id"`
		Name        string     `json:"name"`
		TokenPrefix string     `json:"token_prefix"`
		CreatedAt   time.Time  `json:"created_at"`
		ExpiresAt   *time.Time `json:"expires_at"`
		LastUsedAt  *time.Time `json:"last_used_at"`
		UsedCount   int        `json:"used_count"`
		MaxUses     int        `json:"uses"` // hosts it may register, 0: no limit
		Revoked     bool       `json:"revoked"`
		Expired     bool       `json:"expired"`
		UsedUp      bool       `json:"used_up"`
		TeamID      int64      `json:"team_id"`
	}
	out := make([]dto, 0, len(toks))
	now := time.Now()
	for _, t := range toks {
		out = append(out, dto{ID: t.ID, Name: t.Name, TokenPrefix: t.Prefix, CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt,
			LastUsedAt: t.LastUsedAt, UsedCount: t.Uses, MaxUses: t.MaxUses, Revoked: t.RevokedAt != nil,
			Expired: t.ExpiresAt != nil && t.ExpiresAt.Before(now), UsedUp: t.MaxUses > 0 && t.Uses >= t.MaxUses, TeamID: t.TeamID})
	}
	writeJSON(w, http.StatusOK, out)
}

// InstallCommand builds the one-line agent install command. The token is
// passed in the environment, never on a command line (where any local
// user could read it in the process list): the shell sets CRONCROW_TOKEN
// for sudo only, and sudo keeps it for the installer. Every value is
// quoted for the shell.
func InstallCommand(base, token string) string {
	cmd := fmt.Sprintf("curl -fsSL %s | CRONCROW_TOKEN=%s sudo --preserve-env=CRONCROW_TOKEN sh -s -- --server %s",
		shellQuote(base+"/install.sh"), shellQuote(token), shellQuote(base))
	if strings.HasPrefix(base, "http://") {
		cmd += " --insecure"
	}
	return cmd
}

// WindowsInstallCommand is the PowerShell version of InstallCommand, run
// as an administrator. The token goes through the session's environment,
// never on the installer's command line; every value is quoted.
func WindowsInstallCommand(base, token string) string {
	cmd := fmt.Sprintf("$env:CRONCROW_TOKEN=%s; & ([scriptblock]::Create((irm %s))) -Server %s",
		psQuote(token), psQuote(base+"/install-windows.ps1"), psQuote(base))
	if strings.HasPrefix(base, "http://") {
		cmd += " -Insecure"
	}
	return cmd + "; Remove-Item Env:CRONCROW_TOKEN"
}

// psQuote quotes s as one PowerShell single-quoted string.
func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// shellQuote quotes s as one POSIX shell word.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name           string `json:"name"`
		ExpiresInHours *int   `json:"expires_in_hours"`
		Uses           *int   `json:"uses"`
		// TeamID: the team the hosts it registers join.
		TeamID *int64 `json:"team_id"`
	}
	if !readJSON(w, r, 4096, &body) {
		return
	}
	team, ok := s.newTeamID(w, r, body.TeamID, store.TeamAdmin)
	if !ok {
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = "Enrollment token"
	}
	if len(name) > 100 {
		writeError(w, http.StatusBadRequest, "name is too long")
		return
	}
	// Tokens expire (1 hour by default) and register one host by default.
	hours := 1
	if body.ExpiresInHours != nil {
		hours = *body.ExpiresInHours
	}
	if hours < 1 || hours > 24*365 {
		writeError(w, http.StatusBadRequest, "expires_in_hours must be between 1 and 8760")
		return
	}
	uses := 1
	if body.Uses != nil {
		uses = *body.Uses
	}
	if uses < 0 || uses > 10000 {
		writeError(w, http.StatusBadRequest, "uses must be between 0 (no limit) and 10000")
		return
	}
	expires := time.Now().Add(time.Duration(hours) * time.Hour).UTC()
	token := auth.Token("ccen_")
	t, err := s.Store.CreateEnrollmentToken(r.Context(), name, auth.HashToken(token), token[:9], &expires, uses, team)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "enrollment_token", t.ID, name)
	auditDetail(r, "expires in %d hours, uses: %d", hours, uses)
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": t.ID, "token": token, "install_command": InstallCommand(s.baseURL(r), token),
		"install_command_windows": WindowsInstallCommand(s.baseURL(r), token),
		"expires_at":              t.ExpiresAt, "uses": t.MaxUses, "team_id": t.TeamID,
	})
}

func (s *Server) revokeToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	t, err := s.Store.EnrollmentTokenByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "token not found")
		return
	}
	if !s.allow(w, r, t.TeamID, store.TeamAdmin, "token") {
		return
	}
	if err := s.Store.RevokeEnrollmentToken(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "token not found")
			return
		}
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- settings ---------------------------------------------------------------------

type settingsDTO struct {
	RetentionDays       int     `json:"retention_days"`
	DefaultGraceMinutes int     `json:"default_grace_minutes"`
	PublicURL           string  `json:"public_url"`
	SlowFactor          float64 `json:"slow_factor"`
	SMTPConfigured      bool    `json:"smtp_configured"`
	Version             string  `json:"version,omitempty"`
	// Weekly digest: when it is sent (read-write), when it will be next
	// and when it last was (read only).
	DigestWeekday    int        `json:"digest_weekday"`
	DigestHour       int        `json:"digest_hour"`
	DigestTimezone   string     `json:"digest_timezone"`
	DigestNextAt     time.Time  `json:"digest_next_at"`
	DigestLastSentAt *time.Time `json:"digest_last_sent_at"`
	// Audit log retention and scheduled backups.
	AuditRetentionDays  int        `json:"audit_retention_days"`
	BackupIntervalHours int        `json:"backup_interval_hours"`
	BackupKeep          int        `json:"backup_keep"`
	BackupLastAt        *time.Time `json:"backup_last_at"`
	BackupNextAt        *time.Time `json:"backup_next_at"`
	BackupError         string     `json:"backup_error"`
	// Require2FA: password accounts must set up two-factor authentication.
	Require2FA bool `json:"require_2fa"`
}

func (s *Server) settings(ctx context.Context) settingsDTO {
	st := s.Monitor.Settings(ctx)
	d := settingsDTO{RetentionDays: st.RetentionDays, DefaultGraceMinutes: int(st.DefaultGrace / time.Minute),
		PublicURL: st.PublicURL, SlowFactor: st.SlowFactor, SMTPConfigured: s.Config.SMTP.Enabled(),
		DigestWeekday: st.DigestWeekday, DigestHour: st.DigestHour, DigestTimezone: st.DigestZone().String(),
		DigestNextAt:       st.NextDigest(time.Now()).UTC(),
		AuditRetentionDays: st.AuditRetentionDays, BackupIntervalHours: st.BackupIntervalHours, BackupKeep: st.BackupKeep,
		Require2FA: st.Require2FA}
	if s.Backups != nil {
		b := s.Backups.State(time.Duration(st.BackupIntervalHours) * time.Hour)
		d.BackupLastAt, d.BackupNextAt, d.BackupError = b.LastAt, b.NextAt, b.LastError
	}
	if last := s.Monitor.LastDigest(ctx); !last.IsZero() {
		d.DigestLastSentAt = &last
	}
	return d
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.settings(r.Context()))
}

// settingsBody holds the settings PUT /api/settings and configuration
// imports change; a field left nil is kept.
type settingsBody struct {
	RetentionDays       *int     `json:"retention_days" yaml:"retention_days,omitempty"`
	DefaultGraceMinutes *int     `json:"default_grace_minutes" yaml:"default_grace_minutes,omitempty"`
	PublicURL           *string  `json:"public_url" yaml:"public_url,omitempty"`
	SlowFactor          *float64 `json:"slow_factor" yaml:"slow_factor,omitempty"`
	DigestWeekday       *int     `json:"digest_weekday" yaml:"digest_weekday,omitempty"`
	DigestHour          *int     `json:"digest_hour" yaml:"digest_hour,omitempty"`
	DigestTimezone      *string  `json:"digest_timezone" yaml:"digest_timezone,omitempty"`
	AuditRetentionDays  *int     `json:"audit_retention_days" yaml:"audit_retention_days,omitempty"`
	BackupIntervalHours *int     `json:"backup_interval_hours" yaml:"backup_interval_hours,omitempty"`
	BackupKeep          *int     `json:"backup_keep" yaml:"backup_keep,omitempty"`
	Require2FA          *bool    `json:"require_2fa" yaml:"require_2fa,omitempty"`
}

// validate checks the fields that are set, and normalizes the public URL
// and the time zone.
func (b *settingsBody) validate() error {
	if b.RetentionDays != nil && (*b.RetentionDays < 1 || *b.RetentionDays > 3650) {
		return errors.New("retention_days must be between 1 and 3650")
	}
	if b.DefaultGraceMinutes != nil && (*b.DefaultGraceMinutes < 0 || *b.DefaultGraceMinutes > 1440) {
		return errors.New("default_grace_minutes must be between 0 and 1440")
	}
	if b.PublicURL != nil {
		v := strings.TrimRight(strings.TrimSpace(*b.PublicURL), "/")
		if v != "" {
			u, err := url.Parse(v)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || !SafeURL(v) {
				return errors.New("public_url must be an http(s) URL made of letters, digits and . - _ ~ : / % only")
			}
		}
		*b.PublicURL = v
	}
	if b.SlowFactor != nil && !validSlowFactor(*b.SlowFactor) {
		return errors.New("slow_factor must be 0 (off) or between 1.5 and 100")
	}
	if b.DigestWeekday != nil && (*b.DigestWeekday < 0 || *b.DigestWeekday > 6) {
		return errors.New("digest_weekday must be between 0 (Sunday) and 6 (Saturday)")
	}
	if b.DigestHour != nil && (*b.DigestHour < 0 || *b.DigestHour > 23) {
		return errors.New("digest_hour must be between 0 and 23")
	}
	if b.AuditRetentionDays != nil && (*b.AuditRetentionDays < 1 || *b.AuditRetentionDays > 3650) {
		return errors.New("audit_retention_days must be between 1 and 3650")
	}
	if b.BackupIntervalHours != nil && (*b.BackupIntervalHours < 0 || *b.BackupIntervalHours > backup.MaxIntervalHours) {
		return errors.New("backup_interval_hours must be between 0 (off) and 168")
	}
	if b.BackupKeep != nil && (*b.BackupKeep < 1 || *b.BackupKeep > backup.MaxKeep) {
		return errors.New("backup_keep must be between 1 and 100")
	}
	if b.DigestTimezone != nil {
		v := strings.TrimSpace(*b.DigestTimezone)
		if v == "" || v == "Local" {
			v = "UTC"
		}
		if _, err := time.LoadLocation(v); err != nil || len(v) > 64 {
			return errors.New("digest_timezone must be an IANA time zone, like Europe/Paris")
		}
		*b.DigestTimezone = v
	}
	return nil
}

// setting is a stored setting: its key and its value.
type setting struct{ key, value string }

// values returns the settings to store, in a fixed order.
func (b *settingsBody) values() []setting {
	var out []setting
	add := func(key string, set bool, value func() string) {
		if set {
			out = append(out, setting{key, value()})
		}
	}
	itoa := func(v *int) func() string { return func() string { return strconv.Itoa(*v) } }
	add(monitor.KeyRetentionDays, b.RetentionDays != nil, itoa(b.RetentionDays))
	add(monitor.KeyDefaultGrace, b.DefaultGraceMinutes != nil, itoa(b.DefaultGraceMinutes))
	add(monitor.KeyPublicURL, b.PublicURL != nil, func() string { return *b.PublicURL })
	add(monitor.KeySlowFactor, b.SlowFactor != nil, func() string { return strconv.FormatFloat(*b.SlowFactor, 'f', -1, 64) })
	add(monitor.KeyDigestWeekday, b.DigestWeekday != nil, itoa(b.DigestWeekday))
	add(monitor.KeyDigestHour, b.DigestHour != nil, itoa(b.DigestHour))
	add(monitor.KeyDigestZone, b.DigestTimezone != nil, func() string { return *b.DigestTimezone })
	add(monitor.KeyAuditRetention, b.AuditRetentionDays != nil, itoa(b.AuditRetentionDays))
	add(monitor.KeyBackupInterval, b.BackupIntervalHours != nil, itoa(b.BackupIntervalHours))
	add(monitor.KeyBackupKeep, b.BackupKeep != nil, itoa(b.BackupKeep))
	add(monitor.KeyRequire2FA, b.Require2FA != nil, func() string { return strconv.FormatBool(*b.Require2FA) })
	return out
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var b settingsBody
	if !readJSON(w, r, 4096, &b) {
		return
	}
	if err := b.validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	if b.Require2FA != nil && *b.Require2FA && !s.Monitor.Settings(ctx).Require2FA {
		// The admin turning it on would be locked out of everything but
		// the setup on their next request: they set up theirs first.
		me := sessionFrom(ctx).user
		if tf, err := s.Store.TwoFactorOf(ctx, me.ID); err != nil {
			s.internalError(w, r, err)
			return
		} else if me.PasswordHash != "" && !tf.Enabled() {
			writeError(w, http.StatusConflict, "set up two-factor authentication on your own account first")
			return
		}
	}
	for _, v := range b.values() {
		if err := s.Store.SetSetting(ctx, v.key, v.value); err != nil {
			s.internalError(w, r, err)
			return
		}
		auditDetail(r, "%s: %s", v.key, orNone(v.value))
	}
	writeJSON(w, http.StatusOK, s.settings(ctx))
}

// orNone shows an empty value as "(none)" in the audit log.
func orNone(v string) string {
	if v == "" {
		return "(none)"
	}
	return v
}

// where says where a job runs: " on <host>", or that it is a push check.
func where(j *store.Job) string {
	if j.IsPush() {
		return " (push check)"
	}
	return " on " + j.Hostname
}

// auditChannel describes a saved channel for the audit log: its type,
// events and routing, never its configuration (it holds secrets).
func auditChannel(r *http.Request, c *store.Channel) {
	auditTarget(r, "channel", c.ID, c.Name)
	auditDetail(r, "type: %s, enabled: %t", c.Type, c.Enabled)
	auditDetail(r, "events: %s", strings.Join(c.Events, ", "))
	if len(c.Tags) > 0 || len(c.ExcludeTags) > 0 {
		auditDetail(r, "tags: %s; excluded: %s", strings.Join(c.Tags, ", "), strings.Join(c.ExcludeTags, ", "))
	}
}
