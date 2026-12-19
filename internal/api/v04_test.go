package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/backup"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// v04Env is a server with one agent and two jobs: a crontab line and a
// timer.
type v04Env struct {
	*testEnv
	key            string
	backupID, cert int64
}

func newV04Env(t *testing.T, allowRunNow bool) *v04Env {
	t.Helper()
	e := newEnv(t)
	e.setup()
	_, key := e.enroll()
	expect(t, e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1", Timezone: "UTC", AllowRunNow: allowRunNow}}), 200)
	expect(t, e.agent(key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "k-backup", Type: protocol.JobCron, Source: "/etc/cron.d/backup", Line: 3, User: "root", Schedule: "30 3 * * *", Command: "/usr/local/bin/backup.sh --all", Trackable: true},
		{Key: "k-cert", Type: protocol.JobTimer, Source: "certbot.timer", Unit: "certbot.timer", Service: "certbot.service", Schedule: "OnCalendar=daily", Command: "/usr/bin/certbot -q renew"},
	}}), 204)
	v := &v04Env{testEnv: e, key: key}
	var jobs paged[jobDTO]
	e.do("GET", "/api/jobs", nil).json(t, &jobs)
	for _, j := range jobs.Items {
		switch j.Label {
		case "backup":
			v.backupID = j.ID
		case "certbot":
			v.cert = j.ID
		}
	}
	if v.backupID == 0 || v.cert == 0 {
		t.Fatalf("jobs = %+v", jobs.Items)
	}
	return v
}

// run reports a finished run of k-backup.
func (v *v04Env) run(id string, code int, output string, at time.Time) {
	v.t.Helper()
	end := at.Add(time.Second)
	r := v.agent(v.key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: id, JobKey: "k-backup", Source: protocol.SourceWrapper, StartedAt: at, EndedAt: &end, ExitCode: &code, Output: output},
	}})
	expect(v.t, r, 200)
}

func (v *v04Env) job(id int64) jobDTO {
	v.t.Helper()
	var j jobDTO
	r := v.do("GET", "/api/jobs/"+itoa(id), nil)
	expect(v.t, r, 200)
	r.json(v.t, &j)
	return j
}

func (v *v04Env) auditActions() []string {
	v.t.Helper()
	var list paged[store.AuditEntry]
	r := v.do("GET", "/api/audit?per_page=200", nil)
	expect(v.t, r, 200)
	r.json(v.t, &list)
	out := make([]string, 0, len(list.Items))
	for _, a := range list.Items {
		out = append(out, a.Action)
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestEveryChangeIsAudited(t *testing.T) {
	s := &Server{}
	for _, rt := range s.routes() {
		method, path, _ := strings.Cut(rt.pattern, " ")
		if !isStateChanging(method) || !strings.HasPrefix(path, "/api/") || rt.access == accessPublic || rt.access == accessAgent {
			continue
		}
		if _, ok := auditActions[rt.pattern]; !ok {
			t.Errorf("%s changes something and has no audit action", rt.pattern)
		}
	}
	for p := range auditActions {
		found := false
		for _, rt := range s.routes() {
			found = found || rt.pattern == p
		}
		if !found {
			t.Errorf("audit action for %s, which is no route", p)
		}
	}
}

func TestRunNow(t *testing.T) {
	v := newV04Env(t, false)
	// The agent does not allow it.
	if j := v.job(v.backupID); j.Runnable {
		t.Fatalf("runnable without allow_run_now: %+v", j)
	}
	expect(t, v.do("POST", "/api/jobs/"+itoa(v.backupID)+"/run", nil), 409)

	expect(t, v.agent(v.key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1", Timezone: "UTC", AllowRunNow: true}}), 200)
	if j := v.job(v.backupID); !j.Runnable || j.RunNow != nil {
		t.Fatalf("job = %+v", j)
	}
	r := v.do("POST", "/api/jobs/"+itoa(v.backupID)+"/run", nil)
	expect(t, r, 202)
	// One at a time.
	expect(t, v.do("POST", "/api/jobs/"+itoa(v.backupID)+"/run", nil), 409)
	if j := v.job(v.backupID); j.RunNow == nil || j.RunNow.State != "pending" || j.RunNow.RequestedBy == "" {
		t.Fatalf("run_now = %+v", j.RunNow)
	}

	// The agent gets the job's key and nothing else.
	var hb protocol.HeartbeatResponse
	r = v.agent(v.key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1", Timezone: "UTC", AllowRunNow: true}})
	expect(t, r, 200)
	r.json(t, &hb)
	if len(hb.Instructions) != 1 || hb.Instructions[0].Type != protocol.InstructionRunNow || hb.Instructions[0].JobKey != "k-backup" {
		t.Fatalf("instructions = %+v", hb.Instructions)
	}
	// Never sent twice.
	r = v.agent(v.key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1", Timezone: "UTC", AllowRunNow: true}})
	var hb2 protocol.HeartbeatResponse
	r.json(t, &hb2)
	if len(hb2.Instructions) != 0 {
		t.Fatalf("sent again: %+v", hb2.Instructions)
	}
	expect(t, v.agent(v.key, "/instructions/"+itoa(hb.Instructions[0].ID)+"/result", protocol.InstructionResult{OK: true}), 204)
	if j := v.job(v.backupID); j.RunNow == nil || j.RunNow.State != "started" {
		t.Fatalf("run_now = %+v", j.RunNow)
	}
	// Running full tracking still works next to it.
	if j := v.job(v.backupID); j.FullTrackingPending {
		t.Fatalf("full tracking touched: %+v", j)
	}

	// The run comes back marked manual, and does not open an incident.
	start := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	end, code := start.Add(time.Second), 1
	expect(t, v.agent(v.key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "w-aaaaaaaaaaaaaaaaaaaaaaaa", JobKey: "k-backup", Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &code, Manual: true},
	}}), 200)
	var runs paged[runDTO]
	v.do("GET", "/api/jobs/"+itoa(v.backupID)+"/runs", nil).json(t, &runs)
	if runs.Total != 1 || !runs.Items[0].Manual {
		t.Fatalf("runs = %+v", runs.Items)
	}
	if !contains(v.auditActions(), "job.run_now") {
		t.Fatalf("audit = %v", v.auditActions())
	}

	// A failed start is shown.
	r = v.do("POST", "/api/jobs/"+itoa(v.cert)+"/run", nil)
	expect(t, r, 202)
	r = v.agent(v.key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1", Timezone: "UTC", AllowRunNow: true}})
	r.json(t, &hb)
	expect(t, v.agent(v.key, "/instructions/"+itoa(hb.Instructions[0].ID)+"/result", protocol.InstructionResult{Error: "systemd is not running on this host"}), 204)
	if j := v.job(v.cert); j.RunNow == nil || j.RunNow.State != "failed" || !strings.Contains(j.RunNow.Error, "systemd") {
		t.Fatalf("run_now = %+v", j.RunNow)
	}

	// Rate limited per admin.
	limited := false
	for i := 0; i < 20 && !limited; i++ {
		r := v.do("POST", "/api/jobs/"+itoa(v.cert)+"/run", nil)
		limited = r.status == http.StatusTooManyRequests
		if r.status == 202 {
			v.agent(v.key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1", Timezone: "UTC", AllowRunNow: true}}).json(t, &hb)
			for _, in := range hb.Instructions {
				v.agent(v.key, "/instructions/"+itoa(in.ID)+"/result", protocol.InstructionResult{OK: true})
			}
		}
	}
	if !limited {
		t.Fatal("run now is not rate limited")
	}

	// API tokens cannot start jobs.
	var tok struct {
		Token string `json:"token"`
	}
	v.do("POST", "/api/api-tokens", map[string]any{"name": "ci"}).json(t, &tok)
	r = v.do("POST", "/api/jobs/"+itoa(v.backupID)+"/run", nil, "Authorization", "Bearer "+tok.Token)
	if r.status == 202 {
		t.Fatal("an API token started a job")
	}
}

func TestOutputAssertionsAndIncidents(t *testing.T) {
	v := newV04Env(t, false)
	path := "/api/jobs/" + itoa(v.backupID)
	expect(t, v.do("PATCH", path, map[string]any{"output_failure_pattern": "(unclosed"}), 400)
	expect(t, v.do("PATCH", path, map[string]any{"output_failure_pattern": strings.Repeat("a", 513)}), 400)
	expect(t, v.do("PATCH", path, map[string]any{"output_failure_pattern": "(?i)disk full", "output_success_pattern": "done"}), 200)
	if j := v.job(v.backupID); j.OutputFailurePattern != "(?i)disk full" || j.OutputSuccessPattern != "done" {
		t.Fatalf("job = %+v", j)
	}

	now := time.Now().UTC().Truncate(time.Second)
	// Exit 0, but the output says otherwise.
	v.run("w-1", 0, "Disk full on /var\n", now.Add(-50*time.Minute))
	var runs paged[runDTO]
	v.do("GET", path+"/runs", nil).json(t, &runs)
	if runs.Items[0].Status != "failed" || runs.Items[0].FailureReason == nil || runs.Items[0].FailureReason.Rule != "matched" {
		t.Fatalf("run = %+v", runs.Items[0])
	}
	// Exit 0 without the expected word.
	v.run("w-2", 0, "nothing\n", now.Add(-40*time.Minute))
	v.do("GET", path+"/runs", nil).json(t, &runs)
	if runs.Items[0].Status != "failed" || runs.Items[0].FailureReason == nil || runs.Items[0].FailureReason.Rule != "missing" {
		t.Fatalf("run = %+v", runs.Items[0])
	}

	// Both failures are one incident.
	var list paged[incidentDTO]
	v.do("GET", "/api/incidents", nil).json(t, &list)
	if list.Total != 1 || list.Items[0].Failures != 2 || list.Items[0].Status != "open" || list.Items[0].JobID != v.backupID {
		t.Fatalf("incidents = %+v", list)
	}
	id := list.Items[0].ID
	if j := v.job(v.backupID); j.ActiveIncident == nil || j.ActiveIncident.ID != id {
		t.Fatalf("active incident = %+v", j.ActiveIncident)
	}
	var alerts paged[alertDTO]
	v.do("GET", "/api/alerts", nil).json(t, &alerts)
	if len(alerts.Items) == 0 || alerts.Items[0].IncidentID == nil || *alerts.Items[0].IncidentID != id {
		t.Fatalf("alerts = %+v", alerts.Items)
	}

	ip := "/api/incidents/" + itoa(id)
	expect(t, v.do("POST", ip+"/notes", map[string]any{"text": ""}), 400)
	expect(t, v.do("POST", ip+"/notes", map[string]any{"text": "looking at the disk"}), 200)
	expect(t, v.do("POST", ip+"/ack", nil), 200)
	expect(t, v.do("POST", ip+"/ack", nil), 409)
	var inc incidentDTO
	v.do("GET", ip, nil).json(t, &inc)
	if inc.Status != "acknowledged" || inc.AcknowledgedBy == nil || inc.AcknowledgedBy.Kind != "user" || len(inc.Events) < 3 || len(inc.Notes) != 1 {
		t.Fatalf("incident = %+v", inc)
	}
	v.do("GET", "/api/incidents?status=open", nil).json(t, &list)
	if list.Total != 0 {
		t.Fatalf("open = %+v", list)
	}
	expect(t, v.do("GET", "/api/incidents?status=weird", nil), 400)
	v.do("GET", "/api/incidents?status=all", nil).json(t, &list)
	if list.Total != 1 {
		t.Fatalf("all = %+v", list)
	}

	// A good run resolves it.
	v.run("w-3", 0, "done\n", now.Add(-30*time.Minute))
	v.do("GET", ip, nil).json(t, &inc)
	if inc.Status != "resolved" || inc.Events[len(inc.Events)-1].Kind != "recovered" {
		t.Fatalf("incident = %+v", inc)
	}
	expect(t, v.do("POST", ip+"/resolve", nil), 409)

	// The next failure opens a new one, resolved by hand.
	v.run("w-4", 1, "", now.Add(-20*time.Minute))
	v.do("GET", "/api/incidents?status=active", nil).json(t, &list)
	if list.Total != 1 || list.Items[0].ID == id {
		t.Fatalf("incidents = %+v", list)
	}
	expect(t, v.do("POST", "/api/incidents/"+itoa(list.Items[0].ID)+"/resolve", map[string]any{"note": "known, fixed"}), 200)
	actions := v.auditActions()
	for _, a := range []string{"job.update", "note.create", "incident.acknowledge", "incident.resolve"} {
		if !contains(actions, a) {
			t.Errorf("audit lacks %s: %v", a, actions)
		}
	}
}

// hook records the JSON bodies a webhook channel receives.
type hook struct {
	mu     sync.Mutex
	bodies []map[string]any
	srv    *httptest.Server
}

func newHook(t *testing.T) *hook {
	h := &hook{}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		h.mu.Lock()
		h.bodies = append(h.bodies, m)
		h.mu.Unlock()
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *hook) all() []map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]map[string]any(nil), h.bodies...)
}

func TestAckLinksAndEscalation(t *testing.T) {
	v := newV04Env(t, false)
	expect(t, v.do("PUT", "/api/settings", map[string]any{"public_url": v.srv.URL}), 200)
	first, second := newHook(t), newHook(t)
	var c1, c2 struct {
		ID int64 `json:"id"`
	}
	v.do("POST", "/api/channels", map[string]any{"name": "Ops hook", "type": "webhook", "config": map[string]string{"url": first.srv.URL}, "events": []string{"failure"}}).json(t, &c1)
	v.do("POST", "/api/channels", map[string]any{"name": "On call", "type": "webhook", "config": map[string]string{"url": second.srv.URL}, "events": []string{"recovered"}}).json(t, &c2)

	expect(t, v.do("POST", "/api/escalations", map[string]any{"name": "x", "match": "channel", "channel_id": c1.ID, "after_minutes": 5, "target_channel_id": c1.ID}), 400)
	expect(t, v.do("POST", "/api/escalations", map[string]any{"name": "x", "match": "tag", "tag": "Not A Tag", "after_minutes": 5, "target_channel_id": c2.ID}), 400)
	expect(t, v.do("POST", "/api/escalations", map[string]any{"name": "x", "match": "all", "after_minutes": 0, "target_channel_id": c2.ID}), 400)
	var rule store.EscalationRule
	r := v.do("POST", "/api/escalations", map[string]any{"name": "Page on call", "match": "channel", "channel_id": c1.ID, "after_minutes": 30, "target_channel_id": c2.ID})
	expect(t, r, 201)
	r.json(t, &rule)

	v.run("w-1", 1, "boom", time.Now().Add(-time.Minute).UTC().Truncate(time.Second))
	got := first.all()
	if len(got) != 1 || got[0]["incident_id"] == nil || got[0]["ack_url"] == nil || !strings.Contains(got[0]["message"].(string), "/incidents/") {
		t.Fatalf("webhook = %+v", got)
	}
	ack := got[0]["ack_url"].(string)
	if !strings.HasPrefix(ack, v.srv.URL+"/ack/") {
		t.Fatalf("ack url = %s", ack)
	}

	// Not yet due.
	v.server.Monitor.CheckEscalations(t.Context())
	if len(second.all()) != 0 {
		t.Fatal("escalated too early")
	}
	// Due: sent once to the target channel.
	v.server.Monitor.Now = func() time.Time { return time.Now().Add(31 * time.Minute) }
	v.server.Monitor.CheckEscalations(t.Context())
	v.server.Monitor.CheckEscalations(t.Context())
	esc := second.all()
	if len(esc) != 1 || esc[0]["escalated"] != true || esc[0]["ack_url"] == nil {
		t.Fatalf("escalations = %+v", esc)
	}
	v.server.Monitor.Now = nil

	anon := &testEnv{t: t, srv: v.srv, server: v.server, client: &http.Client{}}
	path := strings.TrimPrefix(ack, v.srv.URL)
	// The page acknowledges nothing by itself (mail scanners open links).
	r = anon.do("GET", path, nil)
	expect(t, r, 200)
	if csp := r.header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "form-action 'self'") {
		t.Fatalf("csp = %q", csp)
	}
	if !strings.Contains(string(r.body), "<form") || strings.Contains(string(r.body), "/usr/local/bin/backup.sh") {
		t.Fatalf("page = %s", r.body)
	}
	var inc incidentDTO
	v.do("GET", "/api/incidents/"+itoa(int64(got[0]["incident_id"].(float64))), nil).json(t, &inc)
	if inc.Status != "open" {
		t.Fatalf("acknowledged by a GET: %+v", inc)
	}
	// Cross-site posts are refused.
	expect(t, anon.do("POST", path, nil, "Origin", "https://evil.example.com"), 403)
	r = anon.do("POST", path, nil, "Origin", v.srv.URL)
	expect(t, r, 200)
	v.do("GET", "/api/incidents/"+itoa(inc.ID), nil).json(t, &inc)
	if inc.Status != "acknowledged" || inc.AcknowledgedBy == nil || inc.AcknowledgedBy.Kind != "link" || inc.AcknowledgedBy.Name != "Ops hook" {
		t.Fatalf("incident = %+v", inc)
	}
	// Single use, and no session comes with it.
	expect(t, anon.do("POST", path, nil, "Origin", v.srv.URL), 409)
	expect(t, anon.do("GET", "/api/session", nil), 401)
	expect(t, anon.do("GET", "/api/incidents", nil), 401)
	expect(t, anon.do("GET", "/ack/"+strings.Repeat("a", 32), nil), 404)
	expect(t, anon.do("GET", "/ack/short", nil), 404)
	if !contains(v.auditActions(), "incident.acknowledge") {
		t.Fatal("link acknowledgement not audited")
	}

	// Rules can be listed, changed and deleted.
	var rules []store.EscalationRule
	v.do("GET", "/api/escalations", nil).json(t, &rules)
	if len(rules) != 1 || rules[0].AfterMinutes != 30 {
		t.Fatalf("rules = %+v", rules)
	}
	expect(t, v.do("PUT", "/api/escalations/"+itoa(rule.ID), map[string]any{"name": "All", "match": "all", "after_minutes": 10, "target_channel_id": c2.ID, "enabled": false}), 200)
	expect(t, v.do("DELETE", "/api/escalations/"+itoa(rule.ID), nil), 204)
	expect(t, v.do("DELETE", "/api/escalations/"+itoa(rule.ID), nil), 404)
}

func TestReportsAndCSV(t *testing.T) {
	v := newV04Env(t, false)
	now := time.Now().UTC().Truncate(time.Second)
	v.run("w-1", 0, "", now.Add(-3*time.Hour))
	v.run("w-2", 1, "", now.Add(-2*time.Hour))
	v.run("w-3", 0, "", now.Add(-1*time.Hour))
	expect(t, v.do("GET", "/api/reports?days=5", nil), 400)
	expect(t, v.do("GET", "/api/reports?host=x", nil), 400)
	var rep reportDTO
	r := v.do("GET", "/api/reports?days=7", nil)
	expect(t, r, 200)
	r.json(t, &rep)
	if rep.Days != 7 || rep.Totals.Runs != 3 || rep.Totals.Failed != 1 || rep.Totals.SuccessRate == nil || *rep.Totals.SuccessRate < 0.66 || *rep.Totals.SuccessRate > 0.67 {
		t.Fatalf("report = %+v", rep.Totals)
	}
	if len(rep.Hosts) != 1 || rep.Hosts[0].Key != "web-1" || len(rep.MostFailing) != 1 || rep.MostFailing[0].Label != "backup" || len(rep.Slowest) != 1 {
		t.Fatalf("report = %+v", rep)
	}
	r = v.do("GET", "/api/reports.csv?days=30", nil)
	expect(t, r, 200)
	lines := strings.Split(strings.TrimSpace(string(r.body)), "\n")
	if !strings.HasPrefix(lines[0], "job_id,host,job,type,tags,runs") || len(lines) != 2 || !strings.Contains(r.header.Get("Content-Disposition"), "croncrow-report-jobs-30d") {
		t.Fatalf("csv = %s", r.body)
	}
	r = v.do("GET", "/api/reports.csv?group=hosts", nil)
	if !strings.HasPrefix(string(r.body), "host,jobs,runs") {
		t.Fatalf("csv = %s", r.body)
	}
	expect(t, v.do("GET", "/api/reports.csv?group=users", nil), 400)
	if csvCell("=cmd|' /C calc'!A0") != "'=cmd|' /C calc'!A0" || csvCell("db-1") != "db-1" {
		t.Fatal("formula cells are not neutralised")
	}
}

func TestAuditLogKeepsSecretsOut(t *testing.T) {
	v := newV04Env(t, false)
	expect(t, v.do("POST", "/api/channels", map[string]any{"name": "n", "type": "ntfy", "config": map[string]string{"url": "https://ntfy.example.com", "topic": "t", "token": "tk_very_secret"}, "events": []string{"failure"}}), 201)
	expect(t, v.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer", "password": "a secret password"}), 201)
	expect(t, v.do("PUT", "/api/settings", map[string]any{"retention_days": 9}), 200)
	r := v.do("GET", "/api/audit?per_page=200", nil)
	expect(t, r, 200)
	for _, secret := range []string{"tk_very_secret", "a secret password"} {
		if strings.Contains(string(r.body), secret) {
			t.Fatalf("audit log shows %q: %s", secret, r.body)
		}
	}
	var list paged[store.AuditEntry]
	r.json(t, &list)
	byAction := map[string]store.AuditEntry{}
	for _, a := range list.Items {
		byAction[a.Action] = a
	}
	if a, ok := byAction["channel.create"]; !ok || a.Target != "n" || a.Actor != "admin@example.com" || a.IP == "" {
		t.Fatalf("channel.create = %+v", a)
	}
	if a := byAction["settings.update"]; !strings.Contains(a.Details, "retention_days") {
		t.Fatalf("settings.update = %+v", a)
	}
	v.do("GET", "/api/audit?action=channel.", nil).json(t, &list)
	if list.Total != 1 {
		t.Fatalf("filtered = %+v", list)
	}
	v.do("GET", "/api/audit?q=v@example", nil).json(t, &list)
	if list.Total != 1 || list.Items[0].Action != "user.create" {
		t.Fatalf("search = %+v", list)
	}
	expect(t, v.do("GET", "/api/audit?from=yesterday", nil), 400)
	expect(t, v.do("PUT", "/api/settings", map[string]any{"audit_retention_days": 0}), 400)
	expect(t, v.do("PUT", "/api/settings", map[string]any{"audit_retention_days": 30}), 200)
}

func TestBackupsAndRestore(t *testing.T) {
	v := newV04Env(t, false)
	expect(t, v.do("GET", "/api/backups", nil), 404) // no manager
	dir := filepath.Join(v.server.Config.DataDir, backup.DirName)
	v.server.Backups = &backup.Manager{Store: v.server.Store, Dir: dir}

	var b backup.Info
	r := v.do("POST", "/api/backups", nil)
	expect(t, r, 201)
	r.json(t, &b)
	if !backup.ValidName(b.Name) || b.Size == 0 {
		t.Fatalf("backup = %+v", b)
	}
	st, err := os.Stat(filepath.Join(dir, b.Name))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("backup file mode: %v %v", st, err)
	}
	var list []backup.Info
	v.do("GET", "/api/backups", nil).json(t, &list)
	if len(list) != 1 || list[0].Name != b.Name {
		t.Fatalf("list = %+v", list)
	}
	r = v.do("GET", "/api/backups/"+b.Name, nil)
	expect(t, r, 200)
	if !strings.HasPrefix(string(r.body), "SQLite format 3\x00") || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("download: %q %v", r.body[:16], r.header)
	}
	if !contains(v.auditActions(), "backup.download") || !contains(v.auditActions(), "backup.create") {
		t.Fatalf("audit = %v", v.auditActions())
	}
	for _, bad := range []string{"..%2Fcroncrow.db", "croncrow.db", "croncrow-20261218-030000.db"} {
		expect(t, v.do("GET", "/api/backups/"+bad, nil), 404)
	}

	// Restoring: the copy opens as a database with the same data.
	restored := t.TempDir()
	if err := os.WriteFile(filepath.Join(restored, "croncrow.db"), r.body, 0o600); err != nil {
		t.Fatal(err)
	}
	rs, err := store.Open(restored)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	if j, err := rs.JobByID(t.Context(), v.backupID); err != nil || j.Command != "/usr/local/bin/backup.sh --all" {
		t.Fatalf("restored job = %+v, %v", j, err)
	}
	if u, err := rs.UserByEmail(t.Context(), "admin@example.com"); err != nil || u.Role != "admin" {
		t.Fatalf("restored user = %+v, %v", u, err)
	}

	// Retention of backups.
	v.server.Backups.Now = func() time.Time { return time.Now().Add(time.Hour) }
	expect(t, v.do("POST", "/api/backups", nil), 201)
	v.server.Backups.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	expect(t, v.do("PUT", "/api/settings", map[string]any{"backup_keep": 2, "backup_interval_hours": 6}), 200)
	expect(t, v.do("POST", "/api/backups", nil), 201)
	v.do("GET", "/api/backups", nil).json(t, &list)
	if len(list) != 2 || list[1].Name == b.Name {
		t.Fatalf("kept = %+v", list)
	}
	var set settingsDTO
	v.do("GET", "/api/settings", nil).json(t, &set)
	if set.BackupKeep != 2 || set.BackupIntervalHours != 6 || set.BackupLastAt == nil || set.BackupNextAt == nil {
		t.Fatalf("settings = %+v", set)
	}
	expect(t, v.do("PUT", "/api/settings", map[string]any{"backup_interval_hours": 169}), 400)
	expect(t, v.do("DELETE", "/api/backups/"+list[0].Name, nil), 204)
	expect(t, v.do("DELETE", "/api/backups/"+list[0].Name, nil), 404)
}

func TestSearch(t *testing.T) {
	v := newV04Env(t, false)
	v.run("w-1", 1, "\x1b[31mERROR\x1b[0m: disk quota exceeded on /srv\n", time.Now().Add(-time.Hour).UTC().Truncate(time.Second))
	var res searchDTO
	r := v.do("GET", "/api/search?q=quota", nil)
	expect(t, r, 200)
	r.json(t, &res)
	if len(res.Runs) != 1 || res.Runs[0].Job.Label != "backup" || !strings.Contains(res.Runs[0].Snippet, "\x02quota\x03") || strings.Contains(res.Runs[0].Snippet, "\x1b") {
		t.Fatalf("search = %+v", res)
	}
	v.do("GET", "/api/search?q=web&scope=hosts", nil).json(t, &res)
	if len(res.Hosts) != 1 || len(res.Runs) != 0 || len(res.Jobs) != 0 {
		t.Fatalf("hosts = %+v", res)
	}
	v.do("GET", "/api/search?q=certbot", nil).json(t, &res)
	if len(res.Jobs) != 1 {
		t.Fatalf("jobs = %+v", res)
	}
	// Prefix of the last word, and quotes or operators taken as words.
	v.do("GET", "/api/search?q=exceed&scope=output", nil).json(t, &res)
	if len(res.Runs) != 1 {
		t.Fatalf("prefix = %+v", res)
	}
	expect(t, v.do("GET", `/api/search?q=%22a%22+OR+NEAR(b`, nil), 200)
	expect(t, v.do("GET", "/api/search?q="+strings.Repeat("a", 201), nil), 400)
	expect(t, v.do("GET", "/api/search?q=a&scope=users", nil), 400)
}

func TestStorageAndRetentionRules(t *testing.T) {
	v := newV04Env(t, false)
	now := time.Now().UTC().Truncate(time.Second)
	v.run("w-1", 0, strings.Repeat("x", 1000), now.Add(-2*time.Hour))
	v.run("w-2", 0, "ok", now.Add(-time.Hour))
	// Agents cannot report runs that old: age one in place.
	if _, err := v.server.Store.DB.Exec(`UPDATE runs SET started_at = started_at - 40*86400, ended_at = ended_at - 40*86400 WHERE agent_run_id = 'w-1'`); err != nil {
		t.Fatal(err)
	}
	var st storageDTO
	r := v.do("GET", "/api/storage", nil)
	expect(t, r, 200)
	r.json(t, &st)
	if st.DatabaseBytes == 0 || st.Runs != 2 || st.OutputBytes < 1000 || len(st.Hosts) == 0 || st.Hosts[0].Hostname != "web-1" || len(st.Jobs) != 1 || st.Jobs[0].Label != "backup" {
		t.Fatalf("storage = %+v", st)
	}

	// A rule keeps the job's runs longer than the global 30 days.
	expect(t, v.do("POST", "/api/retention-rules", map[string]any{"scope": "job", "job_id": 999, "days": 90}), 400)
	expect(t, v.do("POST", "/api/retention-rules", map[string]any{"scope": "tag", "tag": "prod", "days": 0}), 400)
	var rule retentionDTO
	r = v.do("POST", "/api/retention-rules", map[string]any{"scope": "job", "job_id": v.backupID, "days": 90})
	expect(t, r, 201)
	r.json(t, &rule)
	if rule.Job == nil || rule.Job.Label != "backup" {
		t.Fatalf("rule = %+v", rule)
	}
	var cleaned map[string]any
	r = v.do("POST", "/api/storage/clean", map[string]any{})
	expect(t, r, 200)
	r.json(t, &cleaned)
	if cleaned["deleted_runs"].(float64) != 0 {
		t.Fatalf("clean = %+v", cleaned)
	}
	// Without it, the old run goes.
	expect(t, v.do("DELETE", "/api/retention-rules/"+itoa(rule.ID), nil), 204)
	r = v.do("POST", "/api/storage/clean", map[string]any{"vacuum": true})
	expect(t, r, 200)
	r.json(t, &cleaned)
	if cleaned["deleted_runs"].(float64) != 1 || cleaned["vacuumed"] != true {
		t.Fatalf("clean = %+v", cleaned)
	}
	expect(t, v.do("POST", "/api/retention-rules", map[string]any{"scope": "tag", "tag": "prod", "days": 7}), 201)
	v.do("GET", "/api/storage", nil).json(t, &st)
	if st.Runs != 1 || len(st.Rules) != 1 || st.Rules[0].Tag != "prod" {
		t.Fatalf("storage = %+v", st)
	}
	if !contains(v.auditActions(), "storage.clean") || !contains(v.auditActions(), "retention_rule.save") {
		t.Fatalf("audit = %v", v.auditActions())
	}
}

func TestStatusPages(t *testing.T) {
	v := newV04Env(t, false)
	now := time.Now().UTC().Truncate(time.Second)
	v.run("w-1", 1, "secret output", now.Add(-time.Hour))
	expect(t, v.do("PATCH", "/api/jobs/"+itoa(v.cert), map[string]any{"tags": []string{"web"}}), 200)

	expect(t, v.do("POST", "/api/status-pages", map[string]any{"title": "", "items": []any{}}), 400)
	expect(t, v.do("POST", "/api/status-pages", map[string]any{"title": "x", "items": []any{map[string]any{"kind": "job", "job_id": v.backupID}}}), 400)
	expect(t, v.do("POST", "/api/status-pages", map[string]any{"title": "x", "items": []any{map[string]any{"kind": "host", "label": "x"}}}), 400)
	var p statusPageDTO
	r := v.do("POST", "/api/status-pages", map[string]any{"title": "Acme services", "items": []any{
		map[string]any{"kind": "job", "job_id": v.backupID, "label": "Nightly backup"},
		map[string]any{"kind": "tag", "tag": "web", "label": "Certificates <b>"},
	}})
	expect(t, r, 201)
	r.json(t, &p)
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{32}$`).MatchString(p.PublicID) || p.Path != "/status/"+p.PublicID || len(p.Items) != 2 {
		t.Fatalf("page = %+v", p)
	}

	anon := &testEnv{t: t, srv: v.srv, server: v.server, client: &http.Client{}}
	r = anon.do("GET", p.Path, nil, "Accept-Language", "fr-FR,fr;q=0.9")
	expect(t, r, 200)
	body := string(r.body)
	for _, want := range []string{"Acme services", "Nightly backup", "Certificates &lt;b&gt;", `lang="fr"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	for _, leak := range []string{"web-1", "backup.sh", "secret output", "certbot", "30 3 * * *", "<script"} {
		if strings.Contains(body, leak) {
			t.Errorf("page leaks %q", leak)
		}
	}
	csp := r.header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "script-src") || r.header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("headers = %v", r.header)
	}
	if n := strings.Count(body, `class="failing"`); n == 0 {
		t.Errorf("no failing bar: %s", body)
	}

	// Rotating the address revokes the old one.
	var rotated statusPageDTO
	v.do("POST", "/api/status-pages/"+itoa(p.ID)+"/rotate", nil).json(t, &rotated)
	if rotated.PublicID == p.PublicID {
		t.Fatal("same address")
	}
	expect(t, anon.do("GET", p.Path, nil), 404)
	expect(t, anon.do("GET", rotated.Path, nil), 200)
	expect(t, anon.do("GET", "/status/nope", nil), 404)

	expect(t, v.do("PUT", "/api/status-pages/"+itoa(p.ID), map[string]any{"title": "Acme", "items": []any{map[string]any{"kind": "tag", "tag": "web", "label": "Web"}}}), 200)
	var pages []statusPageDTO
	v.do("GET", "/api/status-pages", nil).json(t, &pages)
	if len(pages) != 1 || pages[0].Title != "Acme" || len(pages[0].Items) != 1 {
		t.Fatalf("pages = %+v", pages)
	}
	expect(t, v.do("DELETE", "/api/status-pages/"+itoa(p.ID), nil), 204)
	expect(t, anon.do("GET", rotated.Path, nil), 404)

	// Rate limited per address.
	limited := false
	for i := 0; i < 80 && !limited; i++ {
		limited = anon.do("GET", "/status/"+strings.Repeat("b", 32), nil).status == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("status pages are not rate limited")
	}
}
