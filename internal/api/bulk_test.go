package api

import (
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// bulkFixture is the team fixture with two more jobs on the host of team
// A: one moved to team B, one to a team C, and an account that is an
// editor of A and a viewer of B (not in C).
type bulkFixture struct {
	*teamFixture
	c         int64
	jobB      int64
	jobC      int64
	mixed     *testEnv
	mixedID   int64
	onlyCUser int64
}

func newBulkFixture(t *testing.T) *bulkFixture {
	t.Helper()
	f := &bulkFixture{teamFixture: newTeamFixture(t)}
	f.c = f.team("Gamma")
	expect(t, f.admin.agent(f.key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "k1", Type: protocol.JobCron, Source: "/etc/cron.d/x", Line: 1, User: "root", Schedule: "0 3 * * *", Command: "/usr/bin/" + marker + "-backup", Trackable: true},
		{Key: "k2", Type: protocol.JobCron, Source: "/etc/cron.d/x", Line: 2, User: "root", Schedule: "0 4 * * *", Command: "/usr/bin/beta-report", Trackable: true},
		{Key: "k3", Type: protocol.JobCron, Source: "/etc/cron.d/x", Line: 3, User: "root", Schedule: "0 5 * * *", Command: "/usr/bin/gamma-hidden", Trackable: true},
	}}), 204)
	var jobs paged[jobDTO]
	f.admin.do("GET", "/api/jobs?host="+itoa(f.host), nil).json(t, &jobs)
	for _, j := range jobs.Items {
		switch j.Key {
		case "k2":
			f.jobB = j.ID
		case "k3":
			f.jobC = j.ID
		}
	}
	expect(t, f.admin.do("PATCH", "/api/jobs/"+itoa(f.jobB), map[string]any{"team_id": f.b}), 200)
	expect(t, f.admin.do("PATCH", "/api/jobs/"+itoa(f.jobC), map[string]any{"team_id": f.c}), 200)
	r := f.admin.do("POST", "/api/users", map[string]any{"email": "mixed@example.com", "role": "member", "password": "long enough pw",
		"teams": []map[string]any{{"team_id": f.a, "role": store.TeamEditor}, {"team_id": f.b, "role": store.TeamViewer}}})
	expect(t, r, 201)
	var u struct {
		ID int64 `json:"id"`
	}
	r.json(t, &u)
	f.mixedID = u.ID
	f.mixed = f.admin.as("mixed@example.com", "long enough pw")
	r = f.admin.do("POST", "/api/users", map[string]any{"email": "gamma@example.com", "role": "member", "password": "long enough pw",
		"teams": []map[string]any{{"team_id": f.c, "role": store.TeamViewer}}})
	expect(t, r, 201)
	r.json(t, &u)
	f.onlyCUser = u.ID
	return f
}

type bulkOut struct {
	Updated   int          `json:"updated"`
	Unchanged int          `json:"unchanged"`
	Refused   int          `json:"refused"`
	Results   []bulkResult `json:"results"`
}

func (f *bulkFixture) bulk(as *testEnv, status int, body map[string]any) bulkOut {
	f.t.Helper()
	r := as.do("POST", "/api/jobs/bulk", body)
	expect(f.t, r, status)
	var out bulkOut
	if status == 200 {
		r.json(f.t, &out)
	}
	return out
}

func (f *bulkFixture) get(id int64) jobDTO {
	f.t.Helper()
	var j jobDTO
	f.admin.do("GET", "/api/jobs/"+itoa(id), nil).json(f.t, &j)
	return j
}

// auditCount counts the audit entries of an action about a target whose
// details hold want.
func (f *bulkFixture) auditCount(action string, targetType string, id int64, want string) int {
	f.t.Helper()
	var list paged[store.AuditEntry]
	f.admin.do("GET", "/api/audit?per_page=200&action="+action, nil).json(f.t, &list)
	n := 0
	for _, e := range list.Items {
		if e.TargetType == targetType && (id == 0 || e.TargetID != nil && *e.TargetID == id) && strings.Contains(e.Details, want) {
			n++
		}
	}
	return n
}

func statuses(out bulkOut) map[int64]string {
	m := map[int64]string{}
	for _, r := range out.Results {
		m[r.JobID] = r.Status
	}
	return m
}

func TestBulkTagsAcrossTeams(t *testing.T) {
	f := newBulkFixture(t)
	r := f.mixed.do("POST", "/api/jobs/bulk", map[string]any{"job_ids": []int64{f.job, f.jobB, f.jobC, f.job, 999999}, "action": "add_tag", "tag": "Nightly"})
	expect(t, r, 200)
	if strings.Contains(string(r.body), "gamma") {
		t.Fatalf("a job of a team the caller does not see is named: %s", r.body)
	}
	var out bulkOut
	r.json(t, &out)
	got := statuses(out)
	if len(out.Results) != 4 || got[f.job] != bulkUpdated || got[f.jobB] != bulkForbidden || got[f.jobC] != bulkNotFound || got[999999] != bulkNotFound {
		t.Fatalf("results = %+v", out.Results)
	}
	if out.Updated != 1 || out.Refused != 3 {
		t.Fatalf("counts = %+v", out)
	}
	if !contains(f.get(f.job).Tags, "nightly") || contains(f.get(f.jobB).Tags, "nightly") || contains(f.get(f.jobC).Tags, "nightly") {
		t.Fatal("tags changed where they must not")
	}
	if n := f.auditCount("job.update", "job", f.job, "tag added: nightly"); n != 1 {
		t.Fatalf("%d audit entries for the job, want 1", n)
	}
	if n := f.auditCount("job.update", "job", f.jobB, "tag added"); n != 0 {
		t.Fatalf("%d audit entries for a refused job", n)
	}
	// Again: nothing changes, nothing is recorded.
	out = f.bulk(f.mixed, 200, map[string]any{"job_ids": []int64{f.job}, "action": "add_tag", "tag": "nightly"})
	if out.Unchanged != 1 || f.auditCount("job.update", "job", f.job, "tag added: nightly") != 1 {
		t.Fatalf("second add: %+v", out)
	}
	out = f.bulk(f.mixed, 200, map[string]any{"job_ids": []int64{f.job}, "action": "remove_tag", "tag": "nightly"})
	if out.Updated != 1 || contains(f.get(f.job).Tags, "nightly") || !contains(f.get(f.job).Tags, marker) {
		t.Fatalf("remove: %+v, tags %v", out, f.get(f.job).Tags)
	}
	// Only jobs of teams the caller does not see: as if none existed.
	f.bulk(f.mixed, 404, map[string]any{"job_ids": []int64{f.jobC}, "action": "add_tag", "tag": "x"})
	// Only jobs the caller's role does not let them change.
	f.bulk(f.mixed, 403, map[string]any{"job_ids": []int64{f.jobB}, "action": "add_tag", "tag": "x"})
	f.bulk(f.as[store.TeamViewer], 403, map[string]any{"job_ids": []int64{f.job}, "action": "add_tag", "tag": "x"})
	if contains(f.get(f.job).Tags, "x") || contains(f.get(f.jobB).Tags, "x") {
		t.Fatal("a refused bulk action changed tags")
	}
}

func TestBulkValidation(t *testing.T) {
	f := newBulkFixture(t)
	ids := make([]int64, maxBulkJobs+1)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	f.bulk(f.mixed, 400, map[string]any{"job_ids": ids, "action": "add_tag", "tag": "x"})
	// Repeated ids count once.
	same := make([]int64, maxBulkJobs+1)
	for i := range same {
		same[i] = f.job
	}
	if out := f.bulk(f.mixed, 200, map[string]any{"job_ids": same, "action": "add_tag", "tag": "x"}); len(out.Results) != 1 {
		t.Fatalf("results = %+v", out.Results)
	}
	for _, body := range []map[string]any{
		{"job_ids": []int64{}, "action": "add_tag", "tag": "x"},
		{"job_ids": []int64{f.job}, "action": "explode"},
		{"job_ids": []int64{f.job}, "action": "add_tag", "tag": "Not a tag!"},
		{"job_ids": []int64{f.job}, "action": "silence"},
		{"job_ids": []int64{f.job}, "action": "silence", "duration_minutes": 0},
		{"job_ids": []int64{f.job}, "action": "silence", "duration_minutes": 60, "reason": strings.Repeat("r", 201)},
		{"job_ids": []int64{f.job}, "action": "set_owner"},
		{"job_ids": []int64{f.job}, "action": "set_owner", "owner": map[string]any{"user_id": 1, "team_id": f.a}},
		{"job_ids": []int64{f.job}, "action": "move_team"},
		{"job_ids": []int64{f.job}, "action": "move_team", "team_id": -1},
	} {
		if r := f.mixed.do("POST", "/api/jobs/bulk", body); r.status != 400 {
			t.Errorf("%v: %d %s", body, r.status, r.body)
		}
	}
}

func TestBulkOwner(t *testing.T) {
	f := newBulkFixture(t)
	out := f.bulk(f.mixed, 200, map[string]any{"job_ids": []int64{f.job, f.jobB}, "action": "set_owner", "owner": map[string]any{"user_id": f.mixedID}})
	if got := statuses(out); got[f.job] != bulkUpdated || got[f.jobB] != bulkForbidden {
		t.Fatalf("results = %+v", out.Results)
	}
	j, err := f.admin.server.Store.JobByID(t.Context(), f.job)
	if err != nil || j.OwnerUserID == nil || *j.OwnerUserID != f.mixedID {
		t.Fatalf("owner = %v (%v)", j.OwnerUserID, err)
	}
	if n := f.auditCount("job.update", "job", f.job, "owner: account "+itoa(f.mixedID)); n != 1 {
		t.Fatalf("%d audit entries", n)
	}
	// An account the caller does not see is unknown, as if it did not
	// exist.
	r := f.mixed.do("POST", "/api/jobs/bulk", map[string]any{"job_ids": []int64{f.job}, "action": "set_owner", "owner": map[string]any{"user_id": f.onlyCUser}})
	expect(t, r, 400)
	if !strings.Contains(string(r.body), "unknown account") {
		t.Fatal(string(r.body))
	}
	// The owner must see the job's team: per job.
	out = f.bulk(f.admin, 200, map[string]any{"job_ids": []int64{f.job, f.jobC}, "action": "set_owner", "owner": map[string]any{"user_id": f.onlyCUser}})
	if got := statuses(out); got[f.job] != bulkInvalid || got[f.jobC] != bulkUpdated {
		t.Fatalf("results = %+v", out.Results)
	}
	// A team owner must be the job's team.
	out = f.bulk(f.admin, 200, map[string]any{"job_ids": []int64{f.job, f.jobB}, "action": "set_owner", "owner": map[string]any{"team_id": f.a}})
	if got := statuses(out); got[f.job] != bulkUpdated || got[f.jobB] != bulkInvalid {
		t.Fatalf("results = %+v", out.Results)
	}
	// Cleared.
	out = f.bulk(f.mixed, 200, map[string]any{"job_ids": []int64{f.job}, "action": "set_owner", "owner": nil})
	if j, _ := f.admin.server.Store.JobByID(t.Context(), f.job); out.Updated != 1 || j.OwnerUserID != nil || j.OwnerTeamID != nil {
		t.Fatalf("clear: %+v", out)
	}
}

func TestBulkSilence(t *testing.T) {
	f := newBulkFixture(t)
	out := f.bulk(f.mixed, 200, map[string]any{"job_ids": []int64{f.job, f.jobB}, "action": "silence", "duration_minutes": 90, "reason": "maintenance"})
	if got := statuses(out); got[f.job] != bulkUpdated || got[f.jobB] != bulkForbidden {
		t.Fatalf("results = %+v", out.Results)
	}
	var list []silenceDTO
	f.admin.do("GET", "/api/silences", nil).json(t, &list)
	n := 0
	for _, si := range list {
		if si.JobID != nil {
			if *si.JobID == f.jobB {
				t.Fatal("a job of a team the caller only views was silenced")
			}
			if *si.JobID == f.job && si.Reason == "maintenance" {
				n++
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d silences, want 1: %+v", n, list)
	}
	if c := f.auditCount("silence.create", "silence", 0, "reason: maintenance"); c != 1 {
		t.Fatalf("%d audit entries", c)
	}
	f.bulk(f.as[store.TeamViewer], 403, map[string]any{"job_ids": []int64{f.job}, "action": "silence", "duration_minutes": 60})
}

func TestBulkMoveTeam(t *testing.T) {
	f := newBulkFixture(t)
	// Moving takes a team admin.
	f.bulk(f.mixed, 403, map[string]any{"job_ids": []int64{f.job}, "action": "move_team", "team_id": f.a})
	// An admin of A who does not see B cannot move there.
	f.bulk(f.as[store.TeamAdmin], 404, map[string]any{"job_ids": []int64{f.job}, "action": "move_team", "team_id": f.b})
	if f.get(f.job).TeamID != f.a {
		t.Fatal("the job moved")
	}
	out := f.bulk(f.admin, 200, map[string]any{"job_ids": []int64{f.job, f.jobB}, "action": "move_team", "team_id": f.c})
	if out.Updated != 2 || f.get(f.job).TeamID != f.c || f.get(f.jobB).TeamID != f.c {
		t.Fatalf("move: %+v", out)
	}
	if n := f.auditCount("job.update", "job", f.jobB, "team: "+itoa(f.c)); n != 1 {
		t.Fatalf("%d audit entries", n)
	}
	// Back to the host's team.
	out = f.bulk(f.admin, 200, map[string]any{"job_ids": []int64{f.job, f.jobB}, "action": "move_team", "team_id": nil})
	if out.Updated != 2 || f.get(f.job).TeamID != f.a || f.get(f.job).OwnTeam {
		t.Fatalf("back: %+v", out)
	}
	// A push check cannot go back to a host's team.
	check, _ := f.newCheck()
	out = f.bulk(f.admin, 200, map[string]any{"job_ids": []int64{check}, "action": "move_team", "team_id": nil})
	if got := statuses(out); got[check] != bulkInvalid || out.Results[0].Error == "" {
		t.Fatalf("push check: %+v", out.Results)
	}
}
