package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

type heldDTO struct {
	State    string      `json:"state"`
	Approval approvalDTO `json:"approval"`
}

// approvalFixture is a team fixture whose host lets jobs run now and
// crontab edits.
func approvalFixture(t *testing.T) *teamFixture {
	f := newTeamFixture(t)
	var h hostDTO
	f.admin.do("GET", "/api/hosts/"+itoa(f.host), nil).json(t, &h)
	expect(t, f.admin.agent(f.key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: h.Hostname, Timezone: "UTC",
		AllowRunNow: true, AllowCrontabEdits: true}}), 200)
	return f
}

func (f *teamFixture) setApproval(on bool) {
	f.t.Helper()
	expect(f.t, f.as[store.TeamAdmin].do("PATCH", "/api/teams/"+itoa(f.a), map[string]any{"require_approval": on}), http.StatusOK)
}

func (f *teamFixture) count(q string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.admin.server.Store.DB.QueryRow(q, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func held(t *testing.T, r resp) approvalDTO {
	t.Helper()
	expect(t, r, http.StatusAccepted)
	var h heldDTO
	r.json(t, &h)
	if h.State != "approval_required" || h.Approval.ID == 0 || h.Approval.Status != store.ApprovalPending {
		t.Fatalf("held = %s", r.body)
	}
	return h.Approval
}

// TestApprovalSettingOff checks that a team that keeps four-eyes approval
// off (the default) sees every guarded route answer exactly as before.
func TestApprovalSettingOff(t *testing.T) {
	f := approvalFixture(t)
	editor, admin := f.as[store.TeamEditor], f.as[store.TeamAdmin]
	var teams []teamDTO
	admin.do("GET", "/api/teams", nil).json(t, &teams)
	if len(teams) != 1 || teams[0].RequireApproval || teams[0].ApprovalTTLMinutes != store.DefaultApprovalTTLMinutes {
		t.Fatalf("teams = %+v", teams)
	}
	r := editor.do("POST", "/api/jobs/"+itoa(f.job)+"/full-tracking", map[string]any{"enabled": true})
	expect(t, r, http.StatusAccepted)
	if strings.TrimSpace(string(r.body)) != `{"state":"pending"}` {
		t.Fatalf("full tracking = %s", r.body)
	}
	r = editor.do("POST", "/api/jobs/"+itoa(f.job)+"/run", nil)
	expect(t, r, http.StatusAccepted)
	var run map[string]any
	r.json(t, &run)
	if len(run) != 2 || run["state"] != "pending" || run["instruction_id"] == nil {
		t.Fatalf("run now = %s", r.body)
	}
	expect(t, admin.do("DELETE", "/api/jobs/"+itoa(f.newRemovedJob()), nil), http.StatusNoContent)
	expect(t, admin.do("DELETE", "/api/jobs/"+itoa(f.job), nil), http.StatusConflict)
	_, host := f.newHost()
	expect(t, admin.do("DELETE", "/api/hosts/"+itoa(host), nil), http.StatusNoContent)
	// A rename alone keeps its audit action and the setting.
	expect(t, admin.do("PATCH", "/api/teams/"+itoa(f.a), map[string]any{"name": "Ops " + marker}), http.StatusOK)
	expect(t, admin.do("PATCH", "/api/teams/"+itoa(f.a), map[string]any{}), http.StatusBadRequest)
	if n := f.count(`SELECT COUNT(*) FROM approval_requests`); n != 0 {
		t.Fatalf("%d requests", n)
	}
}

// TestApprovalFlow walks a team through four-eyes approval: the setting
// and who changes it, requests, who may answer them, expiry, cancelling,
// and the audit log.
func TestApprovalFlow(t *testing.T) {
	f := approvalFixture(t)
	editor, viewer, admin, outsider := f.as[store.TeamEditor], f.as[store.TeamViewer], f.as[store.TeamAdmin], f.as["outsider"]
	team := "/api/teams/" + itoa(f.a)

	// The setting: the team's admins, bounded, audited.
	expect(t, editor.do("PATCH", team, map[string]any{"require_approval": true}), http.StatusForbidden)
	expect(t, outsider.do("PATCH", team, map[string]any{"require_approval": true}), http.StatusNotFound)
	for _, ttl := range []int{0, store.MinApprovalTTLMinutes - 1, store.MaxApprovalTTLMinutes + 1} {
		expect(t, admin.do("PATCH", team, map[string]any{"require_approval": true, "approval_ttl_minutes": ttl}), http.StatusBadRequest)
	}
	r := admin.do("PATCH", team, map[string]any{"require_approval": true, "approval_ttl_minutes": 30})
	expect(t, r, http.StatusOK)
	var tm teamDTO
	r.json(t, &tm)
	if !tm.RequireApproval || tm.ApprovalTTLMinutes != 30 || !strings.HasPrefix(tm.Name, "Ops") {
		t.Fatalf("team = %+v", tm)
	}
	entries := f.audit("team.approval")
	if len(entries) != 1 || !strings.Contains(entries[0].Details, "on, requests expire after 30 minutes") || entries[0].Actor != "team-admin@example.com" {
		t.Fatalf("audit = %+v", entries)
	}

	// Run now waits; the same request twice is refused.
	jobPath := "/api/jobs/" + itoa(f.job)
	a := held(t, editor.do("POST", jobPath+"/run", nil))
	if a.Action != store.ApprovalRunNow || a.JobID == nil || *a.JobID != f.job || !a.Mine || a.RequestedBy != "team-editor@example.com" ||
		a.ExpiresAt.Sub(a.CreatedAt) != 30*time.Minute {
		t.Fatalf("request = %+v", a)
	}
	expect(t, editor.do("POST", jobPath+"/run", nil), http.StatusConflict)
	if n := f.count(`SELECT COUNT(*) FROM instructions WHERE job_id = ? AND type = 'run_now'`, f.job); n != 0 {
		t.Fatalf("%d run now instructions before approval", n)
	}
	if got := f.audit("approval.request"); len(got) != 1 || got[0].Actor != "team-editor@example.com" {
		t.Fatalf("audit = %+v", got)
	}
	// Who sees it.
	ap := "/api/approvals/" + itoa(a.ID)
	expect(t, viewer.do("GET", ap, nil), http.StatusOK)
	if r := outsider.do("GET", ap, nil); r.status != http.StatusNotFound || strings.Contains(string(r.body), marker) {
		t.Fatalf("outsider: %d %s", r.status, r.body)
	}
	if r := outsider.do("GET", "/api/approvals?status=all", nil); r.status != http.StatusOK || strings.TrimSpace(string(r.body)) != "[]" {
		t.Fatalf("outsider list: %d %s", r.status, r.body)
	}
	expect(t, outsider.do("GET", "/api/approvals?job="+itoa(f.job), nil), http.StatusNotFound)
	var list []approvalDTO
	viewer.do("GET", "/api/approvals?job="+itoa(f.job), nil).json(t, &list)
	if len(list) != 1 || list[0].ID != a.ID || list[0].Mine {
		t.Fatalf("list = %+v", list)
	}
	for _, q := range []string{"?status=later", "?limit=0", "?limit=201", "?job=x"} {
		expect(t, viewer.do("GET", "/api/approvals"+q, nil), http.StatusBadRequest)
	}

	// Who may answer: not the requester, not a viewer, not another team,
	// never an API token (even its requester's).
	expect(t, editor.do("POST", ap+"/approve", nil), http.StatusForbidden)
	expect(t, editor.do("POST", ap+"/reject", nil), http.StatusForbidden)
	expect(t, viewer.do("POST", ap+"/approve", nil), http.StatusForbidden)
	expect(t, outsider.do("POST", ap+"/approve", nil), http.StatusNotFound)
	expect(t, admin.do("POST", ap+"/cancel", nil), http.StatusForbidden)
	expect(t, admin.do("POST", ap+"/approve", map[string]any{"note": strings.Repeat("x", store.MaxApprovalNoteLen+1)}), http.StatusBadRequest)
	r = f.admin.do("POST", "/api/api-tokens", map[string]any{"name": "ci"})
	expect(t, r, http.StatusCreated)
	var tok struct {
		Token string `json:"token"`
	}
	r.json(t, &tok)
	if r := f.admin.bearer("POST", ap+"/approve", tok.Token, ""); r.status < 400 {
		t.Fatalf("approved with a token: %d %s", r.status, r.body)
	}

	// Approved once, by another editor or admin of the team: the action
	// runs as the requester.
	r = admin.do("POST", ap+"/approve", map[string]any{"note": "go"})
	expect(t, r, http.StatusOK)
	var done approvalDTO
	r.json(t, &done)
	if done.Status != store.ApprovalApproved || done.DecidedBy != "team-admin@example.com" || done.Note != "go" || done.DecidedAt == nil {
		t.Fatalf("approved = %+v", done)
	}
	expect(t, admin.do("POST", ap+"/approve", nil), http.StatusConflict)
	expect(t, editor.do("POST", ap+"/cancel", nil), http.StatusConflict)
	if n := f.count(`SELECT COUNT(*) FROM instructions WHERE job_id = ? AND type = 'run_now' AND user_id = ?`, f.job, f.admin.user("team-editor@example.com").ID); n != 1 {
		t.Fatalf("%d run now instructions as the requester", n)
	}
	if got := f.audit("job.run_now"); len(got) != 1 || got[0].Actor != "team-editor@example.com" || !strings.Contains(got[0].Details, "approved by team-admin@example.com") {
		t.Fatalf("action audit = %+v", got)
	}
	if got := f.audit("approval.approve"); len(got) != 1 || got[0].Actor != "team-admin@example.com" {
		t.Fatalf("approve audit = %+v", got)
	}

	// Expired requests cannot be approved, and are listed as expired.
	a = held(t, editor.do("POST", jobPath+"/full-tracking", map[string]any{"enabled": true}))
	if a.Enabled == nil || !*a.Enabled {
		t.Fatalf("request = %+v", a)
	}
	if _, err := f.admin.server.Store.DB.Exec(`UPDATE approval_requests SET expires_at = ? WHERE id = ?`, time.Now().Add(-time.Second).Unix(), a.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, admin.do("POST", "/api/approvals/"+itoa(a.ID)+"/approve", nil), http.StatusGone)
	viewer.do("GET", "/api/approvals?status=recent", nil).json(t, &list)
	if len(list) != 2 || list[0].ID != a.ID || list[0].Status != store.ApprovalExpired {
		t.Fatalf("recent = %+v", list)
	}
	if got := f.audit("approval.expire"); len(got) != 1 || *got[0].TargetID != a.ID {
		t.Fatalf("expire audit = %+v", got)
	}
	if n := f.count(`SELECT COUNT(*) FROM instructions WHERE job_id = ? AND type = 'full_tracking'`, f.job); n != 0 {
		t.Fatalf("%d tracking instructions", n)
	}

	// Rejected, and cancelled by its requester.
	a = held(t, editor.do("POST", jobPath+"/full-tracking", map[string]any{"enabled": true}))
	r = f.admin.do("POST", "/api/approvals/"+itoa(a.ID)+"/reject", map[string]any{"note": "freeze"})
	expect(t, r, http.StatusOK)
	r.json(t, &done)
	// A server administrator is not a member: never named.
	if done.Status != store.ApprovalRejected || done.DecidedBy != "" || done.DecidedByID == nil {
		t.Fatalf("rejected = %+v", done)
	}
	removed := f.newRemovedJob()
	a = held(t, admin.do("DELETE", "/api/jobs/"+itoa(removed), nil))
	expect(t, editor.do("POST", "/api/approvals/"+itoa(a.ID)+"/cancel", nil), http.StatusForbidden)
	expect(t, admin.do("POST", "/api/approvals/"+itoa(a.ID)+"/cancel", nil), http.StatusOK)
	expect(t, admin.do("POST", "/api/approvals/"+itoa(a.ID)+"/approve", nil), http.StatusForbidden)
	expect(t, editor.do("POST", "/api/approvals/"+itoa(a.ID)+"/approve", nil), http.StatusConflict)
	if _, err := f.admin.server.Store.JobByID(t.Context(), removed); err != nil {
		t.Fatalf("job deleted: %v", err)
	}
	// Deleting a job: asked by an admin, approved by an editor.
	a = held(t, admin.do("DELETE", "/api/jobs/"+itoa(removed), nil))
	expect(t, editor.do("POST", "/api/approvals/"+itoa(a.ID)+"/approve", nil), http.StatusOK)
	if _, err := f.admin.server.Store.JobByID(t.Context(), removed); err == nil {
		t.Fatal("job not deleted")
	}
	if got, _ := f.admin.server.Store.ApprovalByID(t.Context(), a.ID); got.Status != store.ApprovalApproved || got.JobID != nil || got.TeamID != f.a {
		t.Fatalf("after the deletion = %+v", got)
	}
	// Deleting a host.
	_, host := f.newHost()
	a = held(t, admin.do("DELETE", "/api/hosts/"+itoa(host), nil))
	expect(t, f.admin.do("POST", "/api/approvals/"+itoa(a.ID)+"/approve", nil), http.StatusOK)
	expect(t, f.admin.do("GET", "/api/hosts/"+itoa(host), nil), http.StatusNotFound)

	// A requester who leaves the team is no longer named, and their
	// request can no longer run.
	a = held(t, editor.do("POST", jobPath+"/full-tracking", map[string]any{"enabled": true}))
	ed := f.admin.user("team-editor@example.com")
	expect(t, f.admin.do("DELETE", team+"/members/"+itoa(ed.ID), nil), http.StatusNoContent)
	var got approvalDTO
	viewer.do("GET", "/api/approvals/"+itoa(a.ID), nil).json(t, &got)
	if got.RequestedBy != "" || got.RequestedByID == nil || strings.Contains(string(viewer.do("GET", "/api/approvals?status=all", nil).body), "team-editor@") {
		t.Fatalf("former member named: %+v", got)
	}
	expect(t, admin.do("POST", "/api/approvals/"+itoa(a.ID)+"/approve", nil), http.StatusConflict)

	// Off again: as before.
	f.setApproval(false)
	r = admin.do("POST", jobPath+"/full-tracking", map[string]any{"enabled": false})
	expect(t, r, http.StatusAccepted)
	if strings.TrimSpace(string(r.body)) != `{"state":"pending"}` {
		t.Fatalf("full tracking = %s", r.body)
	}
}

// TestApprovalRunsOnce approves the same request from two sessions at
// once: the action runs once, the other answer is refused.
func TestApprovalRunsOnce(t *testing.T) {
	f := approvalFixture(t)
	f.setApproval(true)
	a := held(t, f.as[store.TeamEditor].do("POST", "/api/jobs/"+itoa(f.job)+"/full-tracking", map[string]any{"enabled": true}))
	var wg sync.WaitGroup
	statuses := make([]int, 4)
	for i := range statuses {
		who := f.as[store.TeamAdmin]
		if i%2 == 1 {
			who = f.admin
		}
		wg.Go(func() { statuses[i] = who.do("POST", "/api/approvals/"+itoa(a.ID)+"/approve", nil).status })
	}
	wg.Wait()
	ok := 0
	for _, s := range statuses {
		switch s {
		case http.StatusOK:
			ok++
		case http.StatusConflict:
		default:
			t.Fatalf("statuses %v", statuses)
		}
	}
	if ok != 1 {
		t.Fatalf("statuses %v", statuses)
	}
	if n := f.count(`SELECT COUNT(*) FROM instructions WHERE job_id = ? AND type = 'full_tracking'`, f.job); n != 1 {
		t.Fatalf("%d tracking instructions", n)
	}
	if n := len(f.audit("job.full_tracking")); n != 1 {
		t.Fatalf("%d audit entries", n)
	}
}

// TestApprovalFollowsTheJob moves a job with a pending request to another
// team: the request goes with it, for listing, answering and bounds.
func TestApprovalFollowsTheJob(t *testing.T) {
	f := approvalFixture(t)
	f.setApproval(true)
	a := held(t, f.as[store.TeamEditor].do("POST", "/api/jobs/"+itoa(f.job)+"/run", nil))
	expect(t, f.admin.do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"team_id": f.b}), http.StatusOK)
	ap := "/api/approvals/" + itoa(a.ID)
	expect(t, f.as[store.TeamAdmin].do("GET", ap, nil), http.StatusNotFound)
	expect(t, f.as[store.TeamAdmin].do("POST", ap+"/approve", nil), http.StatusNotFound)
	var list []approvalDTO
	f.as[store.TeamViewer].do("GET", "/api/approvals", nil).json(t, &list)
	if len(list) != 0 {
		t.Fatalf("old team still lists %+v", list)
	}
	f.as["outsider"].do("GET", "/api/approvals", nil).json(t, &list)
	if len(list) != 1 || list[0].TeamID != f.b || list[0].RequestedBy != "" {
		t.Fatalf("new team lists %+v", list)
	}
	// Team A's bound no longer counts it.
	removed := f.newRemovedJob()
	for range store.MaxPendingApprovalsPerTeam - 1 {
		if _, err := f.admin.server.Store.DB.Exec(`INSERT INTO approval_requests (team_id, action, target, created_at, expires_at) VALUES (?, 'run_now', 'x', ?, ?)`,
			f.a, time.Now().Unix(), time.Now().Add(time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	held(t, f.as[store.TeamAdmin].do("DELETE", "/api/jobs/"+itoa(removed), nil))
	r := f.as[store.TeamAdmin].do("DELETE", "/api/jobs/"+itoa(f.newRemovedJob()), nil)
	expect(t, r, http.StatusConflict)
	if !strings.Contains(string(r.body), "too many") {
		t.Fatalf("bound: %s", r.body)
	}
	// The requester no longer edits the job's team: the new team's admin
	// cannot run it on their behalf.
	expect(t, f.as["outsider"].do("POST", ap+"/approve", nil), http.StatusConflict)
	var got store.ApprovalRequest
	if err := json.Unmarshal(f.as["outsider"].do("GET", ap, nil).body, &got); err != nil || got.Status != store.ApprovalPending {
		t.Fatalf("request = %+v %v", got, err)
	}
}

// audit lists the audit log entries of an action, newest first.
func (f *teamFixture) audit(action string) []store.AuditEntry {
	f.t.Helper()
	list, _, err := f.admin.server.Store.Audit(f.t.Context(), store.AuditFilter{Action: action, Limit: 50})
	if err != nil {
		f.t.Fatal(err)
	}
	return list
}
