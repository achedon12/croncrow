package api

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/gitea/giteatest"
	"github.com/achedon12/croncrow/internal/github/githubtest"
	"github.com/achedon12/croncrow/internal/gitlab/gitlabtest"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// teamRoutes are the routes whose handler checks the caller's role in the
// team of the object (or of the new object): the least role each needs.
// TestRouteTableAuthorization refuses an accessTeam route missing here,
// and TestTeamAuthorization checks every one of them.
var teamRoutes = map[string]bool{
	"POST /api/incidents/{id}/postmortem":                true,
	"PATCH /api/postmortems/{id}":                        true,
	"DELETE /api/postmortems/{id}":                       true,
	"POST /api/postmortems/{id}/actions":                 true,
	"PATCH /api/postmortems/{id}/actions/{action}":       true,
	"DELETE /api/postmortems/{id}/actions/{action}":      true,
	"POST /api/runs/{id}/notes":                          true,
	"PATCH /api/notes/{id}":                              true,
	"DELETE /api/notes/{id}":                             true,
	"PATCH /api/teams/{id}":                              true,
	"GET /api/teams/{id}/members":                        true,
	"PUT /api/teams/{id}/members":                        true,
	"DELETE /api/teams/{id}/members/{user}":              true,
	"GET /api/teams/{id}/retention":                      true,
	"PUT /api/teams/{id}/retention":                      true,
	"DELETE /api/teams/{id}/retention":                   true,
	"POST /api/teams/{id}/retention/preview":             true,
	"PATCH /api/hosts/{id}":                              true,
	"DELETE /api/hosts/{id}":                             true,
	"POST /api/hosts/{id}/agent-update":                  true,
	"PATCH /api/jobs/{id}":                               true,
	"POST /api/jobs/{id}/full-tracking":                  true,
	"GET /api/enrollment-tokens":                         true,
	"POST /api/enrollment-tokens":                        true,
	"DELETE /api/enrollment-tokens/{id}":                 true,
	"POST /api/checks":                                   true,
	"PATCH /api/checks/{id}":                             true,
	"DELETE /api/checks/{id}":                            true,
	"POST /api/checks/{id}/rotate":                       true,
	"POST /api/silences":                                 true,
	"DELETE /api/silences/{id}":                          true,
	"POST /api/jobs/{id}/badge":                          true,
	"DELETE /api/jobs/{id}/badge":                        true,
	"POST /api/jobs/{id}/run":                            true,
	"POST /api/incidents/{id}/ack":                       true,
	"POST /api/incidents/{id}/resolve":                   true,
	"POST /api/incidents/{id}/notes":                     true,
	"POST /api/status-pages":                             true,
	"PUT /api/status-pages/{id}":                         true,
	"DELETE /api/status-pages/{id}":                      true,
	"POST /api/status-pages/{id}/rotate":                 true,
	"POST /api/ssh-hosts":                                true,
	"PATCH /api/ssh-hosts/{id}":                          true,
	"DELETE /api/ssh-hosts/{id}":                         true,
	"POST /api/ssh-hosts/{id}/confirm-host-key":          true,
	"POST /api/ssh-hosts/{id}/test":                      true,
	"POST /api/import/healthchecks":                      true,
	"POST /api/import/cronitor":                          true,
	"POST /api/chains":                                   true,
	"PATCH /api/chains/{id}":                             true,
	"DELETE /api/chains/{id}":                            true,
	"POST /api/github/repos":                             true,
	"PATCH /api/github/repos/{id}":                       true,
	"DELETE /api/github/repos/{id}":                      true,
	"POST /api/github/repos/{id}/test":                   true,
	"PUT /api/jobs/{id}/runbook":                         true,
	"POST /api/gitlab/projects":                          true,
	"PATCH /api/gitlab/projects/{id}":                    true,
	"DELETE /api/gitlab/projects/{id}":                   true,
	"POST /api/gitlab/projects/{id}/test":                true,
	"POST /api/gitea/repos":                              true,
	"PATCH /api/gitea/repos/{id}":                        true,
	"DELETE /api/gitea/repos/{id}":                       true,
	"POST /api/gitea/repos/{id}/test":                    true,
	"POST /api/duplicates/{fingerprint}/intended":        true,
	"DELETE /api/duplicates/{fingerprint}/intended":      true,
	"POST /api/jobs/{id}/hygiene/{check}/ignore":         true,
	"DELETE /api/jobs/{id}/hygiene/{check}/ignore":       true,
	"POST /api/jobs/bulk":                                true,
	"POST /api/slos":                                     true,
	"PATCH /api/slos/{id}":                               true,
	"DELETE /api/slos/{id}":                              true,
	"POST /api/holiday-calendars":                        true,
	"PATCH /api/holiday-calendars/{id}":                  true,
	"DELETE /api/holiday-calendars/{id}":                 true,
	"POST /api/holiday-calendars/{id}/entries":           true,
	"PATCH /api/holiday-calendars/{id}/entries/{entry}":  true,
	"DELETE /api/holiday-calendars/{id}/entries/{entry}": true,
	"POST /api/holiday-calendars/{id}/import":            true,
	"POST /api/holiday-calendars/{id}/jobs":              true,
	"DELETE /api/holiday-calendars/{id}/jobs/{job}":      true,

	"POST /api/status-pages/{id}/announcements":               true,
	"PATCH /api/status-pages/{id}/announcements/{ann}":        true,
	"DELETE /api/status-pages/{id}/announcements/{ann}":       true,
	"POST /api/status-pages/{id}/announcements/{ann}/updates": true,

	"POST /api/deploys":        true,
	"DELETE /api/deploys/{id}": true,

	"DELETE /api/jobs/{id}":            true,
	"POST /api/approvals/{id}/approve": true,
	"POST /api/approvals/{id}/reject":  true,
	"POST /api/approvals/{id}/cancel":  true,
}

// marker is in the names of everything of team A: a response to someone
// who does not see team A must never hold it.
const marker = "opssecret"

// teamFixture is a server with two teams, A and B, and accounts of every
// role in A plus an admin of B only (the outsider).
type teamFixture struct {
	t     *testing.T
	admin *testEnv
	a, b  int64
	as    map[string]*testEnv
	key   string // agent key of a host of A
	token string // enrollment token of A
	host  int64
	job   int64
	run   int64
	n     int
	// githubRepos: repositories made so far.
	githubRepos int
	// gitlab is the fake GitLab, gitlabProjects the projects made so far.
	gitlab         *gitlabtest.Server
	gitlabProjects int
	// gitea is the fake forge, giteaRepos the repositories made so far.
	gitea      *giteatest.Server
	giteaRepos int
	// duplicate is the fingerprint of the job's duplicate group, once
	// another host of team A runs it too.
	duplicate string
}

func newTeamFixture(t *testing.T) *teamFixture {
	t.Helper()
	gh := githubtest.New(t, "acme", marker+"-repo", ghToken)
	gh.SetWorkflows(githubtest.Workflow{ID: 11, Name: "Nightly " + marker, Path: ".github/workflows/nightly.yml", File: ghNightly})
	gl := gitlabtest.New(t, "acme/"+marker+"-project", glToken)
	gl.SetSchedules(gitlabtest.Schedule{ID: 11, Description: "Nightly " + marker, Ref: "main", Cron: "0 3 * * *"})
	gt := giteatest.New(t, "acme", marker+"-gitea", gtToken)
	gt.SetWorkflows(giteatest.Workflow{Name: "nightly.yml", File: "name: Nightly " + marker + "\n" + gtNightly[strings.Index(gtNightly, "on:"):]})
	e := newEnvWith(t, func(c *Config) {
		c.Notify.AllowLoopback = true
		c.SecretKey = bytes.Repeat([]byte{42}, 32)
		useFakeGitHub(c, gh)
		useFakeGitLab(c, gl)
		useFakeGitea(c, gt)
	})
	e.setup()
	f := &teamFixture{t: t, admin: e, as: map[string]*testEnv{}, gitlab: gl, gitea: gt}
	f.a = f.team("Ops " + marker)
	f.b = f.team("Data")
	for role, team := range map[string]int64{store.TeamViewer: f.a, store.TeamEditor: f.a, store.TeamAdmin: f.a, "outsider": f.b} {
		teamRole := role
		if role == "outsider" {
			teamRole = store.TeamAdmin
		}
		email := "team-" + role + "@example.com"
		expect(t, e.do("POST", "/api/users", map[string]any{"email": email, "role": "member", "password": "long enough pw",
			"teams": []map[string]any{{"team_id": team, "role": teamRole}}}), 201)
		f.as[role] = e.as(email, "long enough pw")
	}
	// A host of team A, with a job and a failed run.
	r := e.do("POST", "/api/enrollment-tokens", map[string]any{"name": "a", "expires_in_hours": 24, "uses": 0, "team_id": f.a})
	expect(t, r, 201)
	var tok struct {
		Token  string `json:"token"`
		TeamID int64  `json:"team_id"`
	}
	r.json(t, &tok)
	if tok.TeamID != f.a {
		t.Fatalf("token team %d", tok.TeamID)
	}
	f.token = tok.Token
	f.key, f.host = f.newHost()
	expect(t, e.agent(f.key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "k1", Type: protocol.JobCron, Source: "/etc/cron.d/x", Line: 1, User: "root", Schedule: "0 3 * * *", Command: "/usr/bin/" + marker + "-backup", Trackable: true},
	}}), 204)
	var jobs paged[jobDTO]
	e.do("GET", "/api/jobs?host="+itoa(f.host), nil).json(t, &jobs)
	if len(jobs.Items) != 1 || jobs.Items[0].TeamID != f.a {
		t.Fatalf("jobs = %+v", jobs.Items)
	}
	f.job = jobs.Items[0].ID
	expect(t, e.do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"tags": []string{marker}}), 200)
	start := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	end, code := start.Add(time.Second), 1
	expect(t, e.agent(f.key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "r1", JobKey: "k1", Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &code, Output: marker + " failed\n"},
	}}), 200)
	var runs paged[runDTO]
	e.do("GET", "/api/jobs/"+itoa(f.job)+"/runs", nil).json(t, &runs)
	if len(runs.Items) != 1 {
		t.Fatalf("runs = %+v", runs)
	}
	f.run = runs.Items[0].ID
	return f
}

func (f *teamFixture) team(name string) int64 {
	r := f.admin.do("POST", "/api/teams", map[string]string{"name": name})
	expect(f.t, r, 201)
	var t teamDTO
	r.json(f.t, &t)
	return t.ID
}

func (f *teamFixture) unique() string {
	f.n++
	return fmt.Sprintf("%s-%d", marker, f.n)
}

// newHost registers a host of team A: its agent key and id.
func (f *teamFixture) newHost() (string, int64) {
	name := f.unique()
	r := f.admin.agent("", "/register", protocol.RegisterRequest{Token: f.token, Host: protocol.HostInfo{Hostname: name, OS: "Debian 13", Timezone: "UTC"}})
	expect(f.t, r, 201)
	var reg protocol.RegisterResponse
	r.json(f.t, &reg)
	return reg.APIKey, reg.AgentID
}

func (f *teamFixture) created(path string, body any) int64 {
	r := f.admin.do("POST", path, body)
	expect(f.t, r, 201)
	var v struct {
		ID int64 `json:"id"`
	}
	r.json(f.t, &v)
	return v.ID
}

func (f *teamFixture) newCheck() (int64, string) {
	r := f.admin.do("POST", "/api/checks", map[string]any{"name": f.unique(), "period_seconds": 3600, "team_id": f.a})
	expect(f.t, r, 201)
	var c struct {
		ID    int64 `json:"id"`
		Check struct {
			PingURL string `json:"ping_url"`
		} `json:"check"`
	}
	r.json(f.t, &c)
	return c.ID, c.Check.PingURL
}

// newIncident opens an incident on a new check of team A.
// newNote has c write a note on the run of team A.
func (f *teamFixture) newNote(c *testEnv) int64 {
	var n noteDTO
	r := c.do("POST", "/api/runs/"+itoa(f.run)+"/notes", map[string]any{"body": "Note " + marker})
	expect(f.t, r, 201)
	r.json(f.t, &n)
	return n.ID
}

func (f *teamFixture) newIncident() int64 {
	id, url := f.newCheck()
	expect(f.t, f.admin.pingReq("POST", url+"/fail", ""), 200)
	var list paged[incidentDTO]
	f.admin.do("GET", "/api/incidents?status=open", nil).json(f.t, &list)
	for _, inc := range list.Items {
		if inc.JobID == id {
			return inc.ID
		}
	}
	f.t.Fatalf("no incident for check %d: %+v", id, list.Items)
	return 0
}

// newResolvedIncident opens an incident on a new check of team A and
// resolves it.
func (f *teamFixture) newResolvedIncident() int64 {
	inc := f.newIncident()
	expect(f.t, f.admin.do("POST", "/api/incidents/"+itoa(inc)+"/resolve", nil), 200)
	return inc
}

// newPostmortem writes, as a server administrator, the post-mortem of a
// resolved incident of team A, with an action: its id and the action's.
func (f *teamFixture) newPostmortem() (int64, int64) {
	r := f.admin.do("POST", "/api/incidents/"+itoa(f.newResolvedIncident())+"/postmortem", nil)
	expect(f.t, r, 201)
	var p postmortemDetailDTO
	r.json(f.t, &p)
	r = f.admin.do("POST", "/api/postmortems/"+itoa(p.ID)+"/actions", map[string]any{"text": "Watch " + marker})
	expect(f.t, r, 201)
	r.json(f.t, &p)
	return p.ID, p.Actions[0].ID
}

func (f *teamFixture) newSilence() int64 {
	r := f.admin.do("POST", "/api/silences", map[string]any{"scope": "job", "job_id": f.job, "duration_minutes": 60, "reason": f.unique()})
	expect(f.t, r, 201)
	var list []silenceDTO
	f.admin.do("GET", "/api/silences", nil).json(f.t, &list)
	return list[len(list)-1].ID
}

func (f *teamFixture) newPage() int64 {
	return f.created("/api/status-pages", map[string]any{"title": f.unique(), "team_id": f.a,
		"items": []map[string]any{{"kind": "job", "job_id": f.job, "label": "Backups"}}})
}

// newAnnouncement posts an incident on a new status page of team A: its
// path.
func (f *teamFixture) newAnnouncement() string {
	path := "/api/status-pages/" + itoa(f.newPage()) + "/announcements"
	return path + "/" + itoa(f.created(path, map[string]any{"kind": "incident", "title": "Backups " + marker, "body": "Looking"}))
}

// newRemovedJob registers a host of team A with a job its agent then no
// longer reports: the job's id.
func (f *teamFixture) newRemovedJob() int64 {
	key, host := f.newHost()
	expect(f.t, f.admin.agent(key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "gone", Type: protocol.JobCron, Source: "/etc/cron.d/x", Line: 1, User: "root", Schedule: "0 4 * * *", Command: "/usr/bin/" + f.unique()},
	}}), 204)
	expect(f.t, f.admin.agent(key, "/inventory", protocol.Inventory{}), 204)
	jobs, err := f.admin.server.Store.Jobs(f.t.Context(), store.JobFilter{HostID: host, Removed: true})
	if err != nil || len(jobs) != 1 || jobs[0].RemovedAt == nil {
		f.t.Fatalf("removed job: %+v %v", jobs, err)
	}
	return jobs[0].ID
}

// newApproval makes a pending request of action on the job of team A,
// asked by the account of email: its id.
func (f *teamFixture) newApproval(action, email string) int64 {
	a, err := f.admin.server.Store.CreateApproval(f.t.Context(), store.ApprovalInput{TeamID: f.a, Action: action, JobID: &f.job, Target: marker,
		RequestedBy: f.admin.user(email).ID, TTL: time.Hour}, time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	return a.ID
}

// newDeploy marks the job of team A: the marker's id.
func (f *teamFixture) newDeploy() int64 {
	return f.created("/api/deploys", map[string]any{"job_id": f.job, "title": "Deploy " + f.unique()})
}

func (f *teamFixture) newSSHHost() int64 {
	return f.created("/api/ssh-hosts", map[string]any{"address": "127.0.0.1", "port": 1, "username": "u", "generate_key": true, "team_id": f.a})
}

// newChain chains a new check of team A before the job of team A.
func (f *teamFixture) newChain() int64 {
	up, _ := f.newCheck()
	return f.created("/api/chains", map[string]any{"upstream_job_id": up, "downstream_job_id": f.job, "window_minutes": 30})
}

// newSLO adds an objective on the job of team A.
func (f *teamFixture) newSLO() int64 {
	return f.created("/api/slos", map[string]any{"name": "Backups " + f.unique(), "target": "job", "job_id": f.job, "success_objective": 99})
}

// newHolidayCalendar adds a holiday calendar of team A, with a holiday,
// on its tag and attached to its job; it returns the calendar and the
// holiday.
func (f *teamFixture) newHolidayCalendar() (int64, int64) {
	id := f.created("/api/holiday-calendars", map[string]any{"name": "Holidays " + f.unique(), "team_id": f.a, "timezone": "Europe/Paris",
		"tags": []string{marker}})
	entry := f.created("/api/holiday-calendars/"+itoa(id)+"/entries", map[string]any{"kind": "holiday", "label": "Day " + marker, "start": "2027-01-01"})
	expect(f.t, f.admin.do("POST", "/api/holiday-calendars/"+itoa(id)+"/jobs", map[string]any{"job_id": f.job}), 200)
	return id, entry
}

// newGitHubRepo adds a repository of team A (only the first, marker-repo,
// exists on the fake GitHub).
func (f *teamFixture) newGitHubRepo() int64 {
	name := marker + "-repo"
	if f.githubRepos > 0 {
		name = f.unique()
	}
	f.githubRepos++
	return f.created("/api/github/repos", map[string]any{"owner": "acme", "name": name, "token": ghToken, "team_id": f.a})
}

// newGitLabProject adds a project of team A (only the first,
// acme/marker-project, exists on the fake GitLab).
func (f *teamFixture) newGitLabProject() int64 {
	path := "acme/" + marker + "-project"
	if f.gitlabProjects > 0 {
		path = "acme/" + f.unique()
	}
	f.gitlabProjects++
	return f.created("/api/gitlab/projects", map[string]any{"base_url": f.gitlab.BaseURL(), "path": path, "token": glToken, "team_id": f.a})
}

// newGiteaRepo adds a repository of team A (only the first,
// acme/marker-gitea, exists on the fake forge).
func (f *teamFixture) newGiteaRepo() int64 {
	name := marker + "-gitea"
	if f.giteaRepos > 0 {
		name = f.unique()
	}
	f.giteaRepos++
	return f.created("/api/gitea/repos", map[string]any{"base_url": f.gitea.BaseURL(), "owner": "acme", "name": name, "token": gtToken, "team_id": f.a})
}

// duplicateGroup makes a host of team A run the job of team A too, once,
// and returns the fingerprint of their duplicate group.
func (f *teamFixture) duplicateGroup() string {
	if f.duplicate != "" {
		return f.duplicate
	}
	key, _ := f.newHost()
	expect(f.t, f.admin.agent(key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "k1", Type: protocol.JobCron, Source: "/etc/cron.d/x", Line: 1, User: "root", Schedule: "0 3 * * *", Command: "/usr/bin/" + marker + "-backup", Trackable: true},
	}}), 204)
	var list struct {
		Items []store.DuplicateGroup `json:"items"`
	}
	f.admin.do("GET", "/api/duplicates?include_intended=1&job="+itoa(f.job), nil).json(f.t, &list)
	if len(list.Items) != 1 {
		f.t.Fatalf("duplicates = %+v", list.Items)
	}
	f.duplicate = list.Items[0].Fingerprint
	return f.duplicate
}

func (f *teamFixture) newMember() int64 {
	u, err := f.admin.server.Store.CreateUser(f.t.Context(), f.unique()+"@example.com", "x", store.RoleMember)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.admin.server.Store.SetTeamMember(f.t.Context(), f.a, u.ID, store.TeamViewer); err != nil {
		f.t.Fatal(err)
	}
	return u.ID
}

// teamCase is a call on something of team A: the least role it takes,
// and how to make the path and body (a fresh object when the call
// consumes it).
type teamCase struct {
	need string
	make func(f *teamFixture) (string, any)
	// outsider is what an admin of another team gets (404 by default: as
	// if the object did not exist).
	outsider int
}

func teamCases() map[string]teamCase {
	id := func(path string, body any) func(f *teamFixture) (string, any) {
		return func(f *teamFixture) (string, any) {
			return strings.NewReplacer("{a}", itoa(f.a), "{host}", itoa(f.host), "{job}", itoa(f.job)).Replace(path), body
		}
	}
	return map[string]teamCase{
		"PATCH /api/teams/{id}":       {need: store.TeamAdmin, make: id("/api/teams/{a}", map[string]any{"name": "Ops " + marker})},
		"GET /api/teams/{id}/members": {need: store.TeamViewer, make: id("/api/teams/{a}/members", nil)},
		"PUT /api/teams/{id}/members": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			u, err := f.admin.server.Store.CreateUser(f.t.Context(), f.unique()+"@example.com", "x", store.RoleMember)
			if err != nil {
				f.t.Fatal(err)
			}
			return "/api/teams/" + itoa(f.a) + "/members", map[string]any{"email": u.Email, "role": "viewer"}
		}},
		"DELETE /api/teams/{id}/members/{user}": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/teams/" + itoa(f.a) + "/members/" + itoa(f.newMember()), nil
		}},
		"GET /api/teams/{id}/retention":          {need: store.TeamViewer, make: id("/api/teams/{a}/retention", nil)},
		"PUT /api/teams/{id}/retention":          {need: store.TeamAdmin, make: id("/api/teams/{a}/retention", map[string]any{"days": 90})},
		"POST /api/teams/{id}/retention/preview": {need: store.TeamAdmin, make: id("/api/teams/{a}/retention/preview", map[string]any{"days": 90})},
		"DELETE /api/teams/{id}/retention": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			if err := f.admin.server.Store.SaveRetentionRule(f.t.Context(), &store.RetentionRule{Scope: store.RetentionTeam, TeamID: &f.a, Days: 90}); err != nil {
				f.t.Fatal(err)
			}
			return "/api/teams/" + itoa(f.a) + "/retention", nil
		}},
		"POST /api/chains": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			up, _ := f.newCheck()
			return "/api/chains", map[string]any{"upstream_job_id": up, "downstream_job_id": f.job}
		}},
		"PATCH /api/chains/{id}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/chains/" + itoa(f.newChain()), map[string]any{"window_minutes": 90}
		}},
		"DELETE /api/chains/{id}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/chains/" + itoa(f.newChain()), nil
		}},
		"POST /api/slos": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/slos", map[string]any{"name": "Ops", "target": "team", "team_id": f.a, "success_objective": 99}
		}},
		"PATCH /api/slos/{id}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/slos/" + itoa(f.newSLO()), map[string]any{"window_days": 7}
		}},
		"DELETE /api/slos/{id}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/slos/" + itoa(f.newSLO()), nil
		}},
		"POST /api/holiday-calendars": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/holiday-calendars", map[string]any{"name": "Ops", "team_id": f.a}
		}},
		"PATCH /api/holiday-calendars/{id}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			id, _ := f.newHolidayCalendar()
			return "/api/holiday-calendars/" + itoa(id), map[string]any{"alert_freeze": true}
		}},
		"DELETE /api/holiday-calendars/{id}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			id, _ := f.newHolidayCalendar()
			return "/api/holiday-calendars/" + itoa(id), nil
		}},
		"POST /api/holiday-calendars/{id}/entries": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			id, _ := f.newHolidayCalendar()
			return "/api/holiday-calendars/" + itoa(id) + "/entries", map[string]any{"kind": "freeze", "label": "Freeze", "start": "2027-12-20T18:00", "end": "2028-01-03T08:00"}
		}},
		"PATCH /api/holiday-calendars/{id}/entries/{entry}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			id, entry := f.newHolidayCalendar()
			return "/api/holiday-calendars/" + itoa(id) + "/entries/" + itoa(entry), map[string]any{"label": "New Year"}
		}},
		"DELETE /api/holiday-calendars/{id}/entries/{entry}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			id, entry := f.newHolidayCalendar()
			return "/api/holiday-calendars/" + itoa(id) + "/entries/" + itoa(entry), nil
		}},
		"POST /api/holiday-calendars/{id}/import": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			id, _ := f.newHolidayCalendar()
			return "/api/holiday-calendars/" + itoa(id) + "/import", map[string]any{"content": "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nDTSTART;VALUE=DATE:20270501\r\nSUMMARY:May Day\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"}
		}},
		"POST /api/holiday-calendars/{id}/jobs": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			id, _ := f.newHolidayCalendar()
			return "/api/holiday-calendars/" + itoa(id) + "/jobs", map[string]any{"job_id": f.job}
		}},
		"DELETE /api/holiday-calendars/{id}/jobs/{job}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			id, _ := f.newHolidayCalendar()
			return "/api/holiday-calendars/" + itoa(id) + "/jobs/" + itoa(f.job), nil
		}},
		"PATCH /api/hosts/{id}": {need: store.TeamAdmin, make: id("/api/hosts/{host}", map[string]any{"tags": []string{"web"}})},
		"DELETE /api/hosts/{id}": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			_, h := f.newHost()
			return "/api/hosts/" + itoa(h), nil
		}},
		"POST /api/hosts/{id}/agent-update": {need: store.TeamAdmin, make: id("/api/hosts/{host}/agent-update", nil)},
		"PATCH /api/jobs/{id}":              {need: store.TeamEditor, make: id("/api/jobs/{job}", map[string]any{"grace_minutes": 7})},
		"POST /api/jobs/{id}/full-tracking": {need: store.TeamEditor, make: id("/api/jobs/{job}/full-tracking", map[string]any{"enabled": true})},
		"PUT /api/jobs/{id}/runbook": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/jobs/" + itoa(f.job) + "/runbook", map[string]any{"body": "# Restore " + f.unique()}
		}},
		"POST /api/enrollment-tokens": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/enrollment-tokens", map[string]any{"name": "x", "team_id": f.a}
		}},
		"DELETE /api/enrollment-tokens/{id}": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/enrollment-tokens/" + itoa(f.created("/api/enrollment-tokens", map[string]any{"name": "x", "team_id": f.a})), nil
		}},
		"POST /api/checks": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/checks", map[string]any{"name": f.unique(), "period_seconds": 3600, "team_id": f.a}
		}},
		"PATCH /api/checks/{id}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			id, _ := f.newCheck()
			return "/api/checks/" + itoa(id), map[string]any{"grace_minutes": 9}
		}},
		"DELETE /api/checks/{id}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			id, _ := f.newCheck()
			return "/api/checks/" + itoa(id), nil
		}},
		"POST /api/checks/{id}/rotate": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			id, _ := f.newCheck()
			return "/api/checks/" + itoa(id) + "/rotate", nil
		}},
		// Silencing a job of a team one does not see: as for a job that
		// does not exist.
		"POST /api/silences": {need: store.TeamEditor, outsider: http.StatusBadRequest, make: func(f *teamFixture) (string, any) {
			return "/api/silences", map[string]any{"scope": "job", "job_id": f.job, "duration_minutes": 30}
		}},
		"DELETE /api/silences/{id}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/silences/" + itoa(f.newSilence()), nil
		}},
		"POST /api/jobs/{id}/badge":   {need: store.TeamEditor, make: id("/api/jobs/{job}/badge", nil)},
		"DELETE /api/jobs/{id}/badge": {need: store.TeamEditor, make: id("/api/jobs/{job}/badge", nil)},
		"POST /api/jobs/{id}/run":     {need: store.TeamEditor, make: id("/api/jobs/{job}/run", nil)},
		"POST /api/incidents/{id}/ack": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/incidents/" + itoa(f.newIncident()) + "/ack", nil
		}},
		"POST /api/incidents/{id}/resolve": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/incidents/" + itoa(f.newIncident()) + "/resolve", nil
		}},
		"POST /api/incidents/{id}/notes": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/incidents/" + itoa(f.newIncident()) + "/notes", map[string]any{"text": "looking"}
		}},
		"POST /api/incidents/{id}/postmortem": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/incidents/" + itoa(f.newResolvedIncident()) + "/postmortem", nil
		}},
		"PATCH /api/postmortems/{id}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			id, _ := f.newPostmortem()
			return "/api/postmortems/" + itoa(id), map[string]any{"status": "published"}
		}},
		// Its author (still an editor) or a team admin deletes it: one of a
		// server administrator.
		"DELETE /api/postmortems/{id}": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			id, _ := f.newPostmortem()
			return "/api/postmortems/" + itoa(id), nil
		}},
		"POST /api/postmortems/{id}/actions": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			id, _ := f.newPostmortem()
			return "/api/postmortems/" + itoa(id) + "/actions", map[string]any{"text": "Add a disk alert"}
		}},
		"PATCH /api/postmortems/{id}/actions/{action}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			id, action := f.newPostmortem()
			return "/api/postmortems/" + itoa(id) + "/actions/" + itoa(action), map[string]any{"done": true}
		}},
		"DELETE /api/postmortems/{id}/actions/{action}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			id, action := f.newPostmortem()
			return "/api/postmortems/" + itoa(id) + "/actions/" + itoa(action), nil
		}},
		"POST /api/runs/{id}/notes": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/runs/" + itoa(f.run) + "/notes", map[string]any{"body": "looking"}
		}},
		// Only its author changes a note (or a server administrator): a
		// note of the team's editor. A team admin deletes any: a note of
		// a server administrator.
		"PATCH /api/notes/{id}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/notes/" + itoa(f.newNote(f.as[store.TeamEditor])), map[string]any{"body": "edited"}
		}},
		"DELETE /api/notes/{id}": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/notes/" + itoa(f.newNote(f.admin)), nil
		}},
		"POST /api/status-pages": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/status-pages", map[string]any{"title": f.unique(), "team_id": f.a, "items": []map[string]any{{"kind": "tag", "tag": "web", "label": "Web"}}}
		}},
		"PUT /api/status-pages/{id}": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/status-pages/" + itoa(f.newPage()), map[string]any{"title": f.unique(), "items": []map[string]any{{"kind": "tag", "tag": "web", "label": "Web"}}}
		}},
		"DELETE /api/status-pages/{id}": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/status-pages/" + itoa(f.newPage()), nil
		}},
		"POST /api/status-pages/{id}/rotate": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/status-pages/" + itoa(f.newPage()) + "/rotate", nil
		}},
		"POST /api/status-pages/{id}/announcements": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/status-pages/" + itoa(f.newPage()) + "/announcements", map[string]any{"kind": "incident", "title": f.unique(), "body": "Looking"}
		}},
		"PATCH /api/status-pages/{id}/announcements/{ann}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return f.newAnnouncement(), map[string]any{"title": f.unique()}
		}},
		"DELETE /api/status-pages/{id}/announcements/{ann}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return f.newAnnouncement(), nil
		}},
		"POST /api/status-pages/{id}/announcements/{ann}/updates": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return f.newAnnouncement() + "/updates", map[string]any{"state": "identified", "body": "Found it"}
		}},
		"POST /api/deploys": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/deploys", map[string]any{"job_id": f.job, "title": f.unique()}
		}},
		"DELETE /api/deploys/{id}": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/deploys/" + itoa(f.newDeploy()), nil
		}},
		"DELETE /api/jobs/{id}": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/jobs/" + itoa(f.newRemovedJob()), nil
		}},
		// Asked by the team's admin: its editors may answer.
		"POST /api/approvals/{id}/approve": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/approvals/" + itoa(f.newApproval(store.ApprovalRunNow, "team-admin@example.com")) + "/approve", nil
		}},
		"POST /api/approvals/{id}/reject": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/approvals/" + itoa(f.newApproval(store.ApprovalFullTracking, "team-admin@example.com")) + "/reject", map[string]any{"note": "not now"}
		}},
		// Asked by the team's editor, who cancels it.
		"POST /api/approvals/{id}/cancel": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/approvals/" + itoa(f.newApproval(store.ApprovalDeleteJob, "team-editor@example.com")) + "/cancel", nil
		}},
		"POST /api/ssh-hosts": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/ssh-hosts", map[string]any{"address": "127.0.0.1", "port": 1, "username": "u", "generate_key": true, "team_id": f.a}
		}},
		"PATCH /api/ssh-hosts/{id}": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/ssh-hosts/" + itoa(f.newSSHHost()), map[string]any{"interval_seconds": 600}
		}},
		"DELETE /api/ssh-hosts/{id}": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/ssh-hosts/" + itoa(f.newSSHHost()), nil
		}},
		"POST /api/ssh-hosts/{id}/confirm-host-key": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/ssh-hosts/" + itoa(f.newSSHHost()) + "/confirm-host-key", map[string]any{"fingerprint": "SHA256:x"}
		}},
		"POST /api/ssh-hosts/{id}/test": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/ssh-hosts/" + itoa(f.newSSHHost()) + "/test", nil
		}},
		// Imports into team A: the outsider names a team it does not see.
		"POST /api/import/healthchecks": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			useFake(f.admin.server, fakeHealthchecks(f.t, hcSample))
			return "/api/import/healthchecks", map[string]any{"api_key": hcKey, "team_id": f.a, "dry_run": false}
		}},
		"POST /api/import/cronitor": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/import/cronitor", map[string]any{"content": cronitorSample, "team_id": f.a, "dry_run": false}
		}},
		"POST /api/github/repos": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/github/repos", map[string]any{"owner": "acme", "name": f.unique(), "token": ghToken, "team_id": f.a}
		}},
		"PATCH /api/github/repos/{id}": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/github/repos/" + itoa(f.newGitHubRepo()), map[string]any{"interval_seconds": 600}
		}},
		"DELETE /api/github/repos/{id}": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/github/repos/" + itoa(f.newGitHubRepo()), nil
		}},
		"POST /api/github/repos/{id}/test": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/github/repos/" + itoa(f.newGitHubRepo()) + "/test", nil
		}},
		"POST /api/gitlab/projects": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/gitlab/projects", map[string]any{"base_url": f.gitlab.BaseURL(), "path": "acme/" + f.unique(), "token": glToken, "team_id": f.a}
		}},
		"PATCH /api/gitlab/projects/{id}": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/gitlab/projects/" + itoa(f.newGitLabProject()), map[string]any{"interval_seconds": 600}
		}},
		"DELETE /api/gitlab/projects/{id}": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/gitlab/projects/" + itoa(f.newGitLabProject()), nil
		}},
		"POST /api/duplicates/{fingerprint}/intended": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/duplicates/" + f.duplicateGroup() + "/intended", map[string]any{"note": "one per site"}
		}},
		"DELETE /api/duplicates/{fingerprint}/intended": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			path := "/api/duplicates/" + f.duplicateGroup() + "/intended"
			expect(f.t, f.admin.do("POST", path, map[string]any{}), 200)
			return path, nil
		}},
		"POST /api/jobs/{id}/hygiene/{check}/ignore": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/jobs/" + itoa(f.job) + "/hygiene/output_discarded/ignore", map[string]any{"note": marker}
		}},
		"DELETE /api/jobs/{id}/hygiene/{check}/ignore": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			path := "/api/jobs/" + itoa(f.job) + "/hygiene/root_user/ignore"
			expect(f.t, f.admin.do("POST", path, map[string]any{}), 200)
			return path, nil
		}},
		"POST /api/jobs/bulk": {need: store.TeamEditor, make: func(f *teamFixture) (string, any) {
			return "/api/jobs/bulk", map[string]any{"job_ids": []int64{f.job}, "action": "add_tag", "tag": "bulk"}
		}},
		"POST /api/gitlab/projects/{id}/test": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/gitlab/projects/" + itoa(f.newGitLabProject()) + "/test", nil
		}},
		"POST /api/gitea/repos": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/gitea/repos", map[string]any{"base_url": f.gitea.BaseURL(), "owner": "acme", "name": f.unique(), "token": gtToken, "team_id": f.a}
		}},
		"PATCH /api/gitea/repos/{id}": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/gitea/repos/" + itoa(f.newGiteaRepo()), map[string]any{"interval_seconds": 600}
		}},
		"DELETE /api/gitea/repos/{id}": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/gitea/repos/" + itoa(f.newGiteaRepo()), nil
		}},
		"POST /api/gitea/repos/{id}/test": {need: store.TeamAdmin, make: func(f *teamFixture) (string, any) {
			return "/api/gitea/repos/" + itoa(f.newGiteaRepo()) + "/test", nil
		}},
	}
}

func refused(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound
}

// TestTeamAuthorization calls every team route on something of team A as
// an admin of another team (who must not learn it exists), as each role
// of team A below the one the route needs (403), and with that role.
func TestTeamAuthorization(t *testing.T) {
	f := newTeamFixture(t)
	cases := teamCases()
	for _, rt := range f.admin.server.routes() {
		if rt.access == accessTeam {
			if _, ok := cases[rt.pattern]; !ok && rt.pattern != "GET /api/enrollment-tokens" {
				t.Errorf("%s: no case", rt.pattern)
			}
		}
	}
	roles := []string{store.TeamViewer, store.TeamEditor, store.TeamAdmin}
	for pattern, c := range cases {
		if !teamRoutes[pattern] {
			t.Errorf("%s: not in teamRoutes", pattern)
		}
		method, _, _ := strings.Cut(pattern, " ")
		path, body := c.make(f)
		want := c.outsider
		if want == 0 {
			want = http.StatusNotFound
		}
		if r := f.as["outsider"].do(method, path, body); r.status != want {
			t.Errorf("%s as an admin of another team: %d %s, want %d", pattern, r.status, r.body, want)
		} else if strings.Contains(string(r.body), marker) {
			t.Errorf("%s as an admin of another team: %s", pattern, r.body)
		}
		for _, role := range roles {
			r := f.as[role].do(method, path, body)
			if store.TeamRoleRank(role) < store.TeamRoleRank(c.need) {
				if r.status != http.StatusForbidden {
					t.Errorf("%s as %s: %d %s, want 403", pattern, role, r.status, r.body)
				}
				continue
			}
			if refused(r.status) {
				t.Errorf("%s as %s: %d %s, want access", pattern, role, r.status, r.body)
			}
			break
		}
	}
}

// TestTeamReadIsolation checks every read of something of team A, and
// every list, against an account of another team.
func TestTeamReadIsolation(t *testing.T) {
	f := newTeamFixture(t)
	ssh := f.newSSHHost()
	// A repository of A whose workflow (named after the marker) is a job.
	repo := f.newGitHubRepo()
	f.admin.server.githubPoller().Poll(t.Context(), repo)
	// A project of A whose schedule (named after the marker) is a job.
	project := f.newGitLabProject()
	f.admin.server.gitlabPoller().Poll(t.Context(), project)
	// A Gitea repository of A whose workflow (named after the marker) is a
	// job.
	gtRepo := f.newGiteaRepo()
	f.admin.server.giteaPoller().Poll(t.Context(), gtRepo)
	inc := f.newIncident()
	pm, _ := f.newPostmortem()
	f.newSilence()
	statusPage := f.newPage()
	f.newDeploy()
	f.created("/api/deploys", map[string]any{"tag": marker, "team_id": f.a, "title": "Release"})
	f.newChain()
	slo := f.newSLO()
	holidays, _ := f.newHolidayCalendar()
	expect(t, f.admin.do("POST", "/api/enrollment-tokens", map[string]any{"name": marker, "team_id": f.a}), 201)
	// Runbooks of the job of A, and of its tag (carried by no job of B).
	expect(t, f.admin.do("PUT", "/api/jobs/"+itoa(f.job)+"/runbook", map[string]any{"body": "Call " + marker}), 200)
	expect(t, f.admin.do("PUT", "/api/tag-runbooks/"+marker, map[string]any{"body": "Ask " + marker}), 200)
	for _, path := range []string{
		"/api/jobs/" + itoa(f.job) + "/runbook", "/api/jobs/" + itoa(f.job) + "/runbook/versions",
		"/api/tag-runbooks/" + marker, "/api/tag-runbooks/" + marker + "/versions",
		"/api/hosts/" + itoa(f.host), "/api/hosts/" + itoa(f.host) + "/heatmap", "/api/hosts/" + itoa(f.host) + "/agent-update",
		"/api/jobs/" + itoa(f.job), "/api/jobs/" + itoa(f.job) + "/trends", "/api/jobs/" + itoa(f.job) + "/runs",
		"/api/jobs/" + itoa(f.job) + "/runs.csv", "/api/runs/" + itoa(f.run), "/api/incidents/" + itoa(inc),
		"/api/runs/" + itoa(f.run) + "/notes", "/api/incidents/" + itoa(inc) + "/notes",
		"/api/ssh-hosts/" + itoa(ssh), "/api/teams/" + itoa(f.a) + "/members", "/api/github/repos/" + itoa(repo),
		"/api/gitlab/projects/" + itoa(project), "/api/gitea/repos/" + itoa(gtRepo),
		"/api/jobs?team=" + itoa(f.a), "/api/slos/" + itoa(slo), "/api/slos/" + itoa(slo) + "/history", "/api/slos?job=" + itoa(f.job),
		"/api/holiday-calendars/" + itoa(holidays), "/api/holiday-calendars?job=" + itoa(f.job),
		"/api/jobs/" + itoa(f.job) + "/hygiene",
		"/api/postmortems/" + itoa(pm), "/api/postmortems/" + itoa(pm) + "/export", "/api/postmortems/" + itoa(pm) + "/template",
		"/api/status-pages/" + itoa(statusPage) + "/announcements",
		"/api/deploys?job=" + itoa(f.job), "/api/deploys?host=" + itoa(f.host),
	} {
		if r := f.as["outsider"].do("GET", path, nil); r.status != http.StatusNotFound || strings.Contains(string(r.body), marker) {
			t.Errorf("GET %s as an outsider: %d %s", path, r.status, r.body)
		}
		if r := f.as[store.TeamViewer].do("GET", path, nil); r.status != http.StatusOK {
			t.Errorf("GET %s as a viewer: %d %s", path, r.status, r.body)
		}
	}
	// The live output of a run of A.
	if r := f.as["outsider"].do("GET", "/api/runs/"+itoa(f.run)+"/live", nil); r.status != http.StatusNotFound {
		t.Errorf("live output as an outsider: %d %s", r.status, r.body)
	}
	lists := []string{"/api/teams", "/api/overview", "/api/hosts", "/api/tags", "/api/jobs", "/api/alerts", "/api/checks",
		"/api/calendar", "/api/silences", "/api/incidents", "/api/reports", "/api/reports.csv", "/api/status-pages",
		"/api/ssh-hosts", "/api/github/repos", "/api/jobs?type=github", "/api/gitlab/projects", "/api/jobs?type=gitlab", "/api/gitea/repos", "/api/jobs?type=gitea", "/api/channels", "/api/enrollment-tokens", "/api/tag-owners", "/api/chains", "/api/chains?job=" + itoa(f.job),
		"/api/tag-runbooks", "/api/runs", "/api/runs?q=" + marker, "/api/slos", "/api/holiday-calendars", "/api/postmortems",
		"/api/deploys", "/api/deploys?tag=" + marker,
		"/api/search?q=" + marker,
		"/api/search?scope=output&q=" + marker, "/api/search/output?q=" + marker, "/api/search/output?mode=regex&q=" + marker}
	for _, path := range lists {
		r := f.as["outsider"].do("GET", path, nil)
		body := strings.Replace(string(r.body), `"query":"`+marker+`"`, "", 1)
		if r.status != http.StatusOK || strings.Contains(body, marker) {
			t.Errorf("GET %s as an outsider: %d %s", path, r.status, r.body)
		}
	}
	// The team's own members see them (the admin lists tokens).
	for _, path := range lists {
		who := store.TeamViewer
		if path == "/api/enrollment-tokens" {
			who = store.TeamAdmin
		}
		if path == "/api/channels" || path == "/api/tag-owners" || path == "/api/reports.csv" || path == "/api/ssh-hosts" {
			continue
		}
		if r := f.as[who].do("GET", path, nil); r.status != http.StatusOK || !strings.Contains(string(r.body), marker) {
			t.Errorf("GET %s as a %s of the team: %d %.300s", path, who, r.status, r.body)
		}
	}
}

// TestTeamTokens checks API tokens: one limited to a team reads only that
// team, one of a member reads what the member sees.
func TestTeamTokens(t *testing.T) {
	f := newTeamFixture(t)
	r := f.admin.do("POST", "/api/api-tokens", map[string]any{"name": "data only", "team_id": f.b})
	expect(t, r, 201)
	var tok struct {
		Token string `json:"token"`
	}
	r.json(t, &tok)
	for _, path := range []string{"/api/jobs", "/api/hosts", "/api/incidents", "/api/silences", "/api/overview"} {
		r := f.admin.bearer("GET", path, tok.Token, "")
		if r.status != http.StatusOK || strings.Contains(string(r.body), marker) {
			t.Errorf("GET %s with a token of team B: %d %s", path, r.status, r.body)
		}
	}
	if r := f.admin.bearer("GET", "/api/jobs/"+itoa(f.job), tok.Token, ""); r.status != http.StatusNotFound {
		t.Errorf("job of A with a token of B: %d", r.status)
	}
}

// TestTeamMoves checks moving hosts and jobs between teams takes admin
// rights in both, and what moves with them.
func TestTeamMoves(t *testing.T) {
	f := newTeamFixture(t)
	admin := f.as[store.TeamAdmin]
	// An admin of A only cannot give a host to B.
	expect(t, admin.do("PATCH", "/api/hosts/"+itoa(f.host), map[string]any{"team_id": f.b}), 404)
	expect(t, admin.do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"team_id": f.b}), 404)
	// Nor can an editor move a job within its teams.
	expect(t, f.as[store.TeamEditor].do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"team_id": f.a}), 403)
	// The server admin moves the job to B: the outsider sees it, A's
	// viewer no longer does.
	expect(t, f.admin.do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"team_id": f.b}), 200)
	expect(t, f.as["outsider"].do("GET", "/api/jobs/"+itoa(f.job), nil), 200)
	expect(t, f.as[store.TeamViewer].do("GET", "/api/jobs/"+itoa(f.job), nil), 404)
	// Its host, still in A, no longer counts it: A's members learn nothing
	// of B, not even how many jobs it has there.
	jobCount := func() int {
		var h struct {
			JobCount int `json:"job_count"`
		}
		r := f.as[store.TeamViewer].do("GET", "/api/hosts/"+itoa(f.host), nil)
		expect(t, r, 200)
		r.json(t, &h)
		return h.JobCount
	}
	moved := jobCount()
	expect(t, f.admin.do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"team_id": nil}), 200)
	if back := jobCount(); back != moved+1 {
		t.Errorf("job counts of the host: %d while the job is in B, %d once back", moved, back)
	}
	expect(t, f.admin.do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"team_id": f.b}), 200)
	// Back with its host's team.
	expect(t, f.admin.do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"team_id": nil}), 200)
	expect(t, f.as[store.TeamViewer].do("GET", "/api/jobs/"+itoa(f.job), nil), 200)
	// A host moved to B takes its jobs along.
	expect(t, f.admin.do("PATCH", "/api/hosts/"+itoa(f.host), map[string]any{"team_id": f.b}), 200)
	expect(t, f.as["outsider"].do("GET", "/api/jobs/"+itoa(f.job), nil), 200)
	expect(t, f.as[store.TeamViewer].do("GET", "/api/hosts/"+itoa(f.host), nil), 404)
	// A team with hosts cannot be deleted; an empty one can, never the
	// default team.
	expect(t, f.admin.do("DELETE", "/api/teams/"+itoa(f.b), nil), 409)
	expect(t, f.admin.do("DELETE", "/api/teams/1", nil), 409)
	empty := f.team("Empty")
	expect(t, f.as[store.TeamAdmin].do("DELETE", "/api/teams/"+itoa(empty), nil), 403)
	expect(t, f.admin.do("DELETE", "/api/teams/"+itoa(empty), nil), 204)
}

// TestTeamMembersAPI checks the members of a team: a team admin manages
// them, never server administrators, and accounts list their teams.
func TestTeamMembersAPI(t *testing.T) {
	f := newTeamFixture(t)
	admin := f.as[store.TeamAdmin]
	expect(t, admin.do("PUT", "/api/teams/"+itoa(f.a)+"/members", map[string]any{"email": "admin@example.com", "role": "viewer"}), 409)
	expect(t, admin.do("PUT", "/api/teams/"+itoa(f.a)+"/members", map[string]any{"email": "team-outsider@example.com", "role": "boss"}), 400)
	expect(t, admin.do("PUT", "/api/teams/"+itoa(f.a)+"/members", map[string]any{"email": "team-outsider@example.com", "role": "viewer"}), 200)
	// The outsider now sees A.
	expect(t, f.as["outsider"].do("GET", "/api/jobs/"+itoa(f.job), nil), 200)
	var s sessionDTO
	f.as["outsider"].do("GET", "/api/session", nil).json(t, &s)
	if len(s.Teams) != 2 {
		t.Fatalf("session teams = %+v", s.Teams)
	}
	var members []store.TeamMember
	admin.do("GET", "/api/teams/"+itoa(f.a)+"/members", nil).json(t, &members)
	if len(members) != 4 {
		t.Fatalf("members = %+v", members)
	}
	// Removed: the job is gone for them.
	var outsiderID int64
	for _, m := range members {
		if m.Email == "team-outsider@example.com" {
			outsiderID = m.UserID
		}
	}
	expect(t, admin.do("DELETE", "/api/teams/"+itoa(f.a)+"/members/"+itoa(outsiderID), nil), 204)
	expect(t, f.as["outsider"].do("GET", "/api/jobs/"+itoa(f.job), nil), 404)
	expect(t, admin.do("DELETE", "/api/teams/"+itoa(f.a)+"/members/"+itoa(outsiderID), nil), 404)
	// Accounts carry their teams; the server admin sets them all at once.
	var users []userDTO
	f.admin.do("GET", "/api/users", nil).json(t, &users)
	for _, u := range users {
		if u.Email == "team-viewer@example.com" && (len(u.Teams) != 1 || u.Teams[0].TeamID != f.a) {
			t.Errorf("viewer teams = %+v", u.Teams)
		}
	}
	var viewerID int64
	for _, u := range users {
		if u.Email == "team-viewer@example.com" {
			viewerID = u.ID
		}
	}
	expect(t, f.admin.do("PATCH", "/api/users/"+itoa(viewerID), map[string]any{"teams": []map[string]any{{"team_id": 999, "role": "viewer"}}}), 400)
	expect(t, f.admin.do("PATCH", "/api/users/"+itoa(viewerID), map[string]any{"teams": []map[string]any{{"team_id": f.a, "role": "viewer"}, {"team_id": f.a, "role": "admin"}}}), 400)
	expect(t, f.admin.do("PATCH", "/api/users/"+itoa(viewerID), map[string]any{"teams": []map[string]any{{"team_id": f.b, "role": "editor"}}}), 200)
	expect(t, f.as[store.TeamViewer].do("GET", "/api/jobs/"+itoa(f.job), nil), 404)
	// The legacy role "viewer" is a member.
	r := f.admin.do("POST", "/api/users", map[string]any{"email": "legacy@example.com", "role": "viewer", "password": "long enough pw"})
	expect(t, r, 201)
	var u userDTO
	r.json(t, &u)
	if u.Role != store.RoleMember || len(u.Teams) != 1 || u.Teams[0].TeamID != store.DefaultTeamID {
		t.Fatalf("legacy = %+v", u)
	}
}

// TestHostDeleteSparesOtherTeams checks an admin of a host's team cannot
// delete it, and the jobs with it, while one of its jobs belongs to a team
// they do not administer.
func TestHostDeleteSparesOtherTeams(t *testing.T) {
	f := newTeamFixture(t)
	admin := f.as[store.TeamAdmin]
	expect(t, f.admin.do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"team_id": f.b}), 200)
	r := admin.do("DELETE", "/api/hosts/"+itoa(f.host), nil)
	expect(t, r, 403)
	if strings.Contains(string(r.body), "Data") {
		t.Fatalf("names a team the caller does not see: %s", r.body)
	}
	// The outsider, admin of B, does not see the host.
	expect(t, f.as["outsider"].do("DELETE", "/api/hosts/"+itoa(f.host), nil), 404)
	expect(t, f.as["outsider"].do("GET", "/api/jobs/"+itoa(f.job), nil), 200)
	// Admin of both teams: allowed.
	expect(t, f.admin.do("PUT", "/api/teams/"+itoa(f.b)+"/members", map[string]any{"email": "team-admin@example.com", "role": "admin"}), 200)
	expect(t, admin.do("DELETE", "/api/hosts/"+itoa(f.host), nil), 204)
	expect(t, f.as["outsider"].do("GET", "/api/jobs/"+itoa(f.job), nil), 404)
}

// TestHostDeleteServerAdmin checks a server administrator deletes a host
// whatever the teams of its jobs.
func TestHostDeleteServerAdmin(t *testing.T) {
	f := newTeamFixture(t)
	expect(t, f.admin.do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"team_id": f.b}), 200)
	expect(t, f.admin.do("DELETE", "/api/hosts/"+itoa(f.host), nil), 204)
}

// TestHostSilenceStaysInItsTeam checks a silence of a host, set by an
// editor of its team, does not mute the jobs of that host moved to another
// team.
func TestHostSilenceStaysInItsTeam(t *testing.T) {
	f := newTeamFixture(t)
	expect(t, f.agentJobs(), 204)
	var jobs paged[jobDTO]
	f.admin.do("GET", "/api/jobs?host="+itoa(f.host), nil).json(t, &jobs)
	var other, mine int64
	for _, j := range jobs.Items {
		switch j.Command {
		case "/usr/bin/report":
			other = j.ID
		case "/usr/bin/cleanup":
			mine = j.ID
		}
	}
	expect(t, f.admin.do("PATCH", "/api/jobs/"+itoa(other), map[string]any{"team_id": f.b}), 200)
	expect(t, f.as[store.TeamEditor].do("POST", "/api/silences", map[string]any{"scope": "host", "host_id": f.host, "duration_minutes": 60}), 201)
	start := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	end, code := start.Add(time.Second), 1
	expect(t, f.admin.agent(f.key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "s1", JobKey: "k3", Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &code},
		{RunID: "s2", JobKey: "k2", Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &code},
	}}), 200)
	var alerts paged[alertDTO]
	f.admin.do("GET", "/api/alerts", nil).json(t, &alerts)
	seen := map[int64]bool{}
	for _, a := range alerts.Items {
		if a.JobID == nil || a.Kind != store.AlertFailure {
			continue
		}
		seen[*a.JobID] = true
		if *a.JobID == other && a.Silenced {
			t.Errorf("the job of team B was silenced by a silence of team A's host")
		}
		if *a.JobID == mine && !a.Silenced {
			t.Errorf("the job of team A was not silenced")
		}
	}
	if !seen[other] || !seen[mine] {
		t.Fatalf("alerts = %+v", alerts.Items)
	}
}

// agentJobs sends an inventory of two jobs on the fixture's host.
func (f *teamFixture) agentJobs() resp {
	return f.admin.agent(f.key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "k1", Type: protocol.JobCron, Source: "/etc/cron.d/x", Line: 1, User: "root", Schedule: "0 3 * * *", Command: "/usr/bin/" + marker + "-backup", Trackable: true},
		{Key: "k2", Type: protocol.JobCron, Source: "/etc/cron.d/x", Line: 2, User: "root", Schedule: "0 4 * * *", Command: "/usr/bin/report", Trackable: true},
		{Key: "k3", Type: protocol.JobCron, Source: "/etc/cron.d/x", Line: 3, User: "root", Schedule: "0 5 * * *", Command: "/usr/bin/cleanup", Trackable: true},
	}})
}

// TestTagOwnersFollowTeams checks the owners of tags, and the owners shown
// on jobs and incidents, are those the caller's teams let them see.
func TestTagOwnersFollowTeams(t *testing.T) {
	f := newTeamFixture(t)
	var users []userDTO
	f.admin.do("GET", "/api/users", nil).json(t, &users)
	var outsider int64
	for _, u := range users {
		if u.Email == "team-outsider@example.com" {
			outsider = u.ID
		}
	}
	expect(t, f.admin.do("PUT", "/api/tag-owners/data-tag", map[string]any{"team_id": f.b}), 204)
	expect(t, f.admin.do("PUT", "/api/tag-owners/data-person", map[string]any{"user_id": outsider}), 204)
	expect(t, f.admin.do("PUT", "/api/tag-owners/ops-tag", map[string]any{"team_id": f.a}), 204)
	// The job of A carries a tag owned by team B.
	expect(t, f.admin.do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"tags": []string{"data-tag"}}), 200)
	tags := func(e *testEnv) []string {
		var list []store.TagOwner
		r := e.do("GET", "/api/tag-owners", nil)
		expect(t, r, 200)
		r.json(t, &list)
		var out []string
		for _, o := range list {
			out = append(out, o.Tag)
		}
		return out
	}
	if got := strings.Join(tags(f.as[store.TeamViewer]), ","); got != "ops-tag" {
		t.Errorf("viewer of A sees %s", got)
	}
	if got := strings.Join(tags(f.as["outsider"]), ","); got != "data-person,data-tag" {
		t.Errorf("admin of B sees %s", got)
	}
	if got := strings.Join(tags(f.admin), ","); got != "data-person,data-tag,ops-tag" {
		t.Errorf("server admin sees %s", got)
	}
	// Team B owns the job through its tag: A's viewer is not told.
	r := f.as[store.TeamViewer].do("GET", "/api/jobs/"+itoa(f.job), nil)
	expect(t, r, 200)
	if strings.Contains(string(r.body), `"owner"`) || strings.Contains(string(r.body), "Data") {
		t.Errorf("job shows an owner of another team: %s", r.body)
	}
	r = f.admin.do("GET", "/api/jobs/"+itoa(f.job), nil)
	if !strings.Contains(string(r.body), `"owner"`) {
		t.Errorf("server admin does not see the owner: %s", r.body)
	}
	// Incidents of the job: the same.
	var list paged[incidentDTO]
	f.admin.do("GET", "/api/incidents", nil).json(t, &list)
	for _, inc := range list.Items {
		if inc.JobID != f.job {
			continue
		}
		r := f.as[store.TeamViewer].do("GET", "/api/incidents/"+itoa(inc.ID), nil)
		expect(t, r, 200)
		if strings.Contains(string(r.body), `"owner"`) {
			t.Errorf("incident shows an owner of another team: %s", r.body)
		}
	}
}
