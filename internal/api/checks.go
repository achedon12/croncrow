package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/cronexpr"
	"github.com/achedon12/croncrow/internal/store"
)

// Bounds of a push check's settings.
const (
	minCheckPeriod  = 60              // seconds
	maxCheckPeriod  = 366 * 24 * 3600 // seconds
	maxCheckGrace   = 7 * 24 * 60     // minutes
	maxCheckNameLen = 100             // bytes
	maxChecks       = 1000            // per server
	pingPath        = "/ping/"        // + uuid
)

// checkDTO is what a job of type push adds (docs/api.md).
type checkDTO struct {
	// PingURL is only shown in a browser session: a read-only API token
	// must not be enough to send pings.
	PingURL        string     `json:"ping_url,omitempty"`
	PeriodSeconds  *int       `json:"period_seconds"`
	NextExpectedAt *time.Time `json:"next_expected_at"`
	Late           bool       `json:"late"`
}

// expectedAt is when a check's next ping is due: one period after the
// latest one, or the first slot of its schedule after it. Nil before the
// first ping.
func expectedAt(j *store.Job) *time.Time {
	if j.LastRunAt == nil {
		return nil
	}
	if j.PeriodSeconds != nil {
		t := j.LastRunAt.Add(time.Duration(*j.PeriodSeconds) * time.Second)
		return &t
	}
	sched, err := cronexpr.Parse(j.Schedule)
	if err != nil {
		return nil
	}
	t := sched.Next(j.LastRunAt.In(j.Zone()))
	if t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}

func (s *Server) checkInfo(r *http.Request, j *store.Job) *checkDTO {
	d := &checkDTO{PeriodSeconds: j.PeriodSeconds, NextExpectedAt: expectedAt(j)}
	if d.NextExpectedAt != nil && j.Status != store.JobMissed && j.Status != store.JobRunning {
		now := time.Now()
		d.Late = now.After(*d.NextExpectedAt) && !now.After(d.NextExpectedAt.Add(s.Monitor.Grace(r.Context(), j)))
	}
	d.PingURL = s.pingURL(r, j)
	return d
}

// pingURL is a check's ping URL for the caller, "" when they may not see
// it. The ping URL records runs: admins only, never a viewer or a token.
func (s *Server) pingURL(r *http.Request, j *store.Job) string {
	if sess := sessionFrom(r.Context()); sess != nil && sess.user.IsAdmin() {
		return s.baseURL(r) + pingPath + j.PushUUID
	}
	return ""
}

type checkBody struct {
	Name          *string         `json:"name"`
	PeriodSeconds json.RawMessage `json:"period_seconds"`
	Schedule      *string         `json:"schedule"`
	Timezone      *string         `json:"timezone"`
	GraceMinutes  *int            `json:"grace_minutes"`
	// TeamID: the team of a new check (optional when the caller edits
	// only one team).
	TeamID *int64 `json:"team_id"`
}

// apply validates the body over c (the current definition when editing).
func (b *checkBody) apply(c *store.PushCheck) error {
	if b.Name != nil {
		c.Name = cleanText(*b.Name, 1024)
	}
	if c.Name == "" || len(c.Name) > maxCheckNameLen {
		return errors.New("name is required (at most 100 characters)")
	}
	if b.Schedule != nil {
		c.Schedule = strings.Join(strings.Fields(*b.Schedule), " ")
		if c.Schedule != "" {
			c.PeriodSeconds = 0
		}
	}
	if len(b.PeriodSeconds) > 0 && string(b.PeriodSeconds) != "null" {
		var p int
		if err := json.Unmarshal(b.PeriodSeconds, &p); err != nil || p < minCheckPeriod || p > maxCheckPeriod {
			return errors.New("period_seconds must be between 60 and 31622400")
		}
		if b.Schedule != nil && c.Schedule != "" {
			return errors.New("give either period_seconds or schedule, not both")
		}
		c.PeriodSeconds, c.Schedule = p, ""
	}
	if b.Timezone != nil {
		c.Timezone = strings.TrimSpace(*b.Timezone)
	}
	switch {
	case c.PeriodSeconds > 0:
		c.Timezone = ""
	case c.Schedule == "":
		return errors.New("period_seconds or schedule is required")
	default:
		if len(c.Schedule) > 200 {
			return errors.New("schedule is too long")
		}
		sched, err := cronexpr.Parse(c.Schedule)
		if err != nil || sched.IsReboot() {
			return errors.New("schedule must be a cron expression (five fields or a @daily-style shortcut)")
		}
		if c.Timezone == "UTC" {
			c.Timezone = ""
		}
		if c.Timezone != "" {
			if len(c.Timezone) > 64 {
				return errors.New("unknown time zone")
			}
			if _, err := time.LoadLocation(c.Timezone); err != nil {
				return errors.New("unknown time zone")
			}
		}
	}
	if b.GraceMinutes != nil {
		if *b.GraceMinutes < 1 || *b.GraceMinutes > maxCheckGrace {
			return errors.New("grace_minutes must be between 1 and 10080")
		}
		c.GraceSeconds = *b.GraceMinutes * 60
	}
	return nil
}

func (s *Server) listChecks(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.teamParam(w, r)
	if !ok {
		return
	}
	jobs, err := s.Store.Jobs(r.Context(), store.JobFilter{Type: store.JobPush, Scope: sc})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]jobDTO, 0, len(jobs))
	for i := range jobs {
		out = append(out, s.toJob(r, &jobs[i], false))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createCheck(w http.ResponseWriter, r *http.Request) {
	var b checkBody
	if !readJSON(w, r, 4096, &b) {
		return
	}
	c := store.PushCheck{GraceSeconds: int(s.Monitor.Settings(r.Context()).DefaultGrace.Seconds())}
	if c.GraceSeconds < 60 {
		c.GraceSeconds = 60
	}
	if err := b.apply(&c); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	team, ok := s.newTeamID(w, r, b.TeamID, store.TeamEditor)
	if !ok {
		return
	}
	c.TeamID = team
	_, total, err := s.Store.JobsPage(r.Context(), store.JobFilter{Type: store.JobPush, Limit: 1})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if total >= maxChecks {
		writeError(w, http.StatusConflict, "too many push checks (at most 1000)")
		return
	}
	j, err := s.Store.CreatePushCheck(r.Context(), c)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "check", j.ID, j.Label())
	writeJSON(w, http.StatusCreated, s.toJob(r, j, true))
}

func (s *Server) loadCheck(w http.ResponseWriter, r *http.Request) *store.Job {
	j := s.loadJob(w, r, store.TeamEditor)
	if j != nil && !j.IsPush() {
		writeError(w, http.StatusNotFound, "push check not found")
		return nil
	}
	return j
}

func (s *Server) updateCheck(w http.ResponseWriter, r *http.Request) {
	j := s.loadCheck(w, r)
	if j == nil {
		return
	}
	var b checkBody
	if !readJSON(w, r, 4096, &b) {
		return
	}
	c := store.PushCheck{Name: j.Description, Schedule: j.Schedule, Timezone: j.Timezone, GraceSeconds: int(s.Monitor.Grace(r.Context(), j).Seconds())}
	if j.PeriodSeconds != nil {
		c.PeriodSeconds = *j.PeriodSeconds
	}
	if err := b.apply(&c); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Store.UpdatePushCheck(r.Context(), j.ID, c); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "check", j.ID, c.Name)
	s.writeJob(w, r, j.ID, http.StatusOK)
}

func (s *Server) writeJob(w http.ResponseWriter, r *http.Request, id int64, status int) {
	j, err := s.Store.JobByID(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, status, s.toJob(r, j, true))
}

func (s *Server) rotateCheck(w http.ResponseWriter, r *http.Request) {
	j := s.loadCheck(w, r)
	if j == nil {
		return
	}
	if err := s.Store.RotatePushUUID(r.Context(), j.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "check", j.ID, j.Label())
	s.writeJob(w, r, j.ID, http.StatusOK)
}

func (s *Server) deleteCheck(w http.ResponseWriter, r *http.Request) {
	j := s.loadCheck(w, r)
	if j == nil {
		return
	}
	if s.heldForApproval(w, r, store.ApprovalInput{TeamID: j.TeamID, Action: store.ApprovalDeleteJob, JobID: &j.ID, Target: j.Label()}, []int64{j.TeamID}) {
		return
	}
	if err := s.Store.DeletePushCheck(r.Context(), j.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "check", j.ID, j.Label())
	w.WriteHeader(http.StatusNoContent)
}

// lintSchedule returns the hints about a cron schedule being typed, for
// the push check form (the jobs carry theirs in schedule_warnings).
func (s *Server) lintSchedule(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	expr := strings.Join(strings.Fields(q.Get("schedule")), " ")
	tz := strings.TrimSpace(q.Get("timezone"))
	if len(expr) > 200 {
		writeError(w, http.StatusBadRequest, "schedule is too long")
		return
	}
	if sched, err := cronexpr.Parse(expr); err != nil || sched.IsReboot() {
		writeError(w, http.StatusBadRequest, "schedule must be a cron expression (five fields or a @daily-style shortcut)")
		return
	}
	loc := time.UTC
	if tz != "" {
		l, err := time.LoadLocation(tz)
		if err != nil || len(tz) > 64 {
			writeError(w, http.StatusBadRequest, "unknown time zone")
			return
		}
		loc = l
	}
	out := []cronexpr.Warning{}
	out = append(out, cronexpr.Lint(expr, cronexpr.LintOptions{Location: loc})...)
	writeJSON(w, http.StatusOK, map[string]any{"schedule_warnings": out})
}
