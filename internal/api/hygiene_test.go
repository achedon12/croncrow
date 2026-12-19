package api

import (
	"fmt"
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/hygiene"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// hygieneAgent registers a host with a crontab full of mistakes and
// returns its id. env false: an agent older than 0.9.0, which does not
// report the crontab's environment.
func (e *testEnv) hygieneAgent(hostname string, env bool) int64 {
	e.t.Helper()
	_, key := e.enroll()
	expect(e.t, e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: hostname, Timezone: "UTC"}}), 200)
	var ce *protocol.CronEnv
	if env {
		ce = &protocol.CronEnv{Shell: "/bin/sh", Names: []string{"MAILTO", "BAD NAME", "SHELL"}}
	}
	jobs := []protocol.Job{
		{Key: "pct", Type: protocol.JobCron, Source: "/etc/cron.d/backup", Line: 2, User: "root", Schedule: "30 2 * * *",
			Command: "tar czf /backup/$(date +%F).tgz /etc", CronEnv: ce},
		{Key: "null", Type: protocol.JobCron, Source: "/etc/cron.d/backup", Line: 3, User: "root", Schedule: "*/10 * * * *",
			Command: "/opt/sync.sh >/dev/null 2>&1", CronEnv: ce},
		{Key: "feb", Type: protocol.JobCron, Source: "/etc/cron.d/backup", Line: 4, User: "root", Schedule: "0 1 30 2 *",
			Command: "/opt/yearly.sh", CronEnv: ce},
		{Key: "rot", Type: protocol.JobCron, Source: "/etc/cron.d/backup", Line: 5, User: "root", Schedule: "15 4 * * *",
			Command: "logrotate /etc/logrotate.conf", CronEnv: ce},
		{Key: "timer", Type: protocol.JobTimer, Source: "x.timer", Unit: "x.timer", Schedule: "daily", Command: "/bin/sh -c 'date +%F >/dev/null 2>&1'",
			CronEnv: &protocol.CronEnv{Path: "/kept"}},
	}
	for i := range 5 {
		jobs = append(jobs, protocol.Job{Key: fmt.Sprintf("mid-%d", i), Type: protocol.JobCron, Source: "/var/spool/cron/crontabs/root",
			Line: i + 1, User: "root", Schedule: "0 0 * * *", Command: fmt.Sprintf("/opt/nightly-%d.sh", i), CronEnv: ce})
	}
	expect(e.t, e.agent(key, "/inventory", protocol.Inventory{Jobs: jobs}), 204)
	hosts, err := e.server.Store.Hosts(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	for _, h := range hosts {
		if h.Hostname == hostname {
			return h.ID
		}
	}
	e.t.Fatalf("no host %s", hostname)
	return 0
}

func (e *testEnv) hygieneList(query string) hygieneListDTO {
	e.t.Helper()
	r := e.do("GET", "/api/hygiene"+query, nil)
	expect(e.t, r, 200)
	var out hygieneListDTO
	r.json(e.t, &out)
	return out
}

func findItem(items []hygieneItemDTO, check, key string) *hygieneItemDTO {
	for i := range items {
		if items[i].Check == check && (key == "" || strings.Contains(items[i].Command, key)) {
			return &items[i]
		}
	}
	return nil
}

func TestHygiene(t *testing.T) {
	e := newEnv(t)
	e.setup()
	web := e.hygieneAgent("web-1", true)
	old := e.hygieneAgent("old-1", false)

	list := e.hygieneList("")
	if list.Jobs != 18 || list.Skipped[hygiene.CheckPath] != 9 || list.Truncated {
		t.Fatalf("jobs = %d skipped = %v", list.Jobs, list.Skipped)
	}
	var pct *hygieneItemDTO
	for i, it := range list.Items {
		if it.Check == hygiene.CheckPercent && it.HostID == web {
			pct = &list.Items[i]
		}
	}
	if pct == nil || pct.Fix != `30 2 * * * root tar czf /backup/$(date +\%F).tgz /etc` || pct.Severity != "error" || pct.Hostname == "" {
		t.Fatalf("percent = %+v", pct)
	}
	if f := findItem(list.Items, hygiene.CheckOutput, "sync"); f == nil || f.Fix != "*/10 * * * * root /opt/sync.sh >>/var/log/cron-sync.log 2>&1" {
		t.Fatalf("output = %+v", f)
	}
	if f := findItem(list.Items, hygiene.CheckSchedule, "yearly"); f == nil || f.Code != "date_never" {
		t.Fatalf("schedule = %+v", f)
	}
	// The PATH check only where the environment is known.
	var paths []string
	for _, it := range list.Items {
		if it.Check == hygiene.CheckPath {
			paths = append(paths, it.Hostname)
		}
	}
	if len(paths) != 1 || paths[0] != "web-1" {
		t.Fatalf("path findings on %v", paths)
	}
	if list.ByCheck[hygiene.CheckSameMinute] != 12 || list.ByCheck[hygiene.CheckPercent] != 2 || len(list.ByHost) != 2 {
		t.Fatalf("counts = %+v %+v", list.ByCheck, list.ByHost)
	}
	// The timer is not checked.
	for _, it := range list.Items {
		if it.Type == protocol.JobTimer {
			t.Fatalf("timer finding = %+v", it)
		}
	}

	// Filters.
	if got := e.hygieneList("?host=" + itoa(web) + "&check=same_minute"); got.Total != 6 || got.Items[0].HostID != web {
		t.Fatalf("filtered = %+v", got)
	}
	if got := e.hygieneList("?severity=error"); got.Total != 4 {
		t.Fatalf("errors = %d", got.Total)
	}
	expect(t, e.do("GET", "/api/hygiene?check=nope", nil), 400)
	expect(t, e.do("GET", "/api/hygiene?severity=fatal", nil), 400)
	expect(t, e.do("GET", "/api/hygiene?host=x", nil), 400)

	// One job.
	var one jobHygieneDTO
	e.do("GET", "/api/jobs/"+itoa(pct.JobID)+"/hygiene", nil).json(t, &one)
	if !one.Checked || len(one.Items) != 1 || one.Items[0].Check != hygiene.CheckPercent || len(one.Skipped) != 0 {
		t.Fatalf("job = %+v", one)
	}
	oldPct := int64(0)
	for _, it := range list.Items {
		if it.HostID == old && it.Check == hygiene.CheckPercent {
			oldPct = it.JobID
		}
	}
	e.do("GET", "/api/jobs/"+itoa(oldPct)+"/hygiene", nil).json(t, &one)
	if len(one.Skipped) != 1 || one.Skipped[0] != hygiene.CheckPath {
		t.Fatalf("old agent's job = %+v", one)
	}

	// Ignore, with a note, then take it back.
	ignore := "/api/jobs/" + itoa(pct.JobID) + "/hygiene/percent/ignore"
	expect(t, e.do("POST", "/api/jobs/"+itoa(pct.JobID)+"/hygiene/nope/ignore", map[string]any{}), 404)
	expect(t, e.do("POST", ignore, map[string]any{"note": strings.Repeat("x", 501)}), 400)
	expect(t, e.do("DELETE", ignore, nil), 404)
	r := e.do("POST", ignore, map[string]any{"note": "stdin on purpose"})
	expect(t, r, 200)
	var in store.HygieneIgnore
	r.json(t, &in)
	if in.Note != "stdin on purpose" || in.Actor != "admin@example.com" {
		t.Fatalf("ignore = %+v", in)
	}
	if got := e.hygieneList("?check=percent"); got.Total != 1 || got.Ignored != 1 {
		t.Fatalf("after ignoring = %+v", got)
	}
	if got := e.hygieneList("?check=percent&include_ignored=1"); got.Total != 2 || findItem(got.Items, "percent", "") == nil {
		t.Fatalf("with ignored = %+v", got)
	}
	e.do("GET", "/api/jobs/"+itoa(pct.JobID)+"/hygiene", nil).json(t, &one)
	if len(one.Items) != 1 || one.Items[0].Ignored == nil || one.Items[0].Ignored.Note != "stdin on purpose" {
		t.Fatalf("job after ignoring = %+v", one)
	}
	var audit paged[store.AuditEntry]
	e.do("GET", "/api/audit?action=job.hygiene_ignore", nil).json(t, &audit)
	if len(audit.Items) != 1 || audit.Items[0].TargetType != "job" || *audit.Items[0].TargetID != pct.JobID ||
		!strings.Contains(audit.Items[0].Details, "check: percent") || !strings.Contains(audit.Items[0].Details, "stdin on purpose") {
		t.Errorf("audit = %+v", audit.Items)
	}
	expect(t, e.do("DELETE", ignore, nil), 204)
	if got := e.hygieneList("?check=percent"); got.Total != 2 || got.Ignored != 0 {
		t.Fatalf("after taking back = %+v", got)
	}

	// Teams: the old host moves to another team.
	r = e.do("POST", "/api/teams", map[string]string{"name": "Data"})
	expect(t, r, 201)
	var team teamDTO
	r.json(t, &team)
	if err := e.server.Store.SetHostTeam(t.Context(), old, team.ID); err != nil {
		t.Fatal(err)
	}
	for email, teams := range map[string][]map[string]any{
		"ops@example.com":    {{"team_id": store.DefaultTeamID, "role": store.TeamEditor}},
		"viewer@example.com": {{"team_id": team.ID, "role": store.TeamViewer}},
	} {
		expect(t, e.do("POST", "/api/users", map[string]any{"email": email, "role": "member", "password": "long enough pw", "teams": teams}), 201)
	}
	ops := e.as("ops@example.com", "long enough pw")
	for _, it := range ops.hygieneList("?include_ignored=1").Items {
		if it.HostID == old {
			t.Fatalf("member of the other team sees %+v", it)
		}
	}
	oldIgnore := "/api/jobs/" + itoa(oldPct) + "/hygiene/percent/ignore"
	expect(t, ops.do("GET", "/api/jobs/"+itoa(oldPct)+"/hygiene", nil), 404)
	expect(t, ops.do("POST", oldIgnore, map[string]any{}), 404)
	expect(t, ops.do("POST", ignore, map[string]any{}), 200)
	expect(t, ops.do("DELETE", ignore, nil), 204)
	viewer := e.as("viewer@example.com", "long enough pw")
	if got := viewer.hygieneList(""); len(got.ByHost) != 1 || got.ByHost[0].HostID != old {
		t.Fatalf("viewer = %+v", got.ByHost)
	}
	expect(t, viewer.do("GET", "/api/jobs/"+itoa(oldPct)+"/hygiene", nil), 200)
	expect(t, viewer.do("POST", oldIgnore, map[string]any{}), 403)
	expect(t, viewer.do("DELETE", oldIgnore, nil), 403)
}

// TestHygieneInventoryEnv: the environment of cron lines is kept, bounded,
// and dropped for the other types.
func TestHygieneInventoryEnv(t *testing.T) {
	e := newEnv(t)
	e.setup()
	e.hygieneAgent("web-1", true)
	jobs, err := e.server.Store.Jobs(t.Context(), store.JobFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		switch {
		case j.Type == protocol.JobTimer && j.CronEnv != nil:
			t.Errorf("timer env = %+v", j.CronEnv)
		case j.Type == protocol.JobCron && (j.CronEnv == nil || j.CronEnv.Shell != "/bin/sh" || strings.Join(j.CronEnv.Names, ",") != "MAILTO,SHELL"):
			t.Errorf("cron env = %+v", j.CronEnv)
		}
	}
}
