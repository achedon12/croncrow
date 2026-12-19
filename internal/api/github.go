package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/github"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/sshpoll"
	"github.com/achedon12/croncrow/internal/store"
)

// GitHub repositories: their scheduled workflows are jobs of the virtual
// "GitHub" host. Their access tokens are sealed with CRONCROW_SECRET_KEY
// and never leave the server: responses, logs and the audit log only ever
// show a hint (the token's kind and last four characters). Without the
// secret key, every route answers 409.

const githubOff = "GitHub repositories are turned off: set CRONCROW_SECRET_KEY to 32 random bytes (openssl rand -base64 32) and restart the server"

type githubRepoDTO struct {
	ID              int64  `json:"id"`
	Owner           string `json:"owner"`
	Name            string `json:"name"`
	FullName        string `json:"full_name"`
	HTMLURL         string `json:"html_url"`
	TokenHint       string `json:"token_hint"`
	IntervalSeconds int    `json:"interval_seconds"`
	DefaultBranch   string `json:"default_branch"`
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

func githubStatus(g *store.GitHubRepo) string {
	switch {
	case g.LastPollAt == nil:
		return "new"
	case g.LastError != "":
		return "error"
	}
	return "ok"
}

func (s *Server) toGitHubRepo(g *store.GitHubRepo) githubRepoDTO {
	return githubRepoDTO{
		ID: g.ID, Owner: g.Owner, Name: g.Name, FullName: g.FullName(),
		HTMLURL:   github.WebURL(s.Config.GitHubAPIURL) + "/" + g.FullName(),
		TokenHint: g.TokenHint, IntervalSeconds: g.IntervalSeconds, DefaultBranch: g.DefaultBranch, Status: githubStatus(g),
		LastPollAt: g.LastPollAt, LastSuccessAt: g.LastSuccessAt, LastError: g.LastError, LastWarning: g.LastWarning,
		LastDurationMs: g.LastDurationMs, NextPollAt: g.NextPollAt, Failures: g.Failures,
		RateLimitRemaining: g.RateLimitRemaining, RateLimitResetAt: g.RateLimitResetAt,
		Jobs: g.Jobs, CreatedAt: g.CreatedAt, TeamID: g.TeamID,
	}
}

// githubPoller returns the poller, nil when CRONCROW_SECRET_KEY is not
// set.
func (s *Server) githubPoller() *github.Poller {
	s.ghOnce.Do(func() {
		if s.Config.SecretKey == nil || s.Config.GitHubAPIURL == nil {
			return
		}
		sealer, err := sshpoll.NewSealerFor(s.Config.SecretKey, github.SealPurpose)
		if err != nil {
			s.Log.Error("GitHub repositories turned off", "err", err)
			return
		}
		allowPrivate := s.Config.GitHubAllowPrivate
		check := func(ip net.IP) error { return github.CheckIP(ip, allowPrivate) }
		if s.Config.githubCheckIP != nil {
			check = s.Config.githubCheckIP
		}
		s.gh = &github.Poller{Store: s.Store, Sealer: sealer, Client: github.NewClient(s.Config.GitHubAPIURL, check),
			Sink: githubSink{s}, Log: s.Log}
	})
	return s.gh
}

// RunGitHub polls the GitHub repositories until ctx is done; it returns at
// once when they are turned off.
func (s *Server) RunGitHub(ctx context.Context) {
	if p := s.githubPoller(); p != nil {
		p.Run(ctx)
	}
}

// githubOn answers 409 when GitHub repositories are turned off.
func (s *Server) githubOn(w http.ResponseWriter) (*github.Poller, bool) {
	p := s.githubPoller()
	if p == nil {
		writeError(w, http.StatusConflict, githubOff)
	}
	return p, p != nil
}

func (s *Server) listGitHubRepos(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.githubOn(w); !ok {
		return
	}
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	repos, err := s.Store.GitHubRepos(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]githubRepoDTO, 0, len(repos))
	for i := range repos {
		if c.sees(repos[i].TeamID) {
			out = append(out, s.toGitHubRepo(&repos[i]))
		}
	}
	writeJSON(w, http.StatusOK, paged[githubRepoDTO]{Items: out, Total: len(out)})
}

// githubRepo loads the repository of the path, if the caller's role in its
// team is at least need, answering 404 or 403 itself.
func (s *Server) githubRepo(w http.ResponseWriter, r *http.Request, need string) (*store.GitHubRepo, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	g, err := s.Store.GitHubRepoByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "GitHub repository not found")
		return nil, false
	}
	if !s.allow(w, r, g.TeamID, need, "GitHub repository") {
		return nil, false
	}
	return g, true
}

func (s *Server) getGitHubRepo(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.githubOn(w); !ok {
		return
	}
	if g, ok := s.githubRepo(w, r, store.TeamViewer); ok {
		writeJSON(w, http.StatusOK, s.toGitHubRepo(g))
	}
}

type githubRepoBody struct {
	Owner           *string `json:"owner"`
	Name            *string `json:"name"`
	Token           *string `json:"token"`
	IntervalSeconds *int    `json:"interval_seconds"`
	// TeamID: the repository's team (on a change: moves it, with its
	// jobs).
	TeamID *int64 `json:"team_id"`
}

var (
	githubOwner = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9_-]{0,38})$`)
	githubName  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	githubToken = regexp.MustCompile(`^[A-Za-z0-9_]{20,255}$`)
)

// tokenHint is what is shown of a token: its kind (the prefix GitHub gives
// its tokens, such as github_pat_ or ghp_) and its last four characters.
func tokenHint(token string) string {
	prefix := ""
	for _, p := range []string{"github_pat_", "ghp_", "gho_", "ghu_", "ghs_"} {
		if strings.HasPrefix(token, p) {
			prefix = p
			break
		}
	}
	return prefix + "…" + token[len(token)-4:]
}

// applyGitHubBody checks a body and applies it to g. The token, when the
// body sets one, comes back sealed into g.
func applyGitHubBody(p *github.Poller, b *githubRepoBody, g *store.GitHubRepo) error {
	if b.Owner != nil {
		g.Owner = strings.TrimSpace(*b.Owner)
	}
	if b.Name != nil {
		g.Name = strings.TrimSuffix(strings.TrimSpace(*b.Name), ".git")
	}
	if b.IntervalSeconds != nil {
		g.IntervalSeconds = *b.IntervalSeconds
	}
	if !githubOwner.MatchString(g.Owner) {
		return errors.New("owner: the account or organization, 1 to 39 letters, digits or -")
	}
	if !githubName.MatchString(g.Name) || g.Name == "." || g.Name == ".." {
		return errors.New("name: the repository's name, 1 to 100 letters, digits, . _ or -")
	}
	if g.IntervalSeconds < github.MinInterval || g.IntervalSeconds > github.MaxInterval {
		return fmt.Errorf("interval_seconds: %d to %d", github.MinInterval, github.MaxInterval)
	}
	if b.Token != nil {
		token := strings.TrimSpace(*b.Token)
		if !githubToken.MatchString(token) {
			return errors.New("token: a GitHub access token (github_pat_… or ghp_…)")
		}
		sealed, err := p.Sealer.Seal([]byte(token))
		if err != nil {
			return err
		}
		g.Token, g.TokenHint = sealed, tokenHint(token)
	} else if g.Token == nil {
		return errors.New("token: a fine-grained access token with read access to Actions and Contents is required")
	}
	return nil
}

// githubAudit fills the audit entry of a change of g; token says what
// happened to its token ("set", "replaced", "" for nothing). Only the
// token's hint is ever written.
func githubAudit(r *http.Request, g *store.GitHubRepo, token string) {
	auditTarget(r, "github_repo", g.ID, g.FullName())
	auditDetail(r, "every %d s, team %d", g.IntervalSeconds, g.TeamID)
	if token != "" {
		auditDetail(r, "token: %s (%s)", token, g.TokenHint)
	}
}

func (s *Server) createGitHubRepo(w http.ResponseWriter, r *http.Request) {
	p, ok := s.githubOn(w)
	if !ok {
		return
	}
	var b githubRepoBody
	if !readJSON(w, r, 8*1024, &b) {
		return
	}
	n, err := s.Store.CountGitHubRepos(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if n >= github.MaxRepos {
		writeError(w, http.StatusConflict, fmt.Sprintf("too many GitHub repositories (at most %d)", github.MaxRepos))
		return
	}
	team, ok := s.newTeamID(w, r, b.TeamID, store.TeamAdmin)
	if !ok {
		return
	}
	if b.Owner == nil || b.Name == nil || b.Token == nil {
		writeError(w, http.StatusBadRequest, "owner, name and token are required")
		return
	}
	g := &store.GitHubRepo{IntervalSeconds: github.DefaultInterval, TeamID: team}
	if err := applyGitHubBody(p, &b, g); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := s.Store.CreateGitHubRepo(r.Context(), g)
	if errors.Is(err, store.ErrRepoExists) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	githubAudit(r, created, "set")
	p.Kick()
	writeJSON(w, http.StatusCreated, s.toGitHubRepo(created))
}

func (s *Server) patchGitHubRepo(w http.ResponseWriter, r *http.Request) {
	p, ok := s.githubOn(w)
	if !ok {
		return
	}
	g, ok := s.githubRepo(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	var b githubRepoBody
	if !readJSON(w, r, 8*1024, &b) {
		return
	}
	if b.TeamID != nil && *b.TeamID != g.TeamID {
		// Moving it takes admin rights in the team it joins too.
		team, ok := s.newTeamID(w, r, b.TeamID, store.TeamAdmin)
		if !ok {
			return
		}
		g.TeamID = team
	}
	// The stored token was given for this repository: it never follows
	// the repository's name elsewhere.
	oldName := g.FullName()
	if err := applyGitHubBody(p, &b, g); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !strings.EqualFold(oldName, g.FullName()) && b.Token == nil {
		writeError(w, http.StatusBadRequest, "changing the repository needs a new token: give token with owner and name")
		return
	}
	err := s.Store.UpdateGitHubRepo(r.Context(), g)
	if errors.Is(err, store.ErrRepoExists) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		s.notFoundOr(w, r, err, "GitHub repository not found")
		return
	}
	if g, err = s.Store.GitHubRepoByID(r.Context(), g.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	token := ""
	if b.Token != nil {
		token = "replaced"
	}
	githubAudit(r, g, token)
	p.Kick()
	writeJSON(w, http.StatusOK, s.toGitHubRepo(g))
}

func (s *Server) deleteGitHubRepo(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.githubOn(w); !ok {
		return
	}
	g, ok := s.githubRepo(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	if err := s.Store.DeleteGitHubRepo(r.Context(), g.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "github_repo", g.ID, g.FullName())
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testGitHubRepo(w http.ResponseWriter, r *http.Request) {
	p, ok := s.githubOn(w)
	if !ok {
		return
	}
	g, ok := s.githubRepo(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	err := p.Test(r.Context(), g)
	if errors.Is(err, github.ErrBusy) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	res := struct {
		OK    bool          `json:"ok"`
		Error string        `json:"error,omitempty"`
		Repo  githubRepoDTO `json:"repo"`
	}{OK: err == nil, Repo: s.toGitHubRepo(g)}
	if err != nil {
		res.Error = sshpoll.Message(err)
	}
	auditTarget(r, "github_repo", g.ID, g.FullName())
	if res.OK {
		auditDetail(r, "access works")
	} else {
		auditDetail(r, "access failed: %s", res.Error)
	}
	writeJSON(w, http.StatusOK, res)
}

// githubInfo is where a job of a workflow comes from (job detail).
type githubInfo struct {
	RepoID      int64  `json:"repo_id"`
	Repository  string `json:"repository"`
	WorkflowID  int64  `json:"workflow_id"`
	Path        string `json:"path"`
	WorkflowURL string `json:"workflow_url"`
}

func (s *Server) githubJobInfo(ctx context.Context, j *store.Job) *githubInfo {
	w, err := s.Store.GitHubWorkflowOf(ctx, j.ID)
	if err != nil {
		return nil
	}
	info := &githubInfo{RepoID: w.RepoID, WorkflowID: w.WorkflowID, Path: w.Path, WorkflowURL: w.HTMLURL}
	if g, err := s.Store.GitHubRepoByID(ctx, w.RepoID); err == nil {
		info.Repository = g.FullName()
	}
	return info
}

// githubSink stores what polls find: the workflows' jobs, then their runs
// like an agent's.
type githubSink struct{ s *Server }

func (k githubSink) Apply(ctx context.Context, g *store.GitHubRepo, res *github.Result) error {
	s := k.s
	if err := s.Store.SyncGitHubJobs(ctx, g.ID, res.Jobs); err != nil {
		return err
	}
	if len(res.Runs) == 0 {
		return nil
	}
	hostID, err := s.Store.GitHubHostID(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	retention := s.Monitor.Settings(ctx).RetentionDays
	jobs := map[string]*store.Job{}
	for _, run := range res.Runs {
		ev := protocol.RunEvent{RunID: "gh-" + strconv.FormatInt(run.ID, 10), JobKey: run.JobKey, Source: store.SourceGitHub,
			StartedAt: run.StartedAt, EndedAt: run.EndedAt, ExitCode: run.ExitCode}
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
		// The runs of the first poll are history: nothing to report.
		// After that, a run that started or ended since the last
		// successful poll is news.
		if g.LastSuccessAt == nil || (!up.Created && !up.Finished) || !recent(run, *g.LastSuccessAt) {
			continue
		}
		if fresh, err := s.Store.JobByID(ctx, job.ID); err == nil {
			s.Monitor.OnRun(ctx, fresh, up)
		}
	}
	return nil
}

// recent reports whether a run started or ended after since (a minute of
// slack for the clocks).
func recent(run github.Run, since time.Time) bool {
	since = since.Add(-time.Minute)
	return run.StartedAt.After(since) || (run.EndedAt != nil && run.EndedAt.After(since))
}
