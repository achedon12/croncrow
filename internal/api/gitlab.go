package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/gitlab"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/sshpoll"
	"github.com/achedon12/croncrow/internal/store"
)

// GitLab projects: their pipeline schedules are jobs of the virtual
// "GitLab" host. Each project names the GitLab it lives on (gitlab.com or
// a self-hosted one, https only, public addresses only unless
// CRONCROW_GITLAB_ALLOW_PRIVATE is set). Its access token is sealed with
// CRONCROW_SECRET_KEY together with that address: it never leaves the
// server, is only ever sent to that GitLab, and a new address needs a new
// token. Responses, logs and the audit log only ever show a hint. Without
// the secret key, every route answers 409.

const gitlabOff = "GitLab projects are turned off: set CRONCROW_SECRET_KEY to 32 random bytes (openssl rand -base64 32) and restart the server"

type gitlabProjectDTO struct {
	ID              int64  `json:"id"`
	BaseURL         string `json:"base_url"`
	Path            string `json:"path"`
	Name            string `json:"name"`
	WebURL          string `json:"web_url"`
	TokenHint       string `json:"token_hint"`
	IntervalSeconds int    `json:"interval_seconds"`
	// Status: new (never polled), ok or error.
	Status             string     `json:"status"`
	LastPollAt         *time.Time `json:"last_poll_at"`
	LastSuccessAt      *time.Time `json:"last_success_at"`
	LastError          string     `json:"last_error"`
	LastWarning        string     `json:"last_warning"`
	LastDurationMs     *int64     `json:"last_duration_ms"`
	NextPollAt         *time.Time `json:"next_poll_at"`
	Failures           int        `json:"failures"`
	RateLimitRemaining *int       `json:"rate_limit_remaining"`
	RateLimitResetAt   *time.Time `json:"rate_limit_reset_at"`
	Jobs               int        `json:"jobs"`
	CreatedAt          time.Time  `json:"created_at"`
	TeamID             int64      `json:"team_id"`
}

func gitlabStatus(p *store.GitLabProject) string {
	switch {
	case p.LastPollAt == nil:
		return "new"
	case p.LastError != "":
		return "error"
	}
	return "ok"
}

func toGitLabProject(p *store.GitLabProject) gitlabProjectDTO {
	web := p.WebURL
	if web == "" {
		web = gitlab.ProjectURL(p.BaseURL, p.Path)
	}
	return gitlabProjectDTO{
		ID: p.ID, BaseURL: p.BaseURL, Path: p.Path, Name: p.Name(), WebURL: web,
		TokenHint: p.TokenHint, IntervalSeconds: p.IntervalSeconds, Status: gitlabStatus(p),
		LastPollAt: p.LastPollAt, LastSuccessAt: p.LastSuccessAt, LastError: p.LastError, LastWarning: p.LastWarning,
		LastDurationMs: p.LastDurationMs, NextPollAt: p.NextPollAt, Failures: p.Failures,
		RateLimitRemaining: p.RateLimitRemaining, RateLimitResetAt: p.RateLimitResetAt,
		Jobs: p.Jobs, CreatedAt: p.CreatedAt, TeamID: p.TeamID,
	}
}

// gitlabPoller returns the poller, nil when CRONCROW_SECRET_KEY is not
// set.
func (s *Server) gitlabPoller() *gitlab.Poller {
	s.glOnce.Do(func() {
		if s.Config.SecretKey == nil {
			return
		}
		sealer, err := sshpoll.NewSealerFor(s.Config.SecretKey, gitlab.SealPurpose)
		if err != nil {
			s.Log.Error("GitLab projects turned off", "err", err)
			return
		}
		policy := netguard.Policy{AllowPrivate: s.Config.GitLabAllowPrivate, AllowLoopback: s.Config.gitlabLoopback}
		s.gl = &gitlab.Poller{Store: s.Store, Sealer: sealer, Client: gitlab.NewClient(policy, s.Config.gitlabTLS),
			Sink: gitlabSink{s}, Log: s.Log}
	})
	return s.gl
}

// RunGitLab polls the GitLab projects until ctx is done; it returns at once
// when they are turned off.
func (s *Server) RunGitLab(ctx context.Context) {
	if p := s.gitlabPoller(); p != nil {
		p.Run(ctx)
	}
}

// gitlabOn answers 409 when GitLab projects are turned off.
func (s *Server) gitlabOn(w http.ResponseWriter) (*gitlab.Poller, bool) {
	p := s.gitlabPoller()
	if p == nil {
		writeError(w, http.StatusConflict, gitlabOff)
	}
	return p, p != nil
}

func (s *Server) listGitLabProjects(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gitlabOn(w); !ok {
		return
	}
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	projects, err := s.Store.GitLabProjects(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]gitlabProjectDTO, 0, len(projects))
	for i := range projects {
		if c.sees(projects[i].TeamID) {
			out = append(out, toGitLabProject(&projects[i]))
		}
	}
	writeJSON(w, http.StatusOK, paged[gitlabProjectDTO]{Items: out, Total: len(out)})
}

// gitlabProject loads the project of the path, if the caller's role in
// its team is at least need, answering 404 or 403 itself.
func (s *Server) gitlabProject(w http.ResponseWriter, r *http.Request, need string) (*store.GitLabProject, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	p, err := s.Store.GitLabProjectByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "GitLab project not found")
		return nil, false
	}
	if !s.allow(w, r, p.TeamID, need, "GitLab project") {
		return nil, false
	}
	return p, true
}

func (s *Server) getGitLabProject(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gitlabOn(w); !ok {
		return
	}
	if p, ok := s.gitlabProject(w, r, store.TeamViewer); ok {
		writeJSON(w, http.StatusOK, toGitLabProject(p))
	}
}

type gitlabProjectBody struct {
	// BaseURL: the GitLab's address (https://gitlab.com when left out on
	// creation).
	BaseURL         *string `json:"base_url"`
	Path            *string `json:"path"`
	Token           *string `json:"token"`
	IntervalSeconds *int    `json:"interval_seconds"`
	// TeamID: the project's team (on a change: moves it, with its jobs).
	TeamID *int64 `json:"team_id"`
}

// gitlabToken is what GitLab access tokens look like: glpat-…, gldt-…,
// glptt-… or older tokens without a prefix.
var gitlabToken = regexp.MustCompile(`^[A-Za-z0-9_.\-]{20,255}$`)

// gitlabTokenHint is what is shown of a token: its kind (the prefix GitLab
// gives its tokens, such as glpat-) and its last four characters.
func gitlabTokenHint(token string) string {
	prefix := ""
	for _, p := range []string{"glpat-", "gldt-", "glptt-", "glcbt-", "gloas-", "glsoat-"} {
		if strings.HasPrefix(token, p) {
			prefix = p
			break
		}
	}
	return prefix + "…" + token[len(token)-4:]
}

// applyGitLabBody checks a body and applies it to p. The token, when the
// body sets one, comes back sealed into p with the project's address. A
// change of address or path without a new token is refused: a token is
// only ever used for what it was given for.
func applyGitLabBody(gp *gitlab.Poller, b *gitlabProjectBody, p *store.GitLabProject) error {
	oldBase, oldPath := p.BaseURL, p.Path
	if b.BaseURL != nil {
		u, err := gitlab.ParseBaseURL(*b.BaseURL)
		if err != nil {
			return fmt.Errorf("base_url: %w", err)
		}
		p.BaseURL = u.String()
	}
	if b.Path != nil {
		p.Path = strings.TrimSuffix(strings.Trim(strings.TrimSpace(*b.Path), "/"), ".git")
	}
	if b.IntervalSeconds != nil {
		p.IntervalSeconds = *b.IntervalSeconds
	}
	if !gitlab.ValidPath(p.Path) {
		return errors.New("path: the project's full path, such as group/project or group/subgroup/project")
	}
	if p.IntervalSeconds < gitlab.MinInterval || p.IntervalSeconds > gitlab.MaxInterval {
		return fmt.Errorf("interval_seconds: %d to %d", gitlab.MinInterval, gitlab.MaxInterval)
	}
	if b.Token == nil {
		if p.Token == nil {
			return errors.New("token: an access token with the read_api scope is required")
		}
		if !netguard.SameTarget(oldBase, p.BaseURL) || !strings.EqualFold(oldPath, p.Path) {
			return errors.New("changing the GitLab or the project needs a new token: give token with base_url and path")
		}
		return nil
	}
	token := strings.TrimSpace(*b.Token)
	if !gitlabToken.MatchString(token) {
		return errors.New("token: a GitLab access token (glpat-…) with the read_api scope")
	}
	sealed, err := gitlab.SealToken(gp.Sealer, p.BaseURL, token)
	if err != nil {
		return err
	}
	p.Token, p.TokenHint = sealed, gitlabTokenHint(token)
	return nil
}

// gitlabAudit fills the audit entry of a change of p; token says what
// happened to its token ("set", "replaced", "" for nothing). Only the
// token's hint is ever written.
func gitlabAudit(r *http.Request, p *store.GitLabProject, token string) {
	auditTarget(r, "gitlab_project", p.ID, p.Name())
	auditDetail(r, "%s, every %d s, team %d", p.BaseURL, p.IntervalSeconds, p.TeamID)
	if token != "" {
		auditDetail(r, "token: %s (%s)", token, p.TokenHint)
	}
}

func (s *Server) createGitLabProject(w http.ResponseWriter, r *http.Request) {
	gp, ok := s.gitlabOn(w)
	if !ok {
		return
	}
	var b gitlabProjectBody
	if !readJSON(w, r, 8*1024, &b) {
		return
	}
	n, err := s.Store.CountGitLabProjects(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if n >= gitlab.MaxProjects {
		writeError(w, http.StatusConflict, fmt.Sprintf("too many GitLab projects (at most %d)", gitlab.MaxProjects))
		return
	}
	team, ok := s.newTeamID(w, r, b.TeamID, store.TeamAdmin)
	if !ok {
		return
	}
	if b.Path == nil || b.Token == nil {
		writeError(w, http.StatusBadRequest, "path and token are required")
		return
	}
	if b.BaseURL == nil {
		def := gitlab.DefaultBaseURL
		b.BaseURL = &def
	}
	p := &store.GitLabProject{IntervalSeconds: gitlab.DefaultInterval, TeamID: team}
	if err := applyGitLabBody(gp, &b, p); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := s.Store.CreateGitLabProject(r.Context(), p)
	if errors.Is(err, store.ErrProjectExists) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	gitlabAudit(r, created, "set")
	gp.Kick()
	writeJSON(w, http.StatusCreated, toGitLabProject(created))
}

func (s *Server) patchGitLabProject(w http.ResponseWriter, r *http.Request) {
	gp, ok := s.gitlabOn(w)
	if !ok {
		return
	}
	p, ok := s.gitlabProject(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	var b gitlabProjectBody
	if !readJSON(w, r, 8*1024, &b) {
		return
	}
	if b.TeamID != nil && *b.TeamID != p.TeamID {
		// Moving it takes admin rights in the team it joins too.
		team, ok := s.newTeamID(w, r, b.TeamID, store.TeamAdmin)
		if !ok {
			return
		}
		p.TeamID = team
	}
	if err := applyGitLabBody(gp, &b, p); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	err := s.Store.UpdateGitLabProject(r.Context(), p)
	if errors.Is(err, store.ErrProjectExists) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		s.notFoundOr(w, r, err, "GitLab project not found")
		return
	}
	if p, err = s.Store.GitLabProjectByID(r.Context(), p.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	token := ""
	if b.Token != nil {
		token = "replaced"
	}
	gitlabAudit(r, p, token)
	gp.Kick()
	writeJSON(w, http.StatusOK, toGitLabProject(p))
}

func (s *Server) deleteGitLabProject(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gitlabOn(w); !ok {
		return
	}
	p, ok := s.gitlabProject(w, r, store.TeamAdmin)
	if !ok || s.heldSourceDeletion(w, r, store.SourceGitLabProject, p.ID, p.TeamID, p.Name()) {
		return
	}
	if err := s.Store.DeleteGitLabProject(r.Context(), p.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "gitlab_project", p.ID, p.Name())
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testGitLabProject(w http.ResponseWriter, r *http.Request) {
	gp, ok := s.gitlabOn(w)
	if !ok {
		return
	}
	p, ok := s.gitlabProject(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	err := gp.Test(r.Context(), p)
	if errors.Is(err, gitlab.ErrBusy) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	res := struct {
		OK      bool             `json:"ok"`
		Error   string           `json:"error,omitempty"`
		Project gitlabProjectDTO `json:"project"`
	}{OK: err == nil, Project: toGitLabProject(p)}
	if err != nil {
		res.Error = sshpoll.Message(err)
	}
	auditTarget(r, "gitlab_project", p.ID, p.Name())
	if res.OK {
		auditDetail(r, "access works")
	} else {
		auditDetail(r, "access failed: %s", res.Error)
	}
	writeJSON(w, http.StatusOK, res)
}

// gitlabInfo is where a job of a pipeline schedule comes from (job
// detail).
type gitlabInfo struct {
	ProjectID   int64  `json:"project_id"`
	Project     string `json:"project"`
	ProjectURL  string `json:"project_url"`
	ScheduleID  int64  `json:"schedule_id"`
	Ref         string `json:"ref"`
	ScheduleURL string `json:"schedule_url"`
}

func (s *Server) gitlabJobInfo(ctx context.Context, j *store.Job) *gitlabInfo {
	sc, err := s.Store.GitLabScheduleOf(ctx, j.ID)
	if err != nil {
		return nil
	}
	info := &gitlabInfo{ProjectID: sc.ProjectID, ScheduleID: sc.ScheduleID, Ref: sc.Ref, ScheduleURL: sc.WebURL}
	if p, err := s.Store.GitLabProjectByID(ctx, sc.ProjectID); err == nil {
		dto := toGitLabProject(p)
		info.Project, info.ProjectURL = dto.Name, dto.WebURL
	}
	return info
}

// gitlabSink stores what polls find: the schedules' jobs, then their
// pipelines as runs, like an agent's.
type gitlabSink struct{ s *Server }

func (k gitlabSink) Apply(ctx context.Context, p *store.GitLabProject, res *gitlab.Result) error {
	s := k.s
	if err := s.Store.SyncGitLabJobs(ctx, p.ID, res.Jobs); err != nil {
		return err
	}
	if len(res.Runs) == 0 {
		return nil
	}
	hostID, err := s.Store.GitLabHostID(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	retention := s.Monitor.Settings(ctx).RetentionDays
	jobs := map[string]*store.Job{}
	for _, run := range res.Runs {
		// Pipeline ids are unique within a GitLab: the project's id
		// keeps those of two GitLabs apart.
		ev := protocol.RunEvent{RunID: "gl-" + strconv.FormatInt(p.ID, 10) + "-" + strconv.FormatInt(run.ID, 10), JobKey: run.JobKey,
			Source: store.SourceGitLab, StartedAt: run.StartedAt, EndedAt: run.EndedAt, ExitCode: run.ExitCode}
		if !runTimesOK(ev, now, retention) {
			continue
		}
		job, ok := jobs[run.JobKey]
		if !ok {
			j, err := s.Store.JobByKey(ctx, hostID, run.JobKey)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			jobs[run.JobKey], job = j, j
		}
		if job == nil {
			continue
		}
		opts := store.RunOptions{MaxOutput: s.Config.OutputLimitKB * 1024, Grace: s.Monitor.Grace(ctx, job), Now: now,
			MaxRunsPerHour: s.Config.MaxRunsPerJobHour}
		up, err := s.Store.ApplyRunEvent(ctx, hostID, job.ID, ev, opts)
		if errors.Is(err, store.ErrRunLimit) {
			continue
		}
		if err != nil {
			return err
		}
		if up.Created && run.URL != "" {
			if err := s.Store.SetRunExternalURL(ctx, up.Run.ID, run.URL); err != nil {
				return err
			}
		}
		// The pipelines of the first poll are history: nothing to
		// report. After that, one that started or ended since the last
		// successful poll is news.
		if p.LastSuccessAt == nil || (!up.Created && !up.Finished) || !recentRun(run.StartedAt, run.EndedAt, *p.LastSuccessAt) {
			continue
		}
		if fresh, err := s.Store.JobByID(ctx, job.ID); err == nil {
			s.Monitor.OnRun(ctx, fresh, up)
		}
	}
	return nil
}

// recentRun reports whether a run started or ended after since (a minute
// of slack for the clocks).
func recentRun(started time.Time, ended *time.Time, since time.Time) bool {
	since = since.Add(-time.Minute)
	return started.After(since) || (ended != nil && ended.After(since))
}
