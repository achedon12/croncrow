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

	"github.com/achedon12/croncrow/internal/gitea"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/sshpoll"
	"github.com/achedon12/croncrow/internal/store"
)

// Gitea and Forgejo repositories: the crons of their scheduled workflows
// are jobs of the virtual "Gitea" host. Each repository names the forge
// it lives on (https only, public addresses only unless
// CRONCROW_GITEA_ALLOW_PRIVATE is set). Its access token is sealed with
// CRONCROW_SECRET_KEY together with that address: it never leaves the
// server, is only ever sent to that forge, and a new address or another
// repository needs a new token. Responses, logs and the audit log only
// ever show a hint. Without the secret key, every route answers 409.

const giteaOff = "Gitea and Forgejo repositories are turned off: set CRONCROW_SECRET_KEY to 32 random bytes (openssl rand -base64 32) and restart the server"

type giteaRepoDTO struct {
	ID      int64  `json:"id"`
	BaseURL string `json:"base_url"`
	Flavour string `json:"flavour"`
	Owner   string `json:"owner"`
	Name    string `json:"name"`
	// FullName is owner/name, Label the forge's host then owner/name.
	FullName        string `json:"full_name"`
	Label           string `json:"label"`
	WebURL          string `json:"web_url"`
	TokenHint       string `json:"token_hint"`
	IntervalSeconds int    `json:"interval_seconds"`
	DefaultBranch   string `json:"default_branch"`
	// Status: new (never polled), ok or error.
	Status         string     `json:"status"`
	LastPollAt     *time.Time `json:"last_poll_at"`
	LastSuccessAt  *time.Time `json:"last_success_at"`
	LastError      string     `json:"last_error"`
	LastWarning    string     `json:"last_warning"`
	LastDurationMs *int64     `json:"last_duration_ms"`
	NextPollAt     *time.Time `json:"next_poll_at"`
	Failures       int        `json:"failures"`
	Jobs           int        `json:"jobs"`
	CreatedAt      time.Time  `json:"created_at"`
	TeamID         int64      `json:"team_id"`
}

func giteaStatus(g *store.GiteaRepo) string {
	switch {
	case g.LastPollAt == nil:
		return "new"
	case g.LastError != "":
		return "error"
	}
	return "ok"
}

func toGiteaRepo(g *store.GiteaRepo) giteaRepoDTO {
	web := g.WebURL
	if web == "" {
		web = gitea.RepoURL(g.BaseURL, g.Owner, g.Name)
	}
	return giteaRepoDTO{
		ID: g.ID, BaseURL: g.BaseURL, Flavour: g.Flavour, Owner: g.Owner, Name: g.Name, FullName: g.FullName(), Label: g.Label(),
		WebURL: web, TokenHint: g.TokenHint, IntervalSeconds: g.IntervalSeconds, DefaultBranch: g.DefaultBranch, Status: giteaStatus(g),
		LastPollAt: g.LastPollAt, LastSuccessAt: g.LastSuccessAt, LastError: g.LastError, LastWarning: g.LastWarning,
		LastDurationMs: g.LastDurationMs, NextPollAt: g.NextPollAt, Failures: g.Failures,
		Jobs: g.Jobs, CreatedAt: g.CreatedAt, TeamID: g.TeamID,
	}
}

// giteaPoller returns the poller, nil when CRONCROW_SECRET_KEY is not set.
func (s *Server) giteaPoller() *gitea.Poller {
	s.gtOnce.Do(func() {
		if s.Config.SecretKey == nil {
			return
		}
		sealer, err := sshpoll.NewSealerFor(s.Config.SecretKey, gitea.SealPurpose)
		if err != nil {
			s.Log.Error("Gitea repositories turned off", "err", err)
			return
		}
		policy := netguard.Policy{AllowPrivate: s.Config.GiteaAllowPrivate, AllowLoopback: s.Config.giteaLoopback}
		s.gt = &gitea.Poller{Store: s.Store, Sealer: sealer, Client: gitea.NewClient(policy, s.Config.giteaTLS),
			Sink: giteaSink{s}, Log: s.Log}
	})
	return s.gt
}

// RunGitea polls the Gitea and Forgejo repositories until ctx is done; it
// returns at once when they are turned off.
func (s *Server) RunGitea(ctx context.Context) {
	if p := s.giteaPoller(); p != nil {
		p.Run(ctx)
	}
}

// giteaOn answers 409 when Gitea repositories are turned off.
func (s *Server) giteaOn(w http.ResponseWriter) (*gitea.Poller, bool) {
	p := s.giteaPoller()
	if p == nil {
		writeError(w, http.StatusConflict, giteaOff)
	}
	return p, p != nil
}

func (s *Server) listGiteaRepos(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.giteaOn(w); !ok {
		return
	}
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	repos, err := s.Store.GiteaRepos(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]giteaRepoDTO, 0, len(repos))
	for i := range repos {
		if c.sees(repos[i].TeamID) {
			out = append(out, toGiteaRepo(&repos[i]))
		}
	}
	writeJSON(w, http.StatusOK, paged[giteaRepoDTO]{Items: out, Total: len(out)})
}

// giteaRepo loads the repository of the path, if the caller's role in
// its team is at least need, answering 404 or 403 itself.
func (s *Server) giteaRepo(w http.ResponseWriter, r *http.Request, need string) (*store.GiteaRepo, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	g, err := s.Store.GiteaRepoByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "Gitea repository not found")
		return nil, false
	}
	if !s.allow(w, r, g.TeamID, need, "Gitea repository") {
		return nil, false
	}
	return g, true
}

func (s *Server) getGiteaRepo(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.giteaOn(w); !ok {
		return
	}
	if g, ok := s.giteaRepo(w, r, store.TeamViewer); ok {
		writeJSON(w, http.StatusOK, toGiteaRepo(g))
	}
}

type giteaRepoBody struct {
	BaseURL *string `json:"base_url"`
	// Flavour: gitea (when left out on creation) or forgejo.
	Flavour         *string `json:"flavour"`
	Owner           *string `json:"owner"`
	Name            *string `json:"name"`
	Token           *string `json:"token"`
	IntervalSeconds *int    `json:"interval_seconds"`
	// TeamID: the repository's team (on a change: moves it, with its
	// jobs).
	TeamID *int64 `json:"team_id"`
}

// giteaToken is what Gitea and Forgejo access tokens look like (40
// hexadecimal characters today), with room for other formats.
var giteaToken = regexp.MustCompile(`^[A-Za-z0-9_.\-]{20,255}$`)

// giteaTokenHint is what is shown of a token: its last four characters.
func giteaTokenHint(token string) string { return "…" + token[len(token)-4:] }

// applyGiteaBody checks a body and applies it to g. The token, when the
// body sets one, comes back sealed into g with the repository's address. A
// change of address or repository without a new token is refused: a token
// is only ever used for what it was given for.
func applyGiteaBody(gp *gitea.Poller, b *giteaRepoBody, g *store.GiteaRepo) error {
	oldBase, oldOwner, oldName := g.BaseURL, g.Owner, g.Name
	if b.BaseURL != nil {
		u, err := gitea.ParseBaseURL(*b.BaseURL)
		if err != nil {
			return fmt.Errorf("base_url: %w", err)
		}
		g.BaseURL = u.String()
	}
	if b.Flavour != nil {
		g.Flavour = strings.ToLower(strings.TrimSpace(*b.Flavour))
	}
	if b.Owner != nil {
		g.Owner = strings.TrimSpace(*b.Owner)
	}
	if b.Name != nil {
		g.Name = strings.TrimSuffix(strings.TrimSpace(*b.Name), ".git")
	}
	if b.IntervalSeconds != nil {
		g.IntervalSeconds = *b.IntervalSeconds
	}
	if !gitea.ValidFlavour(g.Flavour) {
		return errors.New("flavour: gitea or forgejo")
	}
	if !gitea.ValidOwner(g.Owner) || !gitea.ValidName(g.Name) {
		return errors.New("owner and name: the repository's owner (a user or an organization) and name, such as acme and backups")
	}
	if g.IntervalSeconds < gitea.MinInterval || g.IntervalSeconds > gitea.MaxInterval {
		return fmt.Errorf("interval_seconds: %d to %d", gitea.MinInterval, gitea.MaxInterval)
	}
	if b.Token == nil {
		if g.Token == nil {
			return errors.New("token: an access token with the read:repository scope is required")
		}
		if !netguard.SameTarget(oldBase, g.BaseURL) || !strings.EqualFold(oldOwner, g.Owner) || !strings.EqualFold(oldName, g.Name) {
			return errors.New("changing the forge or the repository needs a new token: give token with base_url, owner and name")
		}
		return nil
	}
	token := strings.TrimSpace(*b.Token)
	if !giteaToken.MatchString(token) {
		return errors.New("token: a Gitea or Forgejo access token with the read:repository scope")
	}
	sealed, err := gitea.SealToken(gp.Sealer, g.BaseURL, token)
	if err != nil {
		return err
	}
	g.Token, g.TokenHint = sealed, giteaTokenHint(token)
	return nil
}

// giteaAudit fills the audit entry of a change of g; token says what
// happened to its token ("set", "replaced", "" for nothing). Only the
// token's hint is ever written.
func giteaAudit(r *http.Request, g *store.GiteaRepo, token string) {
	auditTarget(r, "gitea_repo", g.ID, g.Label())
	auditDetail(r, "%s, every %d s, team %d", g.Flavour, g.IntervalSeconds, g.TeamID)
	if token != "" {
		auditDetail(r, "token: %s (%s)", token, g.TokenHint)
	}
}

func (s *Server) createGiteaRepo(w http.ResponseWriter, r *http.Request) {
	gp, ok := s.giteaOn(w)
	if !ok {
		return
	}
	var b giteaRepoBody
	if !readJSON(w, r, 8*1024, &b) {
		return
	}
	n, err := s.Store.CountGiteaRepos(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if n >= gitea.MaxRepos {
		writeError(w, http.StatusConflict, fmt.Sprintf("too many Gitea and Forgejo repositories (at most %d)", gitea.MaxRepos))
		return
	}
	team, ok := s.newTeamID(w, r, b.TeamID, store.TeamAdmin)
	if !ok {
		return
	}
	if b.BaseURL == nil || b.Owner == nil || b.Name == nil || b.Token == nil {
		writeError(w, http.StatusBadRequest, "base_url, owner, name and token are required")
		return
	}
	g := &store.GiteaRepo{Flavour: store.FlavourGitea, IntervalSeconds: gitea.DefaultInterval, TeamID: team}
	if err := applyGiteaBody(gp, &b, g); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := s.Store.CreateGiteaRepo(r.Context(), g)
	if errors.Is(err, store.ErrRepoExists) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	giteaAudit(r, created, "set")
	gp.Kick()
	writeJSON(w, http.StatusCreated, toGiteaRepo(created))
}

func (s *Server) patchGiteaRepo(w http.ResponseWriter, r *http.Request) {
	gp, ok := s.giteaOn(w)
	if !ok {
		return
	}
	g, ok := s.giteaRepo(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	var b giteaRepoBody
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
	if err := applyGiteaBody(gp, &b, g); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	err := s.Store.UpdateGiteaRepo(r.Context(), g)
	if errors.Is(err, store.ErrRepoExists) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		s.notFoundOr(w, r, err, "Gitea repository not found")
		return
	}
	if g, err = s.Store.GiteaRepoByID(r.Context(), g.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	token := ""
	if b.Token != nil {
		token = "replaced"
	}
	giteaAudit(r, g, token)
	gp.Kick()
	writeJSON(w, http.StatusOK, toGiteaRepo(g))
}

func (s *Server) deleteGiteaRepo(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.giteaOn(w); !ok {
		return
	}
	g, ok := s.giteaRepo(w, r, store.TeamAdmin)
	if !ok || s.heldSourceDeletion(w, r, store.SourceGiteaRepo, g.ID, g.TeamID, g.Label()) {
		return
	}
	if err := s.Store.DeleteGiteaRepo(r.Context(), g.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "gitea_repo", g.ID, g.Label())
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testGiteaRepo(w http.ResponseWriter, r *http.Request) {
	gp, ok := s.giteaOn(w)
	if !ok {
		return
	}
	g, ok := s.giteaRepo(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	err := gp.Test(r.Context(), g)
	if errors.Is(err, gitea.ErrBusy) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	res := struct {
		OK    bool         `json:"ok"`
		Error string       `json:"error,omitempty"`
		Repo  giteaRepoDTO `json:"repo"`
	}{OK: err == nil, Repo: toGiteaRepo(g)}
	if err != nil {
		res.Error = sshpoll.Message(err)
	}
	auditTarget(r, "gitea_repo", g.ID, g.Label())
	if res.OK {
		auditDetail(r, "access works")
	} else {
		auditDetail(r, "access failed: %s", res.Error)
	}
	writeJSON(w, http.StatusOK, res)
}

// giteaInfo is where a job of a Gitea or Forgejo workflow comes from (job
// detail).
type giteaInfo struct {
	RepoID   int64  `json:"repo_id"`
	Repo     string `json:"repo"`
	RepoURL  string `json:"repo_url"`
	Flavour  string `json:"flavour"`
	Path     string `json:"path"`
	FileURL  string `json:"file_url"`
	Workflow string `json:"workflow"`
}

func (s *Server) giteaJobInfo(ctx context.Context, j *store.Job) *giteaInfo {
	wf, err := s.Store.GiteaWorkflowOf(ctx, j.ID)
	if err != nil {
		return nil
	}
	info := &giteaInfo{RepoID: wf.RepoID, Path: wf.Path, FileURL: wf.HTMLURL}
	if g, err := s.Store.GiteaRepoByID(ctx, wf.RepoID); err == nil {
		dto := toGiteaRepo(g)
		info.Repo, info.RepoURL, info.Flavour = dto.Label, dto.WebURL, dto.Flavour
		info.Workflow = strings.TrimPrefix(j.Description, g.FullName()+": ")
	}
	return info
}

// giteaSink stores what polls find: the workflows' jobs, then their runs,
// like an agent's.
type giteaSink struct{ s *Server }

func (k giteaSink) Apply(ctx context.Context, g *store.GiteaRepo, res *gitea.Result) error {
	s := k.s
	if err := s.Store.SyncGiteaJobs(ctx, g.ID, res.Jobs); err != nil {
		return err
	}
	if len(res.Runs) == 0 {
		return nil
	}
	hostID, err := s.Store.GiteaHostID(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	retention := s.Monitor.Settings(ctx).RetentionDays
	jobs := map[string]*store.Job{}
	for _, run := range res.Runs {
		// Run ids are unique within a forge: the repository's id keeps
		// those of two forges apart.
		ev := protocol.RunEvent{RunID: "gt-" + strconv.FormatInt(g.ID, 10) + "-" + strconv.FormatInt(run.ID, 10), JobKey: run.JobKey,
			Source: store.SourceGitea, StartedAt: run.StartedAt, EndedAt: run.EndedAt, ExitCode: run.ExitCode}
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
		// After that, one that started or ended since the last
		// successful poll is news.
		if g.LastSuccessAt == nil || (!up.Created && !up.Finished) || !recentRun(run.StartedAt, run.EndedAt, *g.LastSuccessAt) {
			continue
		}
		if fresh, err := s.Store.JobByID(ctx, job.ID); err == nil {
			s.Monitor.OnRun(ctx, fresh, up)
		}
	}
	return nil
}
