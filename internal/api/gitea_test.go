package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/gitea/giteatest"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/store"
)

const gtToken = "0123456789abcdef0123456789abcdefsecretse"

const gtNightly = "name: Nightly\non:\n  schedule:\n    - cron: '0 3 * * *'\n"

// useFakeGitea lets the server's Gitea client reach a fake forge on
// loopback and trust its certificate, which only tests may do.
func useFakeGitea(c *Config, f *giteatest.Server) {
	c.giteaLoopback = true
	c.giteaTLS = f.TLSConfig()
}

// newGiteaEnv is a server with the secret key that reaches the fake
// forge f (the repository owner/name), and its log.
func newGiteaEnv(t *testing.T, owner, name string) (*testEnv, *giteatest.Server, *syncBuffer) {
	t.Helper()
	f := giteatest.New(t, owner, name, gtToken)
	start := time.Now().Add(-2 * time.Hour).UTC()
	f.SetWorkflows(giteatest.Workflow{Name: "nightly.yml", File: gtNightly})
	f.SetRuns(giteatest.Run{ID: 901, File: "nightly.yml", Status: "completed", Conclusion: "failure", CreatedAt: start, EndedAt: start.Add(3 * time.Minute)})
	e := newEnvWith(t, func(c *Config) {
		c.SecretKey = bytes.Repeat([]byte{42}, 32)
		useFakeGitea(c, f)
	})
	logs := &syncBuffer{}
	e.server.Log = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.setup()
	return e, f, logs
}

func TestGiteaOff(t *testing.T) {
	e := newEnv(t)
	e.setup()
	for _, r := range []resp{
		e.do("GET", "/api/gitea/repos", nil),
		e.do("GET", "/api/gitea/repos/1", nil),
		e.do("POST", "/api/gitea/repos", map[string]any{"base_url": "https://codeberg.org", "owner": "acme", "name": "ops", "token": gtToken}),
		e.do("PATCH", "/api/gitea/repos/1", map[string]any{"interval_seconds": 600}),
		e.do("DELETE", "/api/gitea/repos/1", nil),
		e.do("POST", "/api/gitea/repos/1/test", nil),
	} {
		if r.status != 409 || !strings.Contains(string(r.body), "CRONCROW_SECRET_KEY") {
			t.Fatalf("%d %s", r.status, r.body)
		}
	}
}

func TestGiteaRepos(t *testing.T) {
	e, f, logs := newGiteaEnv(t, "acme", "ops")
	base := f.BaseURL()
	for _, body := range []map[string]any{
		{"base_url": base, "owner": "acme", "name": "ops"},
		{"owner": "acme", "name": "ops", "token": gtToken},
		{"base_url": base, "owner": "acme", "name": "../ops", "token": gtToken},
		{"base_url": base, "owner": "acme/x", "name": "ops", "token": gtToken},
		{"base_url": base, "owner": "acme", "name": "ops", "token": "short"},
		{"base_url": base, "owner": "acme", "name": "ops", "token": gtToken + "\nX-Evil: 1"},
		{"base_url": base, "owner": "acme", "name": "ops", "token": gtToken, "flavour": "gogs"},
		{"base_url": base, "owner": "acme", "name": "ops", "token": gtToken, "interval_seconds": 30},
		{"base_url": base, "owner": "acme", "name": "ops", "token": gtToken, "interval_seconds": 7200},
		{"base_url": strings.Replace(base, "https://", "http://", 1), "owner": "acme", "name": "ops", "token": gtToken},
		{"base_url": base + "/api/v1", "owner": "acme", "name": "ops", "token": gtToken},
		{"base_url": "https://user:pw@codeberg.org", "owner": "acme", "name": "ops", "token": gtToken},
	} {
		if r := e.do("POST", "/api/gitea/repos", body); r.status != 400 {
			t.Errorf("%v: %d %s", body, r.status, r.body)
		}
	}
	r := e.do("POST", "/api/gitea/repos", map[string]any{"base_url": base + "/", "owner": "acme", "name": "ops.git", "token": " " + gtToken + " "})
	expect(t, r, 201)
	var g giteaRepoDTO
	r.json(t, &g)
	if g.BaseURL != base || g.Owner != "acme" || g.Name != "ops" || g.Flavour != "gitea" || g.TokenHint != "…etse" || g.IntervalSeconds != 300 ||
		g.Status != "new" || g.TeamID != store.DefaultTeamID || g.WebURL != base+"/acme/ops" {
		t.Fatalf("repo = %+v", g)
	}
	expect(t, e.do("POST", "/api/gitea/repos", map[string]any{"base_url": base, "owner": "ACME", "name": "Ops", "token": gtToken}), 409)

	// The access test, then a poll.
	r = e.do("POST", "/api/gitea/repos/"+itoa(g.ID)+"/test", nil)
	expect(t, r, 200)
	if !strings.Contains(string(r.body), `"ok":true`) {
		t.Fatalf("test: %s", r.body)
	}
	e.server.giteaPoller().Poll(t.Context(), g.ID)
	e.do("GET", "/api/gitea/repos/"+itoa(g.ID), nil).json(t, &g)
	if g.Status != "ok" || g.Jobs != 1 || g.NextPollAt == nil || g.DefaultBranch != "main" {
		t.Fatalf("after a poll: %+v", g)
	}
	for _, req := range f.Requests() {
		if req.Authorization != "token "+gtToken {
			t.Fatalf("%s sent %q", req.Path, req.Authorization)
		}
	}

	// The workflow's cron is a job of the Gitea host, with its run.
	var jobs paged[jobDTO]
	e.do("GET", "/api/jobs?type=gitea", nil).json(t, &jobs)
	if len(jobs.Items) != 1 {
		t.Fatalf("jobs = %+v", jobs.Items)
	}
	j := jobs.Items[0]
	if j.Type != "gitea" || j.Label != "acme/ops: Nightly" || j.Hostname != "Gitea" || j.Schedule != "0 3 * * *" || j.Timezone != "UTC" ||
		j.GraceMinutes != 30 || j.GraceIsDefault || j.Status != store.JobFailing {
		t.Fatalf("job = %+v", j)
	}
	var detail jobDTO
	e.do("GET", "/api/jobs/"+itoa(j.ID), nil).json(t, &detail)
	if detail.Gitea == nil || detail.Gitea.Repo != g.Label || detail.Gitea.Path != ".gitea/workflows/nightly.yml" || detail.Gitea.Workflow != "Nightly" ||
		detail.Gitea.Flavour != "gitea" || detail.Gitea.RepoURL != base+"/acme/ops" || detail.Gitea.FileURL != base+"/acme/ops/src/branch/main/.gitea/workflows/nightly.yml" {
		t.Fatalf("gitea = %+v", detail.Gitea)
	}
	var runs paged[runDTO]
	e.do("GET", "/api/jobs/"+itoa(j.ID)+"/runs", nil).json(t, &runs)
	if len(runs.Items) != 1 || runs.Items[0].Source != "gitea" || runs.Items[0].Status != store.StatusFailed ||
		runs.Items[0].ExternalURL != base+"/acme/ops/actions/runs/901" {
		t.Fatalf("runs = %+v", runs.Items)
	}
	// The runs of the first poll are history: no alert.
	if alerts := e.do("GET", "/api/alerts", nil); strings.Contains(string(alerts.body), "Nightly") {
		t.Fatalf("alert for history: %s", alerts.body)
	}
	// A new failed run after that is news.
	now := time.Now().UTC()
	f.SetRuns(giteatest.Run{ID: 902, File: "nightly.yml", Status: "completed", Conclusion: "failure", CreatedAt: now.Add(-time.Minute), EndedAt: now},
		giteatest.Run{ID: 901, File: "nightly.yml", Status: "completed", Conclusion: "failure", CreatedAt: now.Add(-2 * time.Hour), EndedAt: now.Add(-2 * time.Hour)})
	e.server.giteaPoller().Poll(t.Context(), g.ID)
	if alerts := e.do("GET", "/api/alerts", nil); !strings.Contains(string(alerts.body), "acme/ops: Nightly") || !strings.Contains(string(alerts.body), `"gitea":true`) {
		t.Fatalf("no alert for a new failure: %s", alerts.body)
	}
	if incidents := e.do("GET", "/api/incidents", nil); !strings.Contains(string(incidents.body), `"gitea":true`) {
		t.Fatalf("incidents: %s", incidents.body)
	}
	var cal calendarDTO
	e.do("GET", "/api/calendar?hours=168", nil).json(t, &cal)
	var gt *calendarHostDTO
	for i := range cal.Hosts {
		if cal.Hosts[i].Gitea {
			gt = &cal.Hosts[i]
		}
	}
	if gt == nil || gt.Hostname != "Gitea" || len(gt.Jobs) != 1 || len(gt.Jobs[0].Runs) != 7 {
		t.Fatalf("calendar = %+v", cal.Hosts)
	}

	// The virtual host is not an agent host.
	if hosts := e.do("GET", "/api/hosts", nil); strings.Contains(string(hosts.body), `"Gitea"`) {
		t.Fatalf("hosts list: %s", hosts.body)
	}
	expect(t, e.do("GET", "/api/hosts/"+itoa(j.HostID), nil), 404)
	// A workflow's team is its repository's.
	expect(t, e.do("PATCH", "/api/jobs/"+itoa(j.ID), map[string]any{"team_id": store.DefaultTeamID}), 400)
	expect(t, e.do("PATCH", "/api/jobs/"+itoa(j.ID), map[string]any{"grace_minutes": 45}), 200)

	// An old forge: the poll fails and the repository says why.
	f.NoRunsAPI(true)
	e.server.giteaPoller().Poll(t.Context(), g.ID)
	e.do("GET", "/api/gitea/repos/"+itoa(g.ID), nil).json(t, &g)
	if g.Status != "error" || !strings.Contains(g.LastError, "Gitea 1.24") {
		t.Fatalf("old forge: %+v", g)
	}
	f.NoRunsAPI(false)

	// A new token replaces the old; the interval and flavour change.
	newToken := strings.Repeat("z", 36) + "wxyz"
	r = e.do("PATCH", "/api/gitea/repos/"+itoa(g.ID), map[string]any{"token": newToken, "interval_seconds": 900, "flavour": "forgejo"})
	expect(t, r, 200)
	r.json(t, &g)
	if g.TokenHint != "…wxyz" || g.IntervalSeconds != 900 || g.Flavour != "forgejo" || g.NextPollAt != nil {
		t.Fatalf("after a new token: %+v", g)
	}
	r = e.do("POST", "/api/gitea/repos/"+itoa(g.ID)+"/test", nil)
	if !strings.Contains(string(r.body), `"ok":false`) || !strings.Contains(string(r.body), "401") {
		t.Fatalf("test with a wrong token: %s", r.body)
	}

	// No token anywhere.
	audit := e.do("GET", "/api/audit?limit=100", nil)
	for _, out := range []string{string(audit.body), logs.String(), string(e.do("GET", "/api/gitea/repos", nil).body)} {
		if strings.Contains(out, "secretse") || strings.Contains(out, strings.Repeat("z", 20)) {
			t.Fatalf("token leaked: %s", out)
		}
	}
	for _, action := range []string{"gitea_repo.create", "gitea_repo.update", "gitea_repo.test"} {
		if !strings.Contains(string(audit.body), action) {
			t.Errorf("audit lacks %s", action)
		}
	}

	// Deleting the repository deletes its jobs.
	expect(t, e.do("DELETE", "/api/gitea/repos/"+itoa(g.ID), nil), 204)
	expect(t, e.do("GET", "/api/jobs/"+itoa(j.ID), nil), 404)
	expect(t, e.do("GET", "/api/gitea/repos/"+itoa(g.ID), nil), 404)
	if audit := e.do("GET", "/api/audit?limit=100", nil); !strings.Contains(string(audit.body), "gitea_repo.delete") {
		t.Errorf("audit lacks the deletion")
	}
}

// TestGiteaRetarget checks the stored token never follows a repository
// to another forge or another repository: that takes a new token. The
// rest changes without.
func TestGiteaRetarget(t *testing.T) {
	e, f, _ := newGiteaEnv(t, "acme", "ops")
	r := e.do("POST", "/api/gitea/repos", map[string]any{"base_url": f.BaseURL(), "owner": "acme", "name": "ops", "token": gtToken})
	expect(t, r, 201)
	var g giteaRepoDTO
	r.json(t, &g)
	path := "/api/gitea/repos/" + itoa(g.ID)
	for _, body := range []map[string]any{
		{"base_url": "https://codeberg.org"},
		// Another port, or a path on the same host: another target.
		{"base_url": "https://127.0.0.1:1"},
		{"base_url": f.BaseURL() + "/other"},
		{"owner": "other"},
		{"name": "payroll"},
		{"base_url": "https://codeberg.org", "owner": "acme", "name": "ops", "interval_seconds": 600},
	} {
		r := e.do("PATCH", path, body)
		if r.status != 400 || !strings.Contains(string(r.body), "needs a new token") {
			t.Fatalf("%v: %d %s", body, r.status, r.body)
		}
	}
	e.do("GET", path, nil).json(t, &g)
	if g.BaseURL != f.BaseURL() || g.FullName != "acme/ops" || g.IntervalSeconds != 300 {
		t.Fatalf("refused changes applied: %+v", g)
	}
	// The same repository, written another way, is no move.
	expect(t, e.do("PATCH", path, map[string]any{"base_url": strings.ToUpper(f.BaseURL()[:8]) + f.BaseURL()[8:] + "/", "owner": "ACME", "name": "Ops.git"}), 200)
	r = e.do("POST", "/api/teams", map[string]string{"name": "Data"})
	expect(t, r, 201)
	var team teamDTO
	r.json(t, &team)
	r = e.do("PATCH", path, map[string]any{"interval_seconds": 900, "team_id": team.ID, "flavour": "forgejo"})
	expect(t, r, 200)
	r.json(t, &g)
	if g.IntervalSeconds != 900 || g.TeamID != team.ID || g.Flavour != "forgejo" || g.TokenHint != "…etse" {
		t.Fatalf("after a change without a token: %+v", g)
	}
	// With a new token, it moves.
	other := strings.Repeat("q", 36) + "nmop"
	r = e.do("PATCH", path, map[string]any{"base_url": "https://codeberg.org", "owner": "acme", "name": "payroll", "token": other})
	expect(t, r, 200)
	r.json(t, &g)
	if g.BaseURL != "https://codeberg.org" || g.FullName != "acme/payroll" || g.Label != "codeberg.org/acme/payroll" || g.TokenHint != "…nmop" {
		t.Fatalf("after a move: %+v", g)
	}
	audit := string(e.do("GET", "/api/audit?limit=100", nil).body)
	if !strings.Contains(audit, "token: replaced") || !strings.Contains(audit, "token: set") {
		t.Fatalf("audit: %s", audit)
	}
	if strings.Contains(audit, "secretse") || strings.Contains(audit, strings.Repeat("q", 20)) {
		t.Fatalf("token in the audit log: %s", audit)
	}
}

// TestGiteaPrivateAddresses checks a forge on a private address is
// refused unless CRONCROW_GITEA_ALLOW_PRIVATE is set, and that loopback
// and metadata addresses are refused either way.
func TestGiteaPrivateAddresses(t *testing.T) {
	for _, allow := range []bool{false, true} {
		e := newEnvWith(t, func(c *Config) {
			c.SecretKey = bytes.Repeat([]byte{42}, 32)
			c.GiteaAllowPrivate = allow
		})
		tr := e.server.giteaPoller().Client.HTTP.Transport.(*http.Transport)
		for _, addr := range []string{"10.255.255.1:443", "192.168.255.1:443", "100.64.0.1:443"} {
			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			conn, err := tr.DialContext(ctx, "tcp", addr)
			cancel()
			if conn != nil {
				conn.Close()
			}
			if blocked := errors.Is(err, netguard.ErrBlocked); blocked == allow {
				t.Errorf("allow private %t, %s: %v", allow, addr, err)
			}
		}
		for _, addr := range []string{"127.0.0.1:443", "169.254.169.254:80", "[::1]:443"} {
			if _, err := tr.DialContext(t.Context(), "tcp", addr); !errors.Is(err, netguard.ErrBlocked) {
				t.Errorf("allow private %t, %s: %v", allow, addr, err)
			}
		}
	}
	// Through the API: a repository on loopback cannot be polled, and the
	// error says why without the address.
	f := giteatest.New(t, "acme", "ops", gtToken)
	e := newEnvWith(t, func(c *Config) {
		c.SecretKey = bytes.Repeat([]byte{42}, 32)
		c.giteaTLS = f.TLSConfig()
	})
	e.setup()
	r := e.do("POST", "/api/gitea/repos", map[string]any{"base_url": f.BaseURL(), "owner": "acme", "name": "ops", "token": gtToken})
	expect(t, r, 201)
	var g giteaRepoDTO
	r.json(t, &g)
	var res struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	e.do("POST", "/api/gitea/repos/"+itoa(g.ID)+"/test", nil).json(t, &res)
	if res.OK || !strings.Contains(res.Error, "CRONCROW_GITEA_ALLOW_PRIVATE") || strings.Contains(res.Error, "127.0.0.1") {
		t.Fatalf("test on loopback: %+v", res)
	}
	if len(f.Requests()) != 0 {
		t.Fatal("a request reached the fake forge")
	}
}

func TestGiteaConfig(t *testing.T) {
	env := func(vars map[string]string) func(string) string { return func(k string) string { return vars[k] } }
	c, err := ConfigFromEnv(env(nil))
	if err != nil || c.GiteaAllowPrivate {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	if c, err = ConfigFromEnv(env(map[string]string{"CRONCROW_GITEA_ALLOW_PRIVATE": "true"})); err != nil || !c.GiteaAllowPrivate {
		t.Fatalf("allow private: %+v %v", c, err)
	}
	if _, err := ConfigFromEnv(env(map[string]string{"CRONCROW_GITEA_ALLOW_PRIVATE": "maybe"})); err == nil {
		t.Error("a wrong boolean accepted")
	}
}
