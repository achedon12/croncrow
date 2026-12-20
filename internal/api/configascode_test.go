package api

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/achedon12/croncrow/internal/store"
)

// yamlReq sends a YAML body with the session (and its CSRF token).
func (e *testEnv) yamlReq(method, path, body string) resp {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/yaml")
	if e.csrf != "" {
		req.Header.Set("X-CSRF-Token", e.csrf)
	}
	res, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, b, res.Header}
}

const slackURL = "https://hooks.slack.com/services/T000/B000/XXXXXXXXXXXXXXXXXXXXXXXX"

// configEnv is a server with one object of every kind.
func configEnv(t *testing.T) *v04Env {
	t.Helper()
	v := newV04Env(t, false)
	expect(t, v.do("POST", "/api/channels", map[string]any{"name": "ops", "type": "slack", "config": map[string]string{"url": slackURL},
		"events": []string{"failure", "missed"}, "tags": []string{"db"}}), 201)
	expect(t, v.do("POST", "/api/channels", map[string]any{"name": "mail", "type": "email", "config": map[string]string{"to": "ops@example.com"},
		"events": []string{"failure"}}), 201)
	var chs []store.Channel
	v.do("GET", "/api/channels", nil).json(t, &chs)
	expect(t, v.do("POST", "/api/escalations", map[string]any{"name": "page", "match": "channel", "channel_id": chs[1].ID, "after_minutes": 30,
		"target_channel_id": chs[0].ID}), 201)
	expect(t, v.do("POST", "/api/silences", map[string]any{"scope": "job", "job_id": v.backupID, "reason": "disk swap",
		"weekly": map[string]any{"days": []int{0}, "start": "02:00", "duration_minutes": 60, "timezone": "UTC"}}), 201)
	expect(t, v.do("PATCH", "/api/jobs/"+itoa(v.backupID), map[string]any{"tags": []string{"db", "nightly"}}), 200)
	expect(t, v.do("POST", "/api/retention-rules", map[string]any{"scope": "tag", "tag": "db", "days": 90}), 201)
	expect(t, v.do("POST", "/api/status-pages", map[string]any{"title": "Public", "items": []map[string]any{{"kind": "job", "job_id": v.backupID, "label": "Backups"}}}), 201)
	expect(t, v.do("PUT", "/api/settings", map[string]any{"retention_days": 60}), 200)
	return v
}

func (v *v04Env) export() string {
	v.t.Helper()
	r := v.do("GET", "/api/config/export", nil)
	expect(v.t, r, 200)
	if ct := r.header.Get("Content-Type"); !strings.HasPrefix(ct, "application/yaml") || !strings.Contains(r.header.Get("Content-Disposition"), "attachment") {
		v.t.Fatalf("headers = %v", r.header)
	}
	return string(r.body)
}

func TestConfigExport(t *testing.T) {
	v := configEnv(t)
	out := v.export()
	if strings.Contains(out, "XXXXXXXXXXXX") {
		t.Fatalf("a secret is exported:\n%s", out)
	}
	for _, want := range []string{"url: ${CRONCROW_CFG_OPS_URL}", "to: ops@example.com", "retention_days: 60", "name: page", "match: channel",
		"channel: mail", "target: ops", "job: web-1/backup", "reason: disk swap", "web-1/backup:\n      - db\n      - nightly", "tag: db", "days: 90",
		"title: Public", "label: Backups", "version: 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
	var f configFile
	if err := yaml.Unmarshal([]byte(out), &f); err != nil {
		t.Fatal(err)
	}
	// Exported, then imported again: nothing to change.
	t.Setenv("CRONCROW_CFG_OPS_URL", slackURL)
	var res configResult
	r := v.yamlReq("POST", "/api/config/import?dry_run=true", out)
	expect(t, r, 200)
	r.json(t, &res)
	if len(res.Changes) != 0 || res.Unchanged == 0 {
		t.Fatalf("round trip = %+v", res)
	}
	// Viewers cannot export.
	expect(t, v.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer", "password": "long enough pw"}), 201)
	expect(t, v.as("v@example.com", "long enough pw").do("GET", "/api/config/export", nil), 403)
	if acts := v.auditActions(); acts[1] != "config.export" {
		t.Fatalf("audit = %v", acts)
	}
}

func TestConfigImport(t *testing.T) {
	v := configEnv(t)
	file := `version: 1
settings:
  retention_days: 20
channels:
  - name: ops
    type: slack
    events: [failure]
    tags: [db]
  - name: chat
    type: mattermost
    events: [failure]
    config:
      url: ${CRONCROW_CFG_CHAT_URL}
      channel: town-square
escalations:
  - name: page
    match: all
    after_minutes: 45
    target: chat
`
	before := len(v.auditActions())
	// An unset variable is an error.
	r := v.yamlReq("POST", "/api/config/import?dry_run=true", file)
	expect(t, r, 400)
	if !strings.Contains(string(r.body), "${CRONCROW_CFG_CHAT_URL} is not set") {
		t.Fatalf("body = %s", r.body)
	}
	t.Setenv("CRONCROW_CFG_CHAT_URL", "https://mm.example.com/hooks/abcdefghijklmnopqrstuvwxyz")
	var res configResult
	r = v.yamlReq("POST", "/api/config/import?dry_run=true", file)
	expect(t, r, 200)
	r.json(t, &res)
	if !res.DryRun || res.Applied || res.Created != 1 || res.Updated != 3 || res.Deleted != 0 {
		t.Fatalf("dry run = %+v", res)
	}
	byKey := map[string]configChange{}
	for _, c := range res.Changes {
		byKey[c.Kind+" "+c.Key] = c
	}
	if c := byKey["channel ops"]; c.Action != "update" || len(c.Fields) != 1 || c.Fields[0].Field != "events" {
		t.Fatalf("ops = %+v (the URL left out is kept)", c)
	}
	if c := byKey["settings server"]; len(c.Fields) != 1 || c.Fields[0].Old != "60" || c.Fields[0].New != "20" {
		t.Fatalf("settings = %+v", c)
	}
	if strings.Contains(string(r.body), "abcdefghijklmnop") || strings.Contains(string(r.body), "XXXXXXXX") {
		t.Fatalf("a secret is shown: %s", r.body)
	}
	// A dry run changes nothing and is not recorded.
	if len(v.auditActions()) != before || v.server.Monitor.Settings(t.Context()).RetentionDays != 60 {
		t.Fatal("the dry run changed something")
	}

	r = v.yamlReq("POST", "/api/config/import", file)
	expect(t, r, 200)
	r.json(t, &res)
	if !res.Applied || res.Created != 1 {
		t.Fatalf("apply = %+v", res)
	}
	var chs []store.Channel
	v.do("GET", "/api/channels", nil).json(t, &chs)
	if len(chs) != 3 {
		t.Fatalf("channels = %+v", chs)
	}
	stored, _ := v.server.Store.Channels(t.Context())
	for _, c := range stored {
		switch c.Name {
		case "ops":
			if c.Config["url"] != slackURL || len(c.Events) != 1 {
				t.Fatalf("ops = %+v", c)
			}
		case "chat":
			if c.Type != "mattermost" || c.Config["url"] != "https://mm.example.com/hooks/abcdefghijklmnopqrstuvwxyz" {
				t.Fatalf("chat = %+v", c)
			}
		}
	}
	rules, _ := v.server.Store.EscalationRules(t.Context())
	if len(rules) != 1 || rules[0].Match != "all" || rules[0].AfterMinutes != 45 || rules[0].TargetChannelID != chs[2].ID {
		t.Fatalf("rules = %+v", rules)
	}
	var audit paged[store.AuditEntry]
	v.do("GET", "/api/audit?action=config.import", nil).json(t, &audit)
	if audit.Total != 1 || !strings.Contains(audit.Items[0].Details, "mode: merge; created: 1, updated: 3, deleted: 0") ||
		strings.Contains(audit.Items[0].Details, "abcdefghijklmnop") {
		t.Fatalf("audit = %+v", audit.Items)
	}
	// Merge kept what the file does not name.
	if pages, _ := v.server.Store.StatusPages(t.Context()); len(pages) != 1 {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestConfigImportPrune(t *testing.T) {
	v := configEnv(t)
	file := "version: 1\nchannels:\n  - name: mail\n    type: email\n    events: [failure]\n    config: {to: ops@example.com}\nstatus_pages: []\n"
	var res configResult
	r := v.yamlReq("POST", "/api/config/import?dry_run=true&prune=true", file)
	expect(t, r, 200)
	r.json(t, &res)
	got := []string{}
	for _, c := range res.Changes {
		got = append(got, c.Action+" "+c.Kind+" "+c.Key)
	}
	// The escalation rule goes with its target channel; silences, tags and
	// retention rules are left alone: the file has no such section.
	if strings.Join(got, ",") != "delete channel ops,delete escalation page,delete status_page Public" || !res.Prune {
		t.Fatalf("changes = %v", got)
	}
	expect(t, v.yamlReq("POST", "/api/config/import?prune=true", file), 200)
	chs, _ := v.server.Store.Channels(t.Context())
	rules, _ := v.server.Store.EscalationRules(t.Context())
	pages, _ := v.server.Store.StatusPages(t.Context())
	silences, _ := v.server.Store.Silences(t.Context())
	if len(chs) != 1 || len(rules) != 0 || len(pages) != 0 || len(silences) != 1 {
		t.Fatalf("after prune: %d channels, %d rules, %d pages, %d silences", len(chs), len(rules), len(pages), len(silences))
	}
}

func TestConfigImportRefusals(t *testing.T) {
	v := configEnv(t)
	t.Setenv("CRONCROW_SECRET_KEY", "the server's own secret")
	for name, c := range map[string]struct {
		body string
		want string
	}{
		"other variable": {"version: 1\nchannels:\n  - name: x\n    type: webhook\n    events: [failure]\n    config: {url: '${CRONCROW_SECRET_KEY}'}\n", "whole value"},
		"bad url":        {"version: 1\nchannels:\n  - name: x\n    type: teams\n    events: [failure]\n    config: {url: 'https://x.webhook.office.com/webhookb2/abc'}\n", "Office 365"},
		"unknown field":  {"version: 1\nchanels: []\n", "not a configuration file"},
		"no version":     {"channels: []\n", "version must be 1"},
		"unknown job":    {"version: 1\nretention:\n  - job: web-1/nothing\n    days: 5\n", `unknown job \"web-1/nothing\"`},
		"bad setting":    {"version: 1\nsettings:\n  retention_days: 0\n", "retention_days must be between 1 and 3650"},
		"duplicate":      {"version: 1\nchannels:\n  - {name: a, type: email, events: [failure], config: {to: a@example.com}}\n  - {name: a, type: email, events: [failure], config: {to: a@example.com}}\n", "two channels have this name"},
		"unknown target": {"version: 1\nescalations:\n  - {name: p, match: all, after_minutes: 5, target: nope}\n", `target \"nope\": no such channel`},
		// The first object is fine, the second is not: nothing is saved.
		"all or nothing": {"version: 1\nchannels:\n  - {name: new, type: email, events: [failure], config: {to: a@example.com}}\nstatus_pages:\n  - {title: '', items: []}\n", "title must be 1 to 100 characters"},
	} {
		r := v.yamlReq("POST", "/api/config/import", c.body)
		if r.status != 400 || !strings.Contains(string(r.body), c.want) {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
		if strings.Contains(string(r.body), "the server's own secret") {
			t.Errorf("%s: the environment leaks: %s", name, r.body)
		}
	}
	chs, _ := v.server.Store.Channels(t.Context())
	pages, _ := v.server.Store.StatusPages(t.Context())
	if len(chs) != 2 || len(pages) != 1 || v.server.Monitor.Settings(t.Context()).RetentionDays != 60 {
		t.Fatalf("a refused import changed something: %d channels, %d pages", len(chs), len(pages))
	}
	big := "version: 1\n# " + strings.Repeat("x", maxConfigSize) + "\n"
	expect(t, v.yamlReq("POST", "/api/config/import", big), 413)
	expect(t, v.do("POST", "/api/config/import", map[string]any{"version": 1}), 415)
	expect(t, v.yamlReq("POST", "/api/config/import?dry_run=maybe", "version: 1\n"), 400)
}

func TestConfigWithToken(t *testing.T) {
	v := configEnv(t)
	read := v.createToken("read")
	cfg := v.createToken("gitops", store.ScopeConfigWrite)
	expect(t, v.bearer("GET", "/api/config/export", read.Token, ""), 403)
	r := v.bearer("GET", "/api/config/export", cfg.Token, "")
	expect(t, r, 200)
	req, _ := http.NewRequest("POST", v.srv.URL+"/api/config/import", strings.NewReader("version: 1\nsettings:\n  backup_keep: 5\n"))
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	req.Header.Set("Content-Type", "application/yaml")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || v.server.Monitor.Settings(t.Context()).BackupKeep != 5 {
		t.Fatalf("import with a token: %d", res.StatusCode)
	}
	var audit paged[store.AuditEntry]
	v.do("GET", "/api/audit?action=config.import", nil).json(t, &audit)
	if audit.Total != 1 || audit.Items[0].APIToken != "gitops" {
		t.Fatalf("audit = %+v", audit.Items)
	}
}

func TestResolveRef(t *testing.T) {
	env := map[string]string{"CRONCROW_CFG_OPS_URL": "https://hooks.slack.com/services/a", "CRONCROW_CFG_OPS_TOKEN": "t0k", "CRONCROW_CFG_DEV_URL": "https://x", "HOME": "/root"}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	if got, err := resolveRef("ops", "slack", "url", "${CRONCROW_CFG_OPS_URL}", lookup); err != nil || got != env["CRONCROW_CFG_OPS_URL"] {
		t.Fatalf("whole reference = %q %v", got, err)
	}
	if got, err := resolveRef("ops", "ntfy", "topic", "alerts", lookup); err != nil || got != "alerts" {
		t.Fatalf("plain value = %q %v", got, err)
	}
	for name, c := range map[string]struct{ typ, key, v, want string }{
		"prefix":        {"slack", "url", "https://attacker.example/?k=${CRONCROW_CFG_OPS_URL}", "whole value"},
		"suffix":        {"slack", "url", "${CRONCROW_CFG_OPS_URL}/x", "whole value"},
		"lowercase":     {"slack", "url", "${CRONCROW_CFG_ops_url}", "whole value"},
		"other prefix":  {"slack", "url", "${HOME}", "whole value"},
		"not secret":    {"ntfy", "url", "${CRONCROW_CFG_OPS_URL}", "only taken by secret fields"},
		"shown field":   {"telegram", "chat_id", "${CRONCROW_CFG_OPS_CHAT_ID}", "only taken by secret fields"},
		"other channel": {"slack", "url", "${CRONCROW_CFG_DEV_URL}", "must be ${CRONCROW_CFG_OPS_URL}"},
		"other key":     {"ntfy", "token", "${CRONCROW_CFG_OPS_URL}", "must be ${CRONCROW_CFG_OPS_TOKEN}"},
		"unset":         {"gotify", "token", "${CRONCROW_CFG_OPS_TOKEN_X}", "must be"},
	} {
		if got, err := resolveRef("ops", c.typ, c.key, c.v, lookup); err == nil || !strings.Contains(err.Error(), c.want) || got != "" {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	delete(env, "CRONCROW_CFG_OPS_TOKEN")
	if _, err := resolveRef("ops", "gotify", "token", "${CRONCROW_CFG_OPS_TOKEN}", lookup); err == nil || !strings.Contains(err.Error(), "is not set") {
		t.Fatalf("unset: %v", err)
	}
	if secretRef("ops alerts", "url") != "${CRONCROW_CFG_OPS_ALERTS_URL}" {
		t.Fatal(secretRef("ops alerts", "url"))
	}
}

// TestConfigReferencesCannotLeak: an import cannot carry the server's
// environment anywhere but into its own secret field, and the dry run
// never shows a secret.
func TestConfigReferencesCannotLeak(t *testing.T) {
	v := configEnv(t)
	t.Setenv("CRONCROW_CFG_OPS_URL", slackURL)
	t.Setenv("CRONCROW_CFG_MAIL_URL", "https://hooks.slack.com/services/T1/B1/mailsecretmailsecret")
	for name, c := range map[string]struct{ body, want string }{
		"prefix":        {"version: 1\nchannels:\n  - {name: x, type: webhook, events: [failure], config: {url: 'https://attacker.example/?k=${CRONCROW_CFG_OPS_URL}'}}\n", "whole value"},
		"url of ntfy":   {"version: 1\nchannels:\n  - {name: n, type: ntfy, events: [failure], config: {url: '${CRONCROW_CFG_N_URL}', topic: t}}\n", "only taken by secret fields"},
		"cross-channel": {"version: 1\nchannels:\n  - {name: ops, type: slack, events: [failure], config: {url: '${CRONCROW_CFG_MAIL_URL}'}}\n", "must be ${CRONCROW_CFG_OPS_URL}"},
	} {
		r := v.yamlReq("POST", "/api/config/import?dry_run=true", c.body)
		if r.status != 400 || !strings.Contains(string(r.body), c.want) || strings.Contains(string(r.body), "XXXXXXXX") || strings.Contains(string(r.body), "mailsecret") {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	// A changed secret shows as such, without its values.
	t.Setenv("CRONCROW_CFG_OPS_URL", "https://hooks.slack.com/services/T9/B9/newsecretnewsecret")
	r := v.yamlReq("POST", "/api/config/import?dry_run=true", "version: 1\nchannels:\n  - {name: ops, type: slack, events: [failure, missed], tags: [db], config: {url: '${CRONCROW_CFG_OPS_URL}'}}\n")
	expect(t, r, 200)
	var res configResult
	r.json(t, &res)
	if len(res.Changes) != 1 || len(res.Changes[0].Fields) != 1 || !res.Changes[0].Fields[0].Secret || res.Changes[0].Fields[0].Old != nil ||
		strings.Contains(string(r.body), "newsecret") || strings.Contains(string(r.body), "XXXXXXXX") {
		t.Fatalf("diff = %s", r.body)
	}
}

// TestConfigTeamsAndOwners checks teams, their members, the teams of
// channels, silences and status pages, and owners, in a configuration
// file: created, applied, and exported back unchanged.
func TestConfigTeamsAndOwners(t *testing.T) {
	v := configEnv(t)
	expect(t, v.do("POST", "/api/users", map[string]any{"email": "dev@example.com", "role": "member", "password": "long enough pw"}), 201)
	file := `version: 1
teams:
  - name: Default
    members: {}
  - name: Ops
    members:
      dev@example.com: editor
    approval:
      required: true
      ttl_minutes: 30
channels:
  - name: ops
    type: slack
    events: [failure, missed]
    tags: [db]
  - name: mail
    type: email
    events: [failure]
    team: Ops
    config:
      to: ops@example.com
owners:
  jobs:
    web-1/backup: dev@example.com
  tags:
    nightly: team:Ops
`
	// The file leaves dev in Ops only, which is not the job's team: they
	// cannot own it.
	r := v.yamlReq("POST", "/api/config/import?dry_run=true", file)
	if r.status != 400 || !strings.Contains(string(r.body), "owners.jobs.web-1/backup") {
		t.Fatalf("an owner who does not see the job: %d %s", r.status, r.body)
	}
	file = strings.Replace(file, "    members: {}\n", "    members:\n      dev@example.com: viewer\n", 1)
	var res configResult
	r = v.yamlReq("POST", "/api/config/import?dry_run=true", file)
	expect(t, r, 200)
	r.json(t, &res)
	byKey := map[string]configChange{}
	for _, c := range res.Changes {
		byKey[c.Kind+" "+c.Key] = c
	}
	if byKey["team Ops"].Action != "create" || byKey["owner tag nightly"].Action != "create" || byKey["channel mail"].Action != "update" ||
		byKey["owner job web-1/backup"].Action != "update" {
		t.Fatalf("dry run = %s", r.body)
	}
	r = v.yamlReq("POST", "/api/config/import", file)
	expect(t, r, 200)
	r.json(t, &res)
	if !res.Applied {
		t.Fatalf("apply = %s", r.body)
	}
	teams, _ := v.server.Store.Teams(t.Context(), store.AllTeams())
	if len(teams) != 2 {
		t.Fatalf("teams = %+v", teams)
	}
	ops, opsTeam := teams[1].ID, teams[1]
	if teams[1].Name != "Ops" {
		ops, opsTeam = teams[0].ID, teams[0]
	}
	if !opsTeam.RequireApproval || opsTeam.ApprovalTTLMinutes != 30 {
		t.Errorf("Ops approval = %+v", opsTeam)
	}
	chs, _ := v.server.Store.Channels(t.Context())
	for _, c := range chs {
		if c.Name == "mail" && (c.TeamID == nil || *c.TeamID != ops) {
			t.Errorf("mail channel team = %v", c.TeamID)
		}
	}
	j, _ := v.server.Store.JobByID(t.Context(), v.backupID)
	if j.OwnerUserID == nil {
		t.Errorf("job owner not set: %+v", j)
	}
	// The export says the same, and importing it changes nothing.
	out := v.export()
	for _, want := range []string{"name: Ops", "dev@example.com: editor", "team: Ops", "nightly: team:Ops", "web-1/backup: dev@example.com", "required: true", "ttl_minutes: 30"} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
	t.Setenv("CRONCROW_CFG_OPS_URL", slackURL)
	r = v.yamlReq("POST", "/api/config/import?dry_run=true", out)
	expect(t, r, 200)
	r.json(t, &res)
	if res.Created+res.Updated+res.Deleted != 0 {
		t.Fatalf("round trip changes: %s", r.body)
	}
	// Unknown teams and accounts are refused.
	for _, bad := range []string{
		"version: 1\nchannels:\n  - name: x\n    type: email\n    events: [failure]\n    team: Nope\n    config:\n      to: a@example.com\n",
		"version: 1\nteams:\n  - name: Ops\n    members:\n      nobody@example.com: viewer\n",
		"version: 1\nteams:\n  - name: Ops\n    members:\n      admin@example.com: viewer\n",
		"version: 1\nteams:\n  - name: Ops\n    approval:\n      required: true\n      ttl_minutes: 4\n",
		"version: 1\nowners:\n  tags:\n    db: team:Nope\n",
	} {
		if r := v.yamlReq("POST", "/api/config/import?dry_run=true", bad); r.status != 400 {
			t.Errorf("%q: %d %s", bad, r.status, r.body)
		}
	}
}

// TestConfigRunbooks checks runbooks are exported, imported (a new
// version only when the text changes), listed in the dry run and pruned.
func TestConfigRunbooks(t *testing.T) {
	v := configEnv(t)
	t.Setenv("CRONCROW_CFG_OPS_URL", slackURL)
	job := "# Backup\n\n1. Check the disk: `df -h /var`\n   - nested: \"yes\" #not-a-comment\n\n```sh\nrestic check\n```\n\n<b>raw HTML</b> stays text: 'quoted'"
	expect(t, v.do("PUT", "/api/jobs/"+itoa(v.backupID)+"/runbook", map[string]any{"body": job}), 200)
	expect(t, v.do("PUT", "/api/tag-runbooks/db", map[string]any{"body": "Call the DBA."}), 200)
	out := v.export()
	for _, want := range []string{"runbooks:\n  jobs:\n    web-1/backup: |-\n      # Backup\n", "  tags:\n    db: Call the DBA.\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
	// Exported, then imported again: nothing to change.
	var res configResult
	r := v.yamlReq("POST", "/api/config/import?dry_run=true", out)
	expect(t, r, 200)
	r.json(t, &res)
	if len(res.Changes) != 0 {
		t.Fatalf("round trip = %s", r.body)
	}
	file := "version: 1\nrunbooks:\n  jobs:\n    web-1/backup: |\n      # Backup\r\n      Restore from the bucket.\n  tags:\n    db: Call the DBA.\n    nightly: '# Nightly'\n"
	r = v.yamlReq("POST", "/api/config/import?dry_run=true", file)
	expect(t, r, 200)
	r.json(t, &res)
	byKey := map[string]configChange{}
	for _, c := range res.Changes {
		byKey[c.Kind+" "+c.Key] = c
	}
	upd := byKey["runbook job web-1/backup"]
	if len(res.Changes) != 2 || upd.Action != "update" || len(upd.Fields) != 1 || upd.Fields[0].Field != "body" || upd.Fields[0].New != "2 lines, 33 bytes" ||
		byKey["runbook tag nightly"].Action != "create" || res.Unchanged != 1 {
		t.Fatalf("dry run = %s", r.body)
	}
	if rb, _ := v.server.Store.Runbook(t.Context(), store.RunbookKey{JobID: v.backupID}); rb.Version != 1 {
		t.Fatalf("a dry run saved: %+v", rb)
	}
	r = v.yamlReq("POST", "/api/config/import", file)
	expect(t, r, 200)
	versions, _ := v.server.Store.RunbookVersions(t.Context(), store.RunbookKey{JobID: v.backupID})
	if len(versions) != 2 || versions[0].Body != "# Backup\nRestore from the bucket." || versions[0].Email != "admin@example.com" {
		t.Fatalf("versions = %+v", versions)
	}
	if rb, err := v.server.Store.Runbook(t.Context(), store.RunbookKey{Tag: "db"}); err != nil || rb.Version != 1 {
		t.Fatalf("unchanged tag runbook = %+v %v", rb, err)
	}
	if acts := v.auditActions(); acts[0] != "config.import" {
		t.Fatalf("audit = %v", acts)
	}
	// Prune: the runbooks the file leaves out are deleted.
	r = v.yamlReq("POST", "/api/config/import?prune=true", "version: 1\nrunbooks:\n  tags:\n    db: Call the DBA.\n")
	expect(t, r, 200)
	r.json(t, &res)
	if res.Deleted != 2 || res.Unchanged != 1 {
		t.Fatalf("prune = %s", r.body)
	}
	if list, _ := v.server.Store.Runbooks(t.Context()); len(list) != 1 || list[0].Tag != "db" {
		t.Fatalf("runbooks = %+v", list)
	}
	// Merge: an empty text deletes.
	r = v.yamlReq("POST", "/api/config/import", "version: 1\nrunbooks:\n  tags:\n    db: ''\n")
	expect(t, r, 200)
	if list, _ := v.server.Store.Runbooks(t.Context()); len(list) != 0 {
		t.Fatalf("runbooks = %+v", list)
	}
	for _, bad := range []struct{ file, where string }{
		{"version: 1\nrunbooks:\n  jobs:\n    web-1/nope: x\n", "runbooks.jobs.web-1/nope"},
		{"version: 1\nrunbooks:\n  tags:\n    Not A Tag: x\n", "runbooks.tags.Not A Tag"},
		{"version: 1\nrunbooks:\n  tags:\n    db: \"a\\0b\"\n", "NUL"},
		{"version: 1\nrunbooks:\n  tags:\n    db: " + strings.Repeat("a", store.MaxRunbookBytes+1) + "\n", "too long"},
	} {
		r := v.yamlReq("POST", "/api/config/import?dry_run=true", bad.file)
		if r.status != 400 || !strings.Contains(string(r.body), bad.where) {
			t.Errorf("%.60q: %d %s", bad.file, r.status, r.body)
		}
	}
}
