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

	"github.com/achedon12/croncrow/internal/gitlab/gitlabtest"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/store"
)

const glToken = "glpat-secretsecretsecret0123456789"

// useFakeGitLab lets the server's GitLab client reach a fake GitLab on
// loopback and trust its certificate, which only tests may do.
func useFakeGitLab(c *Config, f *gitlabtest.Server) {
	c.gitlabLoopback = true
	c.gitlabTLS = f.TLSConfig()
}

// newGitLabEnv is a server with the secret key that reaches the fake
// GitLab f (the project path), and its log.
func newGitLabEnv(t *testing.T, path string) (*testEnv, *gitlabtest.Server, *syncBuffer) {
	t.Helper()
	f := gitlabtest.New(t, path, glToken)
	start := time.Now().Add(-2 * time.Hour).UTC()
	f.SetSchedules(gitlabtest.Schedule{ID: 11, Description: "Nightly", Ref: "main", Cron: "0 3 * * *", Timezone: "Europe/Paris"})
	f.SetPipelines(gitlabtest.Pipeline{ID: 901, Ref: "main", Status: "failed", CreatedAt: start, UpdatedAt: start.Add(3 * time.Minute)})
	e := newEnvWith(t, func(c *Config) {
		c.SecretKey = bytes.Repeat([]byte{42}, 32)
		useFakeGitLab(c, f)
	})
	logs := &syncBuffer{}
	e.server.Log = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.setup()
	return e, f, logs
}

func TestGitLabOff(t *testing.T) {
	e := newEnv(t)
	e.setup()
	for _, r := range []resp{
		e.do("GET", "/api/gitlab/projects", nil),
		e.do("GET", "/api/gitlab/projects/1", nil),
		e.do("POST", "/api/gitlab/projects", map[string]any{"path": "acme/ops", "token": glToken}),
		e.do("PATCH", "/api/gitlab/projects/1", map[string]any{"interval_seconds": 600}),
		e.do("DELETE", "/api/gitlab/projects/1", nil),
		e.do("POST", "/api/gitlab/projects/1/test", nil),
	} {
		if r.status != 409 || !strings.Contains(string(r.body), "CRONCROW_SECRET_KEY") {
			t.Fatalf("%d %s", r.status, r.body)
		}
	}
}

func TestGitLabProjects(t *testing.T) {
	e, f, logs := newGitLabEnv(t, "acme/ops")
	base := f.BaseURL()
	for _, body := range []map[string]any{
		{"base_url": base, "path": "acme/ops"},
		{"base_url": base, "path": "ops", "token": glToken},
		{"base_url": base, "path": "acme/../ops", "token": glToken},
		{"base_url": base, "path": "acme/ops", "token": "short"},
		{"base_url": base, "path": "acme/ops", "token": glToken + "\nX-Evil: 1"},
		{"base_url": base, "path": "acme/ops", "token": glToken, "interval_seconds": 30},
		{"base_url": base, "path": "acme/ops", "token": glToken, "interval_seconds": 7200},
		{"base_url": strings.Replace(base, "https://", "http://", 1), "path": "acme/ops", "token": glToken},
		{"base_url": base + "/api/v4", "path": "acme/ops", "token": glToken},
		{"base_url": "https://user:pw@gitlab.example.com", "path": "acme/ops", "token": glToken},
		{"base_url": "https://gitlab.example.com/?next=x", "path": "acme/ops", "token": glToken},
	} {
		if r := e.do("POST", "/api/gitlab/projects", body); r.status != 400 {
			t.Errorf("%v: %d %s", body, r.status, r.body)
		}
	}
	r := e.do("POST", "/api/gitlab/projects", map[string]any{"base_url": base + "/", "path": "/acme/ops.git", "token": " " + glToken + " "})
	expect(t, r, 201)
	var p gitlabProjectDTO
	r.json(t, &p)
	if p.BaseURL != base || p.Path != "acme/ops" || p.TokenHint != "glpat-…6789" || p.IntervalSeconds != 300 || p.Status != "new" ||
		p.TeamID != store.DefaultTeamID || p.WebURL != base+"/acme/ops" {
		t.Fatalf("project = %+v", p)
	}
	expect(t, e.do("POST", "/api/gitlab/projects", map[string]any{"base_url": base, "path": "ACME/Ops", "token": glToken}), 409)

	// The access test, then a poll.
	r = e.do("POST", "/api/gitlab/projects/"+itoa(p.ID)+"/test", nil)
	expect(t, r, 200)
	if !strings.Contains(string(r.body), `"ok":true`) {
		t.Fatalf("test: %s", r.body)
	}
	e.server.gitlabPoller().Poll(t.Context(), p.ID)
	e.do("GET", "/api/gitlab/projects/"+itoa(p.ID), nil).json(t, &p)
	if p.Status != "ok" || p.Jobs != 1 || p.NextPollAt == nil || p.RateLimitRemaining == nil {
		t.Fatalf("after a poll: %+v", p)
	}
	for _, req := range f.Requests() {
		if req.PrivateToken != glToken {
			t.Fatalf("%s sent %q", req.Path, req.PrivateToken)
		}
	}

	// The schedule is a job of the GitLab host, with its run.
	var jobs paged[jobDTO]
	e.do("GET", "/api/jobs?type=gitlab", nil).json(t, &jobs)
	if len(jobs.Items) != 1 {
		t.Fatalf("jobs = %+v", jobs.Items)
	}
	j := jobs.Items[0]
	if j.Type != "gitlab" || j.Label != "acme/ops: Nightly" || j.Hostname != "GitLab" || j.Schedule != "0 3 * * *" || j.Timezone != "Europe/Paris" ||
		j.GraceMinutes != 30 || j.GraceIsDefault || j.Status != store.JobFailing {
		t.Fatalf("job = %+v", j)
	}
	var detail jobDTO
	e.do("GET", "/api/jobs/"+itoa(j.ID), nil).json(t, &detail)
	if detail.GitLab == nil || detail.GitLab.Project != p.Name || detail.GitLab.Ref != "main" || detail.GitLab.ScheduleID != 11 ||
		detail.GitLab.ScheduleURL != base+"/acme/ops/-/pipeline_schedules" || detail.GitLab.ProjectURL != base+"/acme/ops" {
		t.Fatalf("gitlab = %+v", detail.GitLab)
	}
	var runs paged[runDTO]
	e.do("GET", "/api/jobs/"+itoa(j.ID)+"/runs", nil).json(t, &runs)
	if len(runs.Items) != 1 || runs.Items[0].Source != "gitlab" || runs.Items[0].Status != store.StatusFailed ||
		runs.Items[0].ExternalURL != base+"/acme/ops/-/pipelines/901" {
		t.Fatalf("runs = %+v", runs.Items)
	}
	// The pipelines of the first poll are history: no alert.
	if alerts := e.do("GET", "/api/alerts", nil); strings.Contains(string(alerts.body), "Nightly") {
		t.Fatalf("alert for history: %s", alerts.body)
	}
	// A new failed pipeline after that is news.
	now := time.Now().UTC()
	f.SetPipelines(gitlabtest.Pipeline{ID: 902, Ref: "main", Status: "failed", CreatedAt: now.Add(-time.Minute), UpdatedAt: now},
		gitlabtest.Pipeline{ID: 901, Ref: "main", Status: "failed", CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-2 * time.Hour)})
	e.server.gitlabPoller().Poll(t.Context(), p.ID)
	if alerts := e.do("GET", "/api/alerts", nil); !strings.Contains(string(alerts.body), "acme/ops: Nightly") || !strings.Contains(string(alerts.body), `"gitlab":true`) {
		t.Fatalf("no alert for a new failure: %s", alerts.body)
	}
	if incidents := e.do("GET", "/api/incidents", nil); !strings.Contains(string(incidents.body), `"gitlab":true`) {
		t.Fatalf("incidents: %s", incidents.body)
	}
	// The calendar shows the schedule on the GitLab host.
	var cal calendarDTO
	e.do("GET", "/api/calendar?hours=168", nil).json(t, &cal)
	var gl *calendarHostDTO
	for i := range cal.Hosts {
		if cal.Hosts[i].GitLab {
			gl = &cal.Hosts[i]
		}
	}
	if gl == nil || gl.Hostname != "GitLab" || len(gl.Jobs) != 1 || len(gl.Jobs[0].Runs) != 7 {
		t.Fatalf("calendar = %+v", cal.Hosts)
	}

	// The virtual host is not an agent host.
	if hosts := e.do("GET", "/api/hosts", nil); strings.Contains(string(hosts.body), `"GitLab"`) {
		t.Fatalf("hosts list: %s", hosts.body)
	}
	expect(t, e.do("GET", "/api/hosts/"+itoa(j.HostID), nil), 404)
	expect(t, e.do("DELETE", "/api/hosts/"+itoa(j.HostID), nil), 404)
	// A schedule's team is its project's.
	expect(t, e.do("PATCH", "/api/jobs/"+itoa(j.ID), map[string]any{"team_id": store.DefaultTeamID}), 400)
	expect(t, e.do("PATCH", "/api/jobs/"+itoa(j.ID), map[string]any{"grace_minutes": 45}), 200)

	// A new token replaces the old; the interval changes.
	newToken := "glpat-" + strings.Repeat("z", 20) + "wxyz"
	r = e.do("PATCH", "/api/gitlab/projects/"+itoa(p.ID), map[string]any{"token": newToken, "interval_seconds": 900})
	expect(t, r, 200)
	r.json(t, &p)
	if p.TokenHint != "glpat-…wxyz" || p.IntervalSeconds != 900 || p.NextPollAt != nil {
		t.Fatalf("after a new token: %+v", p)
	}
	r = e.do("POST", "/api/gitlab/projects/"+itoa(p.ID)+"/test", nil)
	if !strings.Contains(string(r.body), `"ok":false`) || !strings.Contains(string(r.body), "401") {
		t.Fatalf("test with a wrong token: %s", r.body)
	}

	// No token anywhere.
	audit := e.do("GET", "/api/audit?limit=100", nil)
	for _, out := range []string{string(audit.body), logs.String(), string(e.do("GET", "/api/gitlab/projects", nil).body)} {
		if strings.Contains(out, "secretsecret") || strings.Contains(out, strings.Repeat("z", 20)) {
			t.Fatalf("token leaked: %s", out)
		}
	}
	for _, action := range []string{"gitlab_project.create", "gitlab_project.update", "gitlab_project.test"} {
		if !strings.Contains(string(audit.body), action) {
			t.Errorf("audit lacks %s", action)
		}
	}

	// Deleting the project deletes its jobs.
	expect(t, e.do("DELETE", "/api/gitlab/projects/"+itoa(p.ID), nil), 204)
	expect(t, e.do("GET", "/api/jobs/"+itoa(j.ID), nil), 404)
	expect(t, e.do("GET", "/api/gitlab/projects/"+itoa(p.ID), nil), 404)
	if audit := e.do("GET", "/api/audit?limit=100", nil); !strings.Contains(string(audit.body), "gitlab_project.delete") {
		t.Errorf("audit lacks the deletion")
	}
}

// TestGitLabRetarget checks the stored token never follows a project to
// another GitLab or another project: that takes a new token. The rest
// changes without.
func TestGitLabRetarget(t *testing.T) {
	e, f, _ := newGitLabEnv(t, "acme/ops")
	r := e.do("POST", "/api/gitlab/projects", map[string]any{"base_url": f.BaseURL(), "path": "acme/ops", "token": glToken})
	expect(t, r, 201)
	var p gitlabProjectDTO
	r.json(t, &p)
	path := "/api/gitlab/projects/" + itoa(p.ID)
	for _, body := range []map[string]any{
		{"base_url": "https://gitlab.example.com"},
		// Another port, or a path on the same host: another target.
		{"base_url": "https://127.0.0.1:1"},
		{"base_url": f.BaseURL() + "/other"},
		{"path": "acme/payroll"},
		{"base_url": "https://gitlab.example.com", "path": "acme/ops", "interval_seconds": 600},
	} {
		r := e.do("PATCH", path, body)
		if r.status != 400 || !strings.Contains(string(r.body), "needs a new token") {
			t.Fatalf("%v: %d %s", body, r.status, r.body)
		}
	}
	e.do("GET", path, nil).json(t, &p)
	if p.BaseURL != f.BaseURL() || p.Path != "acme/ops" || p.IntervalSeconds != 300 {
		t.Fatalf("refused changes applied: %+v", p)
	}
	// The same project, written another way, is no move.
	expect(t, e.do("PATCH", path, map[string]any{"base_url": strings.ToUpper(f.BaseURL()[:8]) + f.BaseURL()[8:] + "/", "path": "ACME/Ops.git"}), 200)
	r = e.do("POST", "/api/teams", map[string]string{"name": "Data"})
	expect(t, r, 201)
	var team teamDTO
	r.json(t, &team)
	r = e.do("PATCH", path, map[string]any{"interval_seconds": 900, "team_id": team.ID})
	expect(t, r, 200)
	r.json(t, &p)
	if p.IntervalSeconds != 900 || p.TeamID != team.ID || p.TokenHint != "glpat-…6789" {
		t.Fatalf("after a change without a token: %+v", p)
	}
	// With a new token, it moves.
	other := "glpat-" + strings.Repeat("q", 20) + "nmop"
	r = e.do("PATCH", path, map[string]any{"base_url": "https://gitlab.example.com", "path": "acme/payroll", "token": other})
	expect(t, r, 200)
	r.json(t, &p)
	if p.BaseURL != "https://gitlab.example.com" || p.Path != "acme/payroll" || p.Name != "gitlab.example.com/acme/payroll" || p.TokenHint != "glpat-…nmop" {
		t.Fatalf("after a move: %+v", p)
	}
	audit := string(e.do("GET", "/api/audit?limit=100", nil).body)
	if !strings.Contains(audit, "token: replaced") || !strings.Contains(audit, "token: set") {
		t.Fatalf("audit: %s", audit)
	}
	if strings.Contains(audit, "secretsecret") || strings.Contains(audit, strings.Repeat("q", 20)) {
		t.Fatalf("token in the audit log: %s", audit)
	}
}

// TestGitLabPrivateAddresses checks a GitLab on a private address is
// refused unless CRONCROW_GITLAB_ALLOW_PRIVATE is set, and that loopback
// and metadata addresses are refused either way.
func TestGitLabPrivateAddresses(t *testing.T) {
	for _, allow := range []bool{false, true} {
		e := newEnvWith(t, func(c *Config) {
			c.SecretKey = bytes.Repeat([]byte{42}, 32)
			c.GitLabAllowPrivate = allow
		})
		tr := e.server.gitlabPoller().Client.HTTP.Transport.(*http.Transport)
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
	// Through the API: a project on loopback cannot be polled, and the
	// error says why without the address.
	f := gitlabtest.New(t, "acme/ops", glToken)
	e := newEnvWith(t, func(c *Config) {
		c.SecretKey = bytes.Repeat([]byte{42}, 32)
		c.gitlabTLS = f.TLSConfig()
	})
	e.setup()
	r := e.do("POST", "/api/gitlab/projects", map[string]any{"base_url": f.BaseURL(), "path": "acme/ops", "token": glToken})
	expect(t, r, 201)
	var p gitlabProjectDTO
	r.json(t, &p)
	var res struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	e.do("POST", "/api/gitlab/projects/"+itoa(p.ID)+"/test", nil).json(t, &res)
	if res.OK || !strings.Contains(res.Error, "CRONCROW_GITLAB_ALLOW_PRIVATE") || strings.Contains(res.Error, "127.0.0.1") {
		t.Fatalf("test on loopback: %+v", res)
	}
	if len(f.Requests()) != 0 {
		t.Fatal("a request reached the fake GitLab")
	}
}

func TestGitLabConfig(t *testing.T) {
	env := func(vars map[string]string) func(string) string { return func(k string) string { return vars[k] } }
	c, err := ConfigFromEnv(env(nil))
	if err != nil || c.GitLabAllowPrivate {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	if c, err = ConfigFromEnv(env(map[string]string{"CRONCROW_GITLAB_ALLOW_PRIVATE": "true"})); err != nil || !c.GitLabAllowPrivate {
		t.Fatalf("allow private: %+v %v", c, err)
	}
	if _, err := ConfigFromEnv(env(map[string]string{"CRONCROW_GITLAB_ALLOW_PRIVATE": "maybe"})); err == nil {
		t.Error("a wrong boolean accepted")
	}
}
