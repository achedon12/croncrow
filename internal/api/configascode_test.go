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
		"other variable": {"version: 1\nchannels:\n  - name: x\n    type: webhook\n    events: [failure]\n    config: {url: 'https://example.com/${CRONCROW_SECRET_KEY}'}\n", "only variables named CRONCROW_CFG_"},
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

func TestResolveRefs(t *testing.T) {
	env := map[string]string{"CRONCROW_CFG_A": "x", "HOME": "/root"}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	for in, want := range map[string]string{"plain": "plain", "${CRONCROW_CFG_A}": "x", "https://h/${CRONCROW_CFG_A}/y": "https://h/x/y", "$HOME": "$HOME"} {
		if got, err := resolveRefs(in, lookup); err != nil || got != want {
			t.Errorf("%q = %q %v", in, got, err)
		}
	}
	for _, in := range []string{"${HOME}", "${CRONCROW_CFG_B}", "${CRONCROW_CFG_a}", "${}"} {
		if _, err := resolveRefs(in, lookup); err == nil {
			t.Errorf("%q resolved", in)
		}
	}
	if secretRef("ops alerts", "url") != "${CRONCROW_CFG_OPS_ALERTS_URL}" {
		t.Fatal(secretRef("ops alerts", "url"))
	}
}
