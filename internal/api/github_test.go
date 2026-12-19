package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/github"
	"github.com/achedon12/croncrow/internal/github/githubtest"
	"github.com/achedon12/croncrow/internal/store"
)

const ghToken = "github_pat_11AAAAAAA0secretsecretsecret_abcdefghijklmnopqrstuvwxyz0123456789"

const ghNightly = `name: Nightly
on:
  schedule:
    - cron: "0 3 * * *"
jobs: {}
`

// useFakeGitHub points the server at a fake GitHub API, on loopback,
// which only tests may reach.
func useFakeGitHub(c *Config, f *githubtest.Server) {
	u, _ := url.Parse(f.URL)
	c.GitHubAPIURL = u
	c.githubCheckIP = func(ip net.IP) error {
		if ip.IsLoopback() {
			return nil
		}
		return github.CheckIP(ip, false)
	}
}

// newGitHubEnv is a server with the secret key, reading the fake GitHub
// API f (a repository named name of acme), and its log.
func newGitHubEnv(t *testing.T, name string) (*testEnv, *githubtest.Server, *syncBuffer) {
	t.Helper()
	f := githubtest.New(t, "acme", name, ghToken)
	start := time.Now().Add(-2 * time.Hour).UTC()
	f.SetWorkflows(
		githubtest.Workflow{ID: 11, Name: "Nightly", Path: ".github/workflows/nightly.yml", File: ghNightly},
		githubtest.Workflow{ID: 12, Name: "CI", Path: ".github/workflows/ci.yml", File: "on: [push]\n"},
	)
	f.SetRuns(githubtest.Run{ID: 901, WorkflowID: 11, Status: "completed", Conclusion: "failure", CreatedAt: start, UpdatedAt: start.Add(3 * time.Minute)})
	e := newEnvWith(t, func(c *Config) {
		c.SecretKey = bytes.Repeat([]byte{42}, 32)
		useFakeGitHub(c, f)
	})
	logs := &syncBuffer{}
	e.server.Log = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.setup()
	return e, f, logs
}

func TestGitHubOff(t *testing.T) {
	e := newEnv(t)
	e.setup()
	for _, r := range []resp{
		e.do("GET", "/api/github/repos", nil),
		e.do("GET", "/api/github/repos/1", nil),
		e.do("POST", "/api/github/repos", map[string]any{"owner": "acme", "name": "ops", "token": ghToken}),
		e.do("PATCH", "/api/github/repos/1", map[string]any{"interval_seconds": 600}),
		e.do("DELETE", "/api/github/repos/1", nil),
		e.do("POST", "/api/github/repos/1/test", nil),
	} {
		if r.status != 409 || !strings.Contains(string(r.body), "CRONCROW_SECRET_KEY") {
			t.Fatalf("%d %s", r.status, r.body)
		}
	}
}

func TestGitHubRepos(t *testing.T) {
	e, f, logs := newGitHubEnv(t, "ops")
	for _, body := range []map[string]any{
		{"owner": "acme", "name": "ops"},
		{"owner": "-acme", "name": "ops", "token": ghToken},
		{"owner": "acme", "name": "..", "token": ghToken},
		{"owner": "acme", "name": "ops", "token": "short"},
		{"owner": "acme", "name": "ops", "token": ghToken + "\nX-Evil: 1"},
		{"owner": "acme", "name": "ops", "token": ghToken, "interval_seconds": 30},
		{"owner": "acme", "name": "ops", "token": ghToken, "interval_seconds": 7200},
	} {
		if r := e.do("POST", "/api/github/repos", body); r.status != 400 {
			t.Errorf("%v: %d %s", body, r.status, r.body)
		}
	}
	r := e.do("POST", "/api/github/repos", map[string]any{"owner": "acme", "name": "ops.git", "token": " " + ghToken + " "})
	expect(t, r, 201)
	var g githubRepoDTO
	r.json(t, &g)
	if g.FullName != "acme/ops" || g.TokenHint != "github_pat_…6789" || g.IntervalSeconds != 300 || g.Status != "new" || g.TeamID != store.DefaultTeamID {
		t.Fatalf("repo = %+v", g)
	}
	if !strings.HasSuffix(g.HTMLURL, "/acme/ops") {
		t.Errorf("html_url %q", g.HTMLURL)
	}
	expect(t, e.do("POST", "/api/github/repos", map[string]any{"owner": "ACME", "name": "Ops", "token": ghToken}), 409)

	// The access test, then a poll.
	r = e.do("POST", "/api/github/repos/"+itoa(g.ID)+"/test", nil)
	expect(t, r, 200)
	if !strings.Contains(string(r.body), `"ok":true`) {
		t.Fatalf("test: %s", r.body)
	}
	e.server.githubPoller().Poll(t.Context(), g.ID)
	e.do("GET", "/api/github/repos/"+itoa(g.ID), nil).json(t, &g)
	if g.Status != "ok" || g.Jobs != 1 || g.DefaultBranch != "main" || g.NextPollAt == nil || g.RateLimitRemaining == nil {
		t.Fatalf("after a poll: %+v", g)
	}
	for _, req := range f.Requests() {
		if req.Auth != "Bearer "+ghToken {
			t.Fatalf("%s sent %q", req.Path, req.Auth)
		}
	}

	// The workflow is a job of the GitHub host, with its run.
	var jobs paged[jobDTO]
	e.do("GET", "/api/jobs?type=github", nil).json(t, &jobs)
	if len(jobs.Items) != 1 {
		t.Fatalf("jobs = %+v", jobs.Items)
	}
	j := jobs.Items[0]
	if j.Type != "github" || j.Label != "acme/ops: Nightly" || j.Hostname != "GitHub" || j.Schedule != "0 3 * * *" || j.Timezone != "UTC" ||
		j.GraceMinutes != 30 || j.GraceIsDefault || j.Status != store.JobFailing {
		t.Fatalf("job = %+v", j)
	}
	var detail jobDTO
	e.do("GET", "/api/jobs/"+itoa(j.ID), nil).json(t, &detail)
	if detail.GitHub == nil || detail.GitHub.Repository != "acme/ops" || detail.GitHub.Path != ".github/workflows/nightly.yml" ||
		detail.GitHub.WorkflowURL != "https://github.com/acme/ops/actions/workflows/nightly.yml" {
		t.Fatalf("github = %+v", detail.GitHub)
	}
	var runs paged[runDTO]
	e.do("GET", "/api/jobs/"+itoa(j.ID)+"/runs", nil).json(t, &runs)
	if len(runs.Items) != 1 || runs.Items[0].Source != "github" || runs.Items[0].Status != store.StatusFailed ||
		runs.Items[0].ExternalURL != "https://github.com/acme/ops/actions/runs/901" {
		t.Fatalf("runs = %+v", runs.Items)
	}
	// The runs of the first poll are history: no alert.
	if alerts := e.do("GET", "/api/alerts", nil); strings.Contains(string(alerts.body), "Nightly") {
		t.Fatalf("alert for history: %s", alerts.body)
	}
	// A new failed run after that is news.
	now := time.Now().UTC()
	f.SetRuns(githubtest.Run{ID: 902, WorkflowID: 11, Status: "completed", Conclusion: "timed_out", CreatedAt: now.Add(-time.Minute), UpdatedAt: now},
		githubtest.Run{ID: 901, WorkflowID: 11, Status: "completed", Conclusion: "failure", CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-2 * time.Hour)})
	e.server.githubPoller().Poll(t.Context(), g.ID)
	if alerts := e.do("GET", "/api/alerts", nil); !strings.Contains(string(alerts.body), "acme/ops: Nightly") || !strings.Contains(string(alerts.body), `"github":true`) {
		t.Fatalf("no alert for a new failure: %s", alerts.body)
	}
	// The calendar shows the workflow on the GitHub host.
	var cal calendarDTO
	e.do("GET", "/api/calendar?hours=168", nil).json(t, &cal)
	var gh *calendarHostDTO
	for i := range cal.Hosts {
		if cal.Hosts[i].GitHub {
			gh = &cal.Hosts[i]
		}
	}
	if gh == nil || gh.Hostname != "GitHub" || len(gh.Jobs) != 1 || len(gh.Jobs[0].Runs) != 7 || len(gh.Collisions) != 0 {
		t.Fatalf("calendar = %+v", cal.Hosts)
	}

	// The virtual host is not an agent host.
	hosts := e.do("GET", "/api/hosts", nil)
	if strings.Contains(string(hosts.body), `"GitHub"`) {
		t.Fatalf("hosts list: %s", hosts.body)
	}
	expect(t, e.do("GET", "/api/hosts/"+itoa(j.HostID), nil), 404)
	expect(t, e.do("DELETE", "/api/hosts/"+itoa(j.HostID), nil), 404)
	expect(t, e.do("PATCH", "/api/hosts/"+itoa(j.HostID), map[string]any{"tags": []string{"x"}}), 404)
	// A workflow's team is its repository's.
	expect(t, e.do("PATCH", "/api/jobs/"+itoa(j.ID), map[string]any{"team_id": store.DefaultTeamID}), 400)
	// Its grace period is editable like any job's.
	expect(t, e.do("PATCH", "/api/jobs/"+itoa(j.ID), map[string]any{"grace_minutes": 45}), 200)

	// A new token replaces the old; the interval changes.
	newToken := "ghp_" + strings.Repeat("z", 32) + "wxyz"
	r = e.do("PATCH", "/api/github/repos/"+itoa(g.ID), map[string]any{"token": newToken, "interval_seconds": 900})
	expect(t, r, 200)
	r.json(t, &g)
	if g.TokenHint != "ghp_…wxyz" || g.IntervalSeconds != 900 || g.NextPollAt != nil {
		t.Fatalf("after a new token: %+v", g)
	}
	r = e.do("POST", "/api/github/repos/"+itoa(g.ID)+"/test", nil)
	if !strings.Contains(string(r.body), `"ok":false`) || !strings.Contains(string(r.body), "401") {
		t.Fatalf("test with a wrong token: %s", r.body)
	}

	// No token anywhere.
	audit := e.do("GET", "/api/audit?limit=100", nil)
	for _, out := range []string{string(audit.body), logs.String(), string(e.do("GET", "/api/github/repos", nil).body)} {
		if strings.Contains(out, "secretsecret") || strings.Contains(out, strings.Repeat("z", 32)) {
			t.Fatalf("token leaked: %s", out)
		}
	}
	for _, action := range []string{"github_repo.create", "github_repo.update", "github_repo.test"} {
		if !strings.Contains(string(audit.body), action) {
			t.Errorf("audit lacks %s", action)
		}
	}

	// Deleting the repository deletes its jobs.
	expect(t, e.do("DELETE", "/api/github/repos/"+itoa(g.ID), nil), 204)
	expect(t, e.do("GET", "/api/jobs/"+itoa(j.ID), nil), 404)
	expect(t, e.do("GET", "/api/github/repos/"+itoa(g.ID), nil), 404)
}

// TestGitHubRepoTeams checks moving a repository moves its jobs.
func TestGitHubRepoTeams(t *testing.T) {
	e, _, _ := newGitHubEnv(t, "ops")
	r := e.do("POST", "/api/teams", map[string]string{"name": "Data"})
	expect(t, r, 201)
	var team teamDTO
	r.json(t, &team)
	r = e.do("POST", "/api/github/repos", map[string]any{"owner": "acme", "name": "ops", "token": ghToken})
	expect(t, r, 201)
	var g githubRepoDTO
	r.json(t, &g)
	e.server.githubPoller().Poll(t.Context(), g.ID)
	expect(t, e.do("PATCH", "/api/github/repos/"+itoa(g.ID), map[string]any{"team_id": 999}), 404)
	r = e.do("PATCH", "/api/github/repos/"+itoa(g.ID), map[string]any{"team_id": team.ID})
	expect(t, r, 200)
	var jobs paged[jobDTO]
	e.do("GET", "/api/jobs?type=github", nil).json(t, &jobs)
	if len(jobs.Items) != 1 || jobs.Items[0].TeamID != team.ID {
		t.Fatalf("jobs = %+v", jobs.Items)
	}
	// The next poll keeps them there.
	e.server.githubPoller().Poll(t.Context(), g.ID)
	e.do("GET", "/api/jobs?type=github", nil).json(t, &jobs)
	if len(jobs.Items) != 1 || jobs.Items[0].TeamID != team.ID {
		t.Fatalf("jobs after a poll = %+v", jobs.Items)
	}
	expect(t, e.do("DELETE", "/api/teams/"+itoa(team.ID), nil), 409)
}

func TestGitHubConfig(t *testing.T) {
	env := func(vars map[string]string) func(string) string { return func(k string) string { return vars[k] } }
	c, err := ConfigFromEnv(env(nil))
	if err != nil || c.GitHubAPIURL.String() != github.DefaultAPIURL || c.GitHubAllowPrivate {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	c, err = ConfigFromEnv(env(map[string]string{"CRONCROW_GITHUB_API_URL": "https://ghe.example.com/api/v3/", "CRONCROW_GITHUB_ALLOW_PRIVATE": "true"}))
	if err != nil || c.GitHubAPIURL.String() != "https://ghe.example.com/api/v3" || !c.GitHubAllowPrivate {
		t.Fatalf("GitHub Enterprise: %+v %v", c, err)
	}
	for _, vars := range []map[string]string{
		{"CRONCROW_GITHUB_API_URL": "http://ghe.example.com/api/v3"},
		{"CRONCROW_GITHUB_API_URL": "http://127.0.0.1:8080"},
		{"CRONCROW_GITHUB_API_URL": "https://user:pw@ghe.example.com"},
		{"CRONCROW_GITHUB_ALLOW_PRIVATE": "maybe"},
	} {
		if _, err := ConfigFromEnv(env(vars)); err == nil {
			t.Errorf("%v: accepted", vars)
		}
	}
}

// TestGitHubPrivateAddresses checks the server's GitHub client refuses a
// private address unless CRONCROW_GITHUB_ALLOW_PRIVATE is set.
func TestGitHubPrivateAddresses(t *testing.T) {
	for _, allow := range []bool{false, true} {
		e := newEnvWith(t, func(c *Config) {
			c.SecretKey = bytes.Repeat([]byte{42}, 32)
			c.GitHubAPIURL, _ = url.Parse("https://ghe.internal.example/api/v3")
			c.GitHubAllowPrivate = allow
		})
		tr := e.server.githubPoller().Client.HTTP.Transport.(*http.Transport)
		for _, addr := range []string{"10.255.255.1:443", "192.168.255.1:443"} {
			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			conn, err := tr.DialContext(ctx, "tcp", addr)
			cancel()
			if conn != nil {
				conn.Close()
			}
			if blocked := errors.Is(err, github.ErrBlockedAddress); blocked == allow {
				t.Errorf("allow private %t, %s: %v", allow, addr, err)
			}
		}
		// Loopback and metadata stay out of reach either way.
		for _, addr := range []string{"127.0.0.1:443", "169.254.169.254:80"} {
			if _, err := tr.DialContext(t.Context(), "tcp", addr); !errors.Is(err, github.ErrBlockedAddress) {
				t.Errorf("allow private %t, %s: %v", allow, addr, err)
			}
		}
	}
}

// TestGitHubRetarget checks the stored token never follows a repository
// renamed to another: that takes a new token. The rest changes without.
func TestGitHubRetarget(t *testing.T) {
	e, _, _ := newGitHubEnv(t, "ops")
	r := e.do("POST", "/api/github/repos", map[string]any{"owner": "acme", "name": "ops", "token": ghToken})
	expect(t, r, 201)
	var g githubRepoDTO
	r.json(t, &g)
	path := "/api/github/repos/" + itoa(g.ID)
	for _, body := range []map[string]any{{"name": "payroll"}, {"owner": "other"}, {"owner": "other", "name": "ops", "interval_seconds": 600}} {
		r := e.do("PATCH", path, body)
		if r.status != 400 || !strings.Contains(string(r.body), "needs a new token") {
			t.Fatalf("%v: %d %s", body, r.status, r.body)
		}
	}
	e.do("GET", path, nil).json(t, &g)
	if g.FullName != "acme/ops" || g.IntervalSeconds != 300 {
		t.Fatalf("refused changes applied: %+v", g)
	}
	// The same repository, written another way, is no move.
	expect(t, e.do("PATCH", path, map[string]any{"owner": "ACME", "name": "Ops.git"}), 200)
	// Other fields need no token.
	r = e.do("POST", "/api/teams", map[string]string{"name": "Data"})
	expect(t, r, 201)
	var team teamDTO
	r.json(t, &team)
	r = e.do("PATCH", path, map[string]any{"interval_seconds": 900, "team_id": team.ID})
	expect(t, r, 200)
	r.json(t, &g)
	if g.IntervalSeconds != 900 || g.TeamID != team.ID || g.TokenHint != "github_pat_…6789" {
		t.Fatalf("after a change without a token: %+v", g)
	}
	// With a new token, it moves.
	other := "ghp_" + strings.Repeat("q", 32) + "nmop"
	r = e.do("PATCH", path, map[string]any{"owner": "acme", "name": "payroll", "token": other})
	expect(t, r, 200)
	r.json(t, &g)
	if g.FullName != "acme/payroll" || g.TokenHint != "ghp_…nmop" {
		t.Fatalf("after a move: %+v", g)
	}
	audit := string(e.do("GET", "/api/audit?limit=100", nil).body)
	if !strings.Contains(audit, "token: replaced") || !strings.Contains(audit, "token: set") {
		t.Fatalf("audit: %s", audit)
	}
	if strings.Contains(audit, "secretsecret") || strings.Contains(audit, strings.Repeat("q", 32)) {
		t.Fatalf("token in the audit log: %s", audit)
	}
}
