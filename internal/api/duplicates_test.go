package api

import (
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// dupAgent registers a host running the nightly backup and returns its id.
func (e *testEnv) dupAgent(hostname string) int64 {
	e.t.Helper()
	_, key := e.enroll()
	expect(e.t, e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: hostname, Timezone: "UTC"}}), 200)
	expect(e.t, e.agent(key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "k-backup", Type: protocol.JobCron, Source: "/etc/crontab", Line: 3, User: "root", Schedule: "@daily", Command: "/usr/local/bin/backup.sh  --all"},
	}}), 204)
	var jobs paged[jobDTO]
	e.do("GET", "/api/jobs?q=backup", nil).json(e.t, &jobs)
	for _, j := range jobs.Items {
		if j.Hostname == hostname {
			return j.HostID
		}
	}
	e.t.Fatalf("no job on %s: %+v", hostname, jobs.Items)
	return 0
}

func (e *testEnv) duplicates(query string) duplicatesDTO {
	e.t.Helper()
	r := e.do("GET", "/api/duplicates"+query, nil)
	expect(e.t, r, 200)
	var out duplicatesDTO
	r.json(e.t, &out)
	return out
}

func TestDuplicates(t *testing.T) {
	e := newEnv(t)
	e.setup()
	e.dupAgent("web-1")
	web2 := e.dupAgent("web-2")

	list := e.duplicates("")
	if len(list.Items) != 1 || list.Intended != 0 {
		t.Fatalf("duplicates = %+v", list)
	}
	g := list.Items[0]
	if g.Hosts != 2 || len(g.Jobs) != 2 || g.Command != "/usr/local/bin/backup.sh --all" || g.Timezone != "UTC" {
		t.Fatalf("group = %+v", g)
	}
	if got := e.duplicates("?job=" + itoa(g.Jobs[0].ID)); len(got.Items) != 1 {
		t.Errorf("?job= = %+v", got)
	}
	if got := e.duplicates("?job=999999"); len(got.Items) != 0 {
		t.Errorf("?job= of another job = %+v", got)
	}
	expect(t, e.do("GET", "/api/duplicates?job=x", nil), 400)

	path := "/api/duplicates/" + g.Fingerprint + "/intended"
	expect(t, e.do("POST", "/api/duplicates/nothex0000000000/intended", map[string]any{}), 404)
	expect(t, e.do("POST", "/api/duplicates/0123456789abcdef/intended", map[string]any{}), 404)
	expect(t, e.do("POST", path, map[string]any{"note": strings.Repeat("x", 501)}), 400)
	expect(t, e.do("DELETE", path, nil), 404)

	r := e.do("POST", path, map[string]any{"note": "one per site"})
	expect(t, r, 200)
	var in store.DuplicateIntent
	r.json(t, &in)
	if in.Note != "one per site" || in.Actor != "admin@example.com" {
		t.Fatalf("intent = %+v", in)
	}
	if list := e.duplicates(""); len(list.Items) != 0 || list.Intended != 1 {
		t.Fatalf("after marking = %+v", list)
	}
	if list := e.duplicates("?include_intended=1"); len(list.Items) != 1 || list.Items[0].Intended == nil || list.Items[0].Intended.Note != "one per site" {
		t.Fatalf("with intended = %+v", list)
	}
	var audit paged[store.AuditEntry]
	e.do("GET", "/api/audit?action=duplicate.intended", nil).json(t, &audit)
	if len(audit.Items) != 1 || audit.Items[0].TargetType != "duplicate" || !strings.Contains(audit.Items[0].Target, "backup.sh") ||
		!strings.Contains(audit.Items[0].Details, "web-1, web-2") || !strings.Contains(audit.Items[0].Details, "one per site") {
		t.Errorf("audit = %+v", audit.Items)
	}
	expect(t, e.do("DELETE", path, nil), 204)
	if list := e.duplicates(""); len(list.Items) != 1 {
		t.Fatalf("after unmarking = %+v", list)
	}

	// The group split across two teams: a member of one sees nothing of it.
	r = e.do("POST", "/api/teams", map[string]string{"name": "Data"})
	expect(t, r, 201)
	var team teamDTO
	r.json(t, &team)
	if err := e.server.Store.SetHostTeam(t.Context(), web2, team.ID); err != nil {
		t.Fatal(err)
	}
	for email, teams := range map[string][]map[string]any{
		"ops@example.com":  {{"team_id": store.DefaultTeamID, "role": store.TeamEditor}},
		"both@example.com": {{"team_id": store.DefaultTeamID, "role": store.TeamEditor}, {"team_id": team.ID, "role": store.TeamViewer}},
	} {
		expect(t, e.do("POST", "/api/users", map[string]any{"email": email, "role": "member", "password": "long enough pw", "teams": teams}), 201)
	}
	ops := e.as("ops@example.com", "long enough pw")
	if list := ops.duplicates("?include_intended=1"); len(list.Items) != 0 || list.Intended != 0 {
		t.Errorf("member of one team = %+v", list)
	}
	if r := ops.do("POST", path, map[string]any{}); r.status != 404 || strings.Contains(string(r.body), "web-2") {
		t.Errorf("member of one team marks: %d %s", r.status, r.body)
	}
	// Seeing both is not enough: an editor of every job's team is needed.
	both := e.as("both@example.com", "long enough pw")
	if list := both.duplicates(""); len(list.Items) != 1 {
		t.Errorf("viewer of the other team = %+v", list)
	}
	expect(t, both.do("POST", path, map[string]any{}), 403)
	expect(t, e.do("POST", path, map[string]any{}), 200)
	expect(t, both.do("DELETE", path, nil), 403)
}

// TestDuplicateIntentsStayInTheirTeam: a group with jobs of two teams,
// each on two hosts. Each team marks its own part: neither sees the
// other's note or author, nor changes or removes the other's mark.
func TestDuplicateIntentsStayInTheirTeam(t *testing.T) {
	e := newEnv(t)
	e.setup()
	e.dupAgent("web-1")
	e.dupAgent("web-2")
	data1 := e.dupAgent("data-1")
	data2 := e.dupAgent("data-2")
	r := e.do("POST", "/api/teams", map[string]string{"name": "Data"})
	expect(t, r, 201)
	var team teamDTO
	r.json(t, &team)
	for _, h := range []int64{data1, data2} {
		if err := e.server.Store.SetHostTeam(t.Context(), h, team.ID); err != nil {
			t.Fatal(err)
		}
	}
	for email, teams := range map[string][]map[string]any{
		"alice@example.com": {{"team_id": store.DefaultTeamID, "role": store.TeamEditor}},
		"bob@example.com":   {{"team_id": team.ID, "role": store.TeamEditor}},
		"carol@example.com": {{"team_id": store.DefaultTeamID, "role": store.TeamViewer}},
	} {
		expect(t, e.do("POST", "/api/users", map[string]any{"email": email, "role": "member", "password": "long enough pw", "teams": teams}), 201)
	}
	alice := e.as("alice@example.com", "long enough pw")
	bob := e.as("bob@example.com", "long enough pw")
	carol := e.as("carol@example.com", "long enough pw")

	all := e.duplicates("")
	if len(all.Items) != 1 || len(all.Items[0].Jobs) != 4 {
		t.Fatalf("admin = %+v", all)
	}
	path := "/api/duplicates/" + all.Items[0].Fingerprint + "/intended"

	// A viewer cannot mark.
	expect(t, carol.do("POST", path, map[string]any{"note": "nope"}), 403)

	expect(t, alice.do("POST", path, map[string]any{"note": "alpha note"}), 200)
	if list := alice.duplicates("?include_intended=1"); len(list.Items) != 1 || list.Items[0].Intended == nil ||
		list.Items[0].Intended.Note != "alpha note" || list.Items[0].Intended.Actor != "alice@example.com" {
		t.Fatalf("alice = %+v", list)
	}
	// Bob's part is not marked, and nothing of Alice's mark shows to him.
	r = bob.do("GET", "/api/duplicates?include_intended=1", nil)
	expect(t, r, 200)
	if strings.Contains(string(r.body), "alpha note") || strings.Contains(string(r.body), "alice@") {
		t.Fatalf("bob sees alice's mark: %s", r.body)
	}
	var list duplicatesDTO
	r.json(t, &list)
	if len(list.Items) != 1 || list.Items[0].Intended != nil || len(list.Items[0].Jobs) != 2 {
		t.Fatalf("bob = %+v", list)
	}
	// The admin sees the group as not intended yet: data's jobs are not marked.
	if list := e.duplicates(""); len(list.Items) != 1 || list.Items[0].Intended != nil {
		t.Fatalf("admin after alice = %+v", list)
	}

	// Bob's mark does not replace Alice's.
	expect(t, bob.do("POST", path, map[string]any{"note": "beta note"}), 200)
	if list := alice.duplicates("?include_intended=1"); len(list.Items) != 1 || list.Items[0].Intended == nil ||
		list.Items[0].Intended.Note != "alpha note" || list.Items[0].Intended.Actor != "alice@example.com" {
		t.Fatalf("alice after bob = %+v", list)
	}
	r = bob.do("GET", "/api/duplicates?include_intended=1", nil)
	if strings.Contains(string(r.body), "alpha note") || !strings.Contains(string(r.body), "beta note") {
		t.Fatalf("bob after marking: %s", r.body)
	}
	if list := e.duplicates(""); len(list.Items) != 0 || list.Intended != 1 {
		t.Fatalf("admin after both = %+v", list)
	}

	// Bob unmarking takes only his part away.
	expect(t, bob.do("DELETE", path, nil), 204)
	if list := alice.duplicates(""); len(list.Items) != 0 || list.Intended != 1 {
		t.Fatalf("alice after bob unmarks = %+v", list)
	}
	if list := bob.duplicates(""); len(list.Items) != 1 || list.Items[0].Intended != nil {
		t.Fatalf("bob after unmarking = %+v", list)
	}
	expect(t, bob.do("DELETE", path, nil), 404)
	expect(t, carol.do("DELETE", path, nil), 403)
}
