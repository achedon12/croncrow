package api

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/achedon12/croncrow/internal/store"
)

// hcKey is the Healthchecks.io API key of the tests: it must never come
// back, in a response, the server log or the audit log.
const hcKey = "hcro_8NmC3sQe1vP7xT2kLw9ZyA4bRf6uJ0dG"

// hcSample is what GET /api/v3/checks/ answers a read-only key.
const hcSample = `{"checks": [
	{"name": "Backups", "slug": "backups", "tags": "prod db", "desc": "", "grace": 900, "n_pings": 12, "status": "up",
	 "started": false, "last_ping": "2026-12-18T02:00:03+00:00", "next_ping": "2026-12-19T02:00:03+00:00", "manual_resume": false,
	 "methods": "", "subject": "", "subject_fail": "", "start_kw": "", "success_kw": "", "failure_kw": "", "filter_subject": false,
	 "filter_body": false, "badge_url": "https://healthchecks.io/b/2/x.svg", "timeout": 86400,
	 "unique_key": "a6c7b0a8a66bed0df66abfdab3c77736861703ee"},
	{"name": "Invoices", "slug": "invoices", "tags": "billing", "desc": "", "grace": 3600, "status": "new",
	 "schedule": "0 6 * * 1-5", "tz": "Europe/Paris", "unique_key": "0a5e3b6f27d4d1a8b0b9e01c2e2a9d0c5b3f6e7a"},
	{"name": "Calendar job", "tags": "", "grace": 60, "status": "up", "schedule": "Mon..Fri 08:00", "tz": "UTC",
	 "unique_key": "f3d9d8f45c1b6f1ad5f3e2b1c0a9e8d7c6b5a4f3"}
]}`

// fakeHealthchecks serves the Management API: body on /api/v3/checks/
// to a request with hcKey, 401 otherwise.
func fakeHealthchecks(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/checks/" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("X-Api-Key") != hcKey {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error": "wrong api key"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

const cronitorSample = `{"monitors": [
	{"key": "nightly-backup", "name": "Nightly backup", "type": "job", "schedule": "0 2 * * *", "timezone": "America/New_York", "tags": ["prod"], "grace_seconds": 300},
	{"key": "queue-worker", "name": "Queue worker", "type": "heartbeat", "schedule": "every 5 minutes", "tags": []},
	{"key": "homepage", "name": "Homepage", "type": "check", "schedule": "every 1 minute"}
]}`

func newImportEnv(t *testing.T) (*testEnv, *syncBuffer) {
	t.Helper()
	e := newEnvWith(t, func(c *Config) { c.Notify.AllowLoopback = true })
	logs := &syncBuffer{}
	e.server.Log = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	// Many imports in a row: TestImportHealthchecksRateLimit checks the
	// real limit.
	e.server.importLimiter = newBucketLimiter(100, 100, 10)
	e.setup()
	return e, logs
}

func pushChecks(t *testing.T, e *testEnv) []jobDTO {
	t.Helper()
	var list []jobDTO
	e.do("GET", "/api/checks", nil).json(t, &list)
	return list
}

func TestImportHealthchecks(t *testing.T) {
	e, logs := newImportEnv(t)
	hc := fakeHealthchecks(t, hcSample)

	// A dry run by default: the preview, nothing created or recorded.
	r := e.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey, "base_url": hc.URL + "/"})
	expect(t, r, 200)
	var res importResult
	r.json(t, &res)
	if !res.DryRun || res.Source != "healthchecks" || res.TeamID != store.DefaultTeamID || res.Create != 2 || res.Skip != 1 || res.Exists != 0 || res.Created != 0 || len(res.Items) != 3 {
		t.Fatalf("preview = %+v", res)
	}
	backups, invoices, calendar := res.Items[0], res.Items[1], res.Items[2]
	if backups.Action != "create" || backups.SourceID != "a6c7b0a8a66bed0df66abfdab3c77736861703ee" || backups.Check == nil ||
		*backups.Check.PeriodSeconds != 86400 || backups.Check.GraceMinutes != 15 || strings.Join(backups.Check.Tags, ",") != "db,prod" || backups.ID != 0 {
		t.Errorf("backups = %+v %+v", backups, backups.Check)
	}
	if invoices.Action != "create" || invoices.Check.PeriodSeconds != nil || invoices.Check.Schedule != "0 6 * * 1-5" || invoices.Check.Timezone != "Europe/Paris" || invoices.Check.GraceMinutes != 60 {
		t.Errorf("invoices = %+v %+v", invoices, invoices.Check)
	}
	if calendar.Action != "skip" || calendar.Reason == nil || calendar.Reason.Code != "unsupported_schedule" || calendar.Check != nil {
		t.Errorf("calendar = %+v", calendar)
	}
	if n := len(pushChecks(t, e)); n != 0 {
		t.Fatalf("a dry run created %d checks", n)
	}
	var audit paged[store.AuditEntry]
	e.do("GET", "/api/audit?action=import.", nil).json(t, &audit)
	if audit.Total != 0 {
		t.Fatalf("dry run audited: %+v", audit.Items)
	}

	// Applied: the checks, their tags, ping URLs and an audit entry.
	r = e.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey, "base_url": hc.URL, "dry_run": false})
	expect(t, r, 200)
	res = importResult{}
	r.json(t, &res)
	if res.DryRun || res.Created != 2 || res.Items[0].ID == 0 || !strings.Contains(res.Items[0].PingURL, "/ping/") || res.Items[2].ID != 0 {
		t.Fatalf("applied = %+v", res)
	}
	list := pushChecks(t, e)
	if len(list) != 2 {
		t.Fatalf("checks = %+v", list)
	}
	var job struct {
		Label        string   `json:"label"`
		Tags         []string `json:"tags"`
		GraceMinutes int      `json:"grace_minutes"`
		Schedule     string   `json:"schedule"`
		Timezone     string   `json:"timezone"`
		TeamID       int64    `json:"team_id"`
	}
	e.do("GET", "/api/jobs/"+itoa(res.Items[1].ID), nil).json(t, &job)
	if job.Label != "Invoices" || strings.Join(job.Tags, ",") != "billing" || job.GraceMinutes != 60 || job.Schedule != "0 6 * * 1-5" || job.Timezone != "Europe/Paris" || job.TeamID != store.DefaultTeamID {
		t.Errorf("job = %+v", job)
	}
	e.do("GET", "/api/audit?action=import.", nil).json(t, &audit)
	if audit.Total != 1 || audit.Items[0].Action != "import.healthchecks" || !strings.Contains(audit.Items[0].Details, "created: 2, skipped: 1") ||
		!strings.Contains(audit.Items[0].Details, "created Backups") {
		t.Fatalf("audit = %+v", audit.Items)
	}

	// Again: the names are taken now.
	r = e.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey, "base_url": hc.URL, "dry_run": false})
	expect(t, r, 200)
	res = importResult{}
	r.json(t, &res)
	if res.Create != 0 || res.Exists != 2 || res.Created != 0 || res.Items[0].Action != "exists" {
		t.Fatalf("again = %+v", res)
	}
	e.do("GET", "/api/audit?action=import.", nil).json(t, &audit)
	if audit.Total != 1 {
		t.Fatalf("an import that created nothing was audited: %+v", audit.Items)
	}

	// The key is never stored nor logged.
	for what, text := range map[string]string{"log": logs.String(), "audit": string(e.do("GET", "/api/audit", nil).body)} {
		if strings.Contains(text, hcKey) {
			t.Errorf("the key is in the %s", what)
		}
	}
}

func TestImportHealthchecksErrors(t *testing.T) {
	e, logs := newImportEnv(t)
	var hits atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, hcSample)
	}))
	defer elsewhere.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimSuffix(r.URL.Path, "/api/v3/checks/") {
		case "/429":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/500":
			http.Error(w, "trace with "+r.Header.Get("X-Api-Key"), http.StatusInternalServerError)
		case "/big":
			fmt.Fprint(w, `{"checks": [`+strings.Repeat(" ", 2<<20)+`]}`)
		case "/moved":
			http.Redirect(w, r, elsewhere.URL+"/api/v3/checks/", http.StatusFound)
		case "/html":
			fmt.Fprint(w, "<html>maintenance</html>")
		case "/many":
			fmt.Fprint(w, `{"checks": [`+strings.Repeat(`{"name": "x", "timeout": 60},`, 500)+`{"name": "y", "timeout": 60}]}`)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	for _, c := range []struct {
		path   string
		status int
		msg    string
	}{
		{"/401", 400, "refused the API key (401)"},
		{"/429", 502, "slow down (429)"},
		{"/500", 502, "unexpected answer (500)"},
		{"/big", 502, "larger than 2 MB"},
		{"/moved", 502, "redirect, which is not followed"},
		{"/html", 502, "not a Healthchecks.io list"},
		{"/many", 502, "more than 500 checks"},
	} {
		r := e.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey, "base_url": srv.URL + c.path})
		if r.status != c.status || !strings.Contains(string(r.body), c.msg) || strings.Contains(string(r.body), hcKey) {
			t.Errorf("%s: %d %s", c.path, r.status, r.body)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("the redirect was followed")
	}
	// Nothing listens there: the error names the host only.
	r := e.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey, "base_url": "http://127.0.0.1:1"})
	if r.status != 502 || !strings.Contains(string(r.body), "cannot reach 127.0.0.1:1") {
		t.Errorf("unreachable: %d %s", r.status, r.body)
	}
	if !strings.Contains(logs.String(), "healthchecks import failed") || strings.Contains(logs.String(), hcKey) {
		t.Errorf("log = %s", logs.String())
	}

	// Inputs.
	for _, body := range []map[string]any{
		{},
		{"api_key": ""},
		{"api_key": "two words"},
		{"api_key": strings.Repeat("k", 129)},
		{"api_key": hcKey, "base_url": "ftp://example.com"},
		{"api_key": hcKey, "base_url": "https://user:pw@example.com"},
		{"api_key": hcKey, "base_url": "https://example.com/?x=1"},
		{"api_key": hcKey, "base_url": "example.com"},
		{"api_key": hcKey, "base_url": "https://" + strings.Repeat("a", 520) + ".com"},
		// Plain http to the internet: the key would travel in clear.
		{"api_key": hcKey, "base_url": "http://192.0.2.10"},
		{"api_key": hcKey, "base_url": srv.URL, "team_id": 999},
	} {
		r := e.do("POST", "/api/import/healthchecks", body)
		if r.status != 400 && r.status != 404 {
			t.Errorf("%v: %d %s", body, r.status, r.body)
		}
		if strings.Contains(string(r.body), hcKey) {
			t.Errorf("%v: the key is in %s", body, r.body)
		}
	}
	if strings.Contains(logs.String(), hcKey) {
		t.Error("the key is in the log")
	}
}

func TestImportHealthchecksAddressPolicy(t *testing.T) {
	// Without CRONCROW_NOTIFY_ALLOW_LOOPBACK: this machine is refused,
	// over http before any request, over https when connecting.
	e := newEnv(t)
	e.setup()
	hc := fakeHealthchecks(t, hcSample)
	r := e.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey, "base_url": hc.URL})
	if r.status != 400 || !strings.Contains(string(r.body), "plain http") {
		t.Errorf("http loopback: %d %s", r.status, r.body)
	}
	for _, base := range []string{"https://127.0.0.1:1", "https://169.254.169.254"} {
		r := e.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey, "base_url": base})
		if r.status != 400 || !strings.Contains(string(r.body), "address is refused") {
			t.Errorf("%s: %d %s", base, r.status, r.body)
		}
	}
}

func TestImportHealthchecksRateLimit(t *testing.T) {
	e := newEnvWith(t, func(c *Config) { c.Notify.AllowLoopback = true })
	e.setup()
	hc := fakeHealthchecks(t, `{"checks": []}`)
	statuses := []int{}
	for range 7 {
		statuses = append(statuses, e.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey, "base_url": hc.URL}).status)
	}
	if fmt.Sprint(statuses) != "[200 200 200 200 200 429 429]" {
		t.Fatalf("statuses = %v", statuses)
	}
}

func TestImportCronitor(t *testing.T) {
	e, _ := newImportEnv(t)
	// The same names in another team do not count.
	r := e.do("POST", "/api/teams", map[string]string{"name": "Data"})
	expect(t, r, 201)
	var data teamDTO
	r.json(t, &data)
	expect(t, e.do("POST", "/api/checks", map[string]any{"name": "Nightly backup", "period_seconds": 3600, "team_id": data.ID}), 201)

	r = e.do("POST", "/api/import/cronitor", map[string]any{"content": cronitorSample})
	expect(t, r, 200)
	var res importResult
	r.json(t, &res)
	if !res.DryRun || res.Create != 2 || res.Skip != 1 || res.Exists != 0 {
		t.Fatalf("preview = %+v", res)
	}
	if it := res.Items[2]; it.Action != "skip" || it.Reason.Code != "unsupported_type" || it.Reason.Detail != "check" {
		t.Errorf("homepage = %+v", it)
	}
	// Into the team that has it: it exists there.
	r = e.do("POST", "/api/import/cronitor", map[string]any{"content": cronitorSample, "team_id": data.ID, "dry_run": false})
	expect(t, r, 200)
	res = importResult{}
	r.json(t, &res)
	if res.TeamID != data.ID || res.Exists != 1 || res.Created != 1 || res.Items[0].Action != "exists" || res.Items[1].ID == 0 {
		t.Fatalf("applied = %+v", res)
	}
	var job struct {
		TeamID int64 `json:"team_id"`
		Check  struct {
			PeriodSeconds *int `json:"period_seconds"`
		} `json:"check"`
	}
	e.do("GET", "/api/jobs/"+itoa(res.Items[1].ID), nil).json(t, &job)
	if job.TeamID != data.ID || job.Check.PeriodSeconds == nil || *job.Check.PeriodSeconds != 300 {
		t.Errorf("job = %+v", job)
	}
	var audit paged[store.AuditEntry]
	e.do("GET", "/api/audit?action=import.cronitor", nil).json(t, &audit)
	if audit.Total != 1 || !strings.Contains(audit.Items[0].Details, "created: 1, skipped: 1, already there: 1") {
		t.Fatalf("audit = %+v", audit.Items)
	}

	// cronitor.yaml, with a name twice and one too long.
	yaml := "jobs:\n  a:\n    name: Twice\n    schedule: '@hourly'\n  b:\n    name: twice\n    schedule: '@daily'\n  c:\n    name: " + strings.Repeat("n", 150) + "\n    schedule: every 2 hours\n"
	r = e.do("POST", "/api/import/cronitor", map[string]any{"content": yaml, "dry_run": true})
	expect(t, r, 200)
	res = importResult{}
	r.json(t, &res)
	if res.Create != 2 || res.Items[1].Action != "skip" || res.Items[1].Reason.Code != "duplicate" ||
		len(res.Items[2].Check.Name) != 100 || res.Items[2].Notes[0].Code != "name_shortened" {
		t.Fatalf("yaml = %+v", res)
	}

	// Inputs.
	for _, c := range []struct {
		body   any
		status int
	}{
		{map[string]any{}, 400},
		{map[string]any{"content": "   "}, 400},
		{map[string]any{"content": "hello"}, 400},
		{map[string]any{"content": `{"monitors": 1}`}, 400},
		{map[string]any{"content": strings.Repeat(" ", 1<<20+1) + "[]"}, 413},
		{map[string]any{"content": cronitorSample, "team_id": 999}, 404},
	} {
		if r := e.do("POST", "/api/import/cronitor", c.body); r.status != c.status {
			t.Errorf("%.80v: %d %s", c.body, r.status, r.body)
		}
	}
	// A body past the limit is refused before it is read whole.
	big, _ := json.Marshal(map[string]any{"content": strings.Repeat("\x01", 1<<20)})
	if r := e.do("POST", "/api/import/cronitor", json.RawMessage(big)); r.status != 400 && r.status != 413 {
		t.Errorf("escaped body: %d", r.status)
	}
}

func TestImportWithToken(t *testing.T) {
	e, _ := newImportEnv(t)
	plain := e.createToken("read")
	tok := e.createToken("ci", store.ScopeChecksImport)
	raw, _ := json.Marshal(map[string]any{"content": cronitorSample, "dry_run": false})
	body := string(raw)
	expect(t, e.bearer("POST", "/api/import/cronitor", plain.Token, body), 403)
	r := e.bearer("POST", "/api/import/cronitor", tok.Token, body)
	expect(t, r, 200)
	var res importResult
	r.json(t, &res)
	// Created, without ping URLs: a token never gets them.
	if res.Created != 2 || res.Items[0].ID == 0 || res.Items[0].PingURL != "" {
		t.Fatalf("res = %+v", res)
	}
	var audit paged[store.AuditEntry]
	e.do("GET", "/api/audit?action=import.cronitor", nil).json(t, &audit)
	if audit.Total != 1 || audit.Items[0].APIToken != "ci" {
		t.Fatalf("audit = %+v", audit.Items)
	}
	hc := fakeHealthchecks(t, hcSample)
	b, _ := json.Marshal(map[string]any{"api_key": hcKey, "base_url": hc.URL})
	expect(t, e.bearer("POST", "/api/import/healthchecks", tok.Token, string(b)), 200)
}
