package api

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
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

// fakeHealthchecks serves the Management API over TLS: body on
// /api/v3/checks/ to a request with hcKey, 401 otherwise.
func fakeHealthchecks(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

// useFake points the server's Healthchecks.io at a fake: its default
// address, and the test seams that let it reach this machine and trust
// the fake's certificate (every httptest TLS server has the same). Call
// it before the server's first import.
func useFake(s *Server, srv *httptest.Server) {
	s.importLoopback = true
	s.importTLS = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	s.importDefaultURL = srv.URL
}

const cronitorSample = `{"monitors": [
	{"key": "nightly-backup", "name": "Nightly backup", "type": "job", "schedule": "0 2 * * *", "timezone": "America/New_York", "tags": ["prod"], "grace_seconds": 300},
	{"key": "queue-worker", "name": "Queue worker", "type": "heartbeat", "schedule": "every 5 minutes", "tags": []},
	{"key": "homepage", "name": "Homepage", "type": "check", "schedule": "every 1 minute"}
]}`

func newImportEnv(t *testing.T) (*testEnv, *syncBuffer) {
	t.Helper()
	e := newEnv(t)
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
	useFake(e.server, hc)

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
	r = e.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey, "dry_run": false})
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
	r = e.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey, "dry_run": false})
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
	elsewhere := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, hcSample)
	}))
	defer elsewhere.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimSuffix(r.URL.Path, "/api/v3/checks/") {
		case "/429":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/500":
			http.Error(w, "trace with "+r.Header.Get("X-Api-Key"), http.StatusInternalServerError)
		case "/big":
			fmt.Fprint(w, `{"checks": [`+strings.Repeat(" ", 2<<20)+`]}`)
		case "/moved":
			http.Redirect(w, r, elsewhere.URL+"/api/v3/checks/", http.StatusFound)
		case "/private":
			http.Redirect(w, r, "https://10.0.0.1/api/v3/checks/", http.StatusFound)
		case "/html":
			fmt.Fprint(w, "<html>maintenance</html>")
		case "/many":
			fmt.Fprint(w, `{"checks": [`+strings.Repeat(`{"name": "x", "timeout": 60},`, 500)+`{"name": "y", "timeout": 60}]}`)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	useFake(e.server, srv)
	// Whatever went wrong, the same answer: it tells nothing about the
	// address. Redirects, here to another host or a private address, are
	// never followed.
	for _, path := range []string{"/401", "/429", "/500", "/big", "/moved", "/private", "/html"} {
		r := e.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey, "base_url": srv.URL + path})
		if r.status != 502 || !strings.Contains(string(r.body), "could not read the checks from Healthchecks.io") {
			t.Errorf("%s: %d %s", path, r.status, r.body)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("a redirect was followed")
	}
	r := e.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey, "base_url": srv.URL + "/many"})
	if r.status != 400 || !strings.Contains(string(r.body), "more than 500 checks") {
		t.Errorf("many: %d %s", r.status, r.body)
	}
	// Nothing listens there: the same answer.
	r = e.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey, "base_url": "https://127.0.0.1:1"})
	if r.status != 502 || !strings.Contains(string(r.body), "could not read the checks") {
		t.Errorf("unreachable: %d %s", r.status, r.body)
	}
	// The log says why, with the host, never the key.
	if !strings.Contains(logs.String(), "healthchecks import failed") || !strings.Contains(logs.String(), "redirected (302)") ||
		strings.Contains(logs.String(), hcKey) {
		t.Errorf("log = %s", logs.String())
	}

	// Inputs.
	for _, body := range []map[string]any{
		{},
		{"api_key": ""},
		{"api_key": "two words"},
		{"api_key": strings.Repeat("k", 129)},
		{"api_key": hcKey, "base_url": "ftp://example.com"},
		// Plain http: the key would travel in clear.
		{"api_key": hcKey, "base_url": "http://hc.example.com"},
		{"api_key": hcKey, "base_url": "https://user:pw@example.com"},
		{"api_key": hcKey, "base_url": "https://example.com/?x=1"},
		{"api_key": hcKey, "base_url": "example.com"},
		{"api_key": hcKey, "base_url": "https://" + strings.Repeat("a", 520) + ".com"},
		{"api_key": hcKey, "team_id": 999},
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

// TestImportHealthchecksAddressPolicy points the importer at every range
// it must not reach: refused when connecting, before anything is sent.
func TestImportHealthchecksAddressPolicy(t *testing.T) {
	e, logs := newImportEnv(t)
	for _, base := range []string{
		"https://127.0.0.1:1", "https://[::1]:1", "https://localhost:1",
		"https://10.0.0.1", "https://172.16.0.1", "https://192.168.1.1", "https://[fc00::1]", "https://[fd12:3456::1]",
		"https://100.64.0.1", "https://169.254.169.254", "https://[fe80::1]", "https://0.0.0.0", "https://224.0.0.1",
	} {
		r := e.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey, "base_url": base})
		if r.status != 502 || !strings.Contains(string(r.body), "could not read the checks") {
			t.Errorf("%s: %d %s", base, r.status, r.body)
		}
	}
	if n := strings.Count(logs.String(), "destination address not allowed"); n != 13 {
		t.Errorf("%d refused: %s", n, logs.String())
	}

	// CRONCROW_IMPORT_ALLOW_PRIVATE opens private networks, never this
	// machine nor link-local addresses.
	cfg, err := ConfigFromEnv(func(k string) string { return map[string]string{"CRONCROW_IMPORT_ALLOW_PRIVATE": "true"}[k] })
	if err != nil || !cfg.ImportAllowPrivate {
		t.Fatalf("%+v %v", cfg, err)
	}
	if _, err := ConfigFromEnv(func(k string) string { return map[string]string{"CRONCROW_IMPORT_ALLOW_PRIVATE": "maybe"}[k] }); err == nil {
		t.Error("a wrong value passes")
	}
	open := newEnvWith(t, func(c *Config) { c.ImportAllowPrivate = true })
	p := open.server.importPolicy()
	if !p.AllowPrivate || p.AllowLoopback || e.server.importPolicy().AllowPrivate {
		t.Fatalf("policy = %+v", p)
	}
	for addr, ok := range map[string]bool{"10.0.0.1": true, "192.168.1.1": true, "fd12::1": true, "100.64.0.1": true, "127.0.0.1": false, "169.254.169.254": false} {
		if got := p.Check(netip.MustParseAddr(addr)) == nil; got != ok {
			t.Errorf("%s with the opt-in: %v", addr, got)
		}
	}
}

// TestImportHealthchecksCustomURL: only server administrators choose the
// address; others import from the default one.
func TestImportHealthchecksCustomURL(t *testing.T) {
	e, _ := newImportEnv(t)
	hc := fakeHealthchecks(t, hcSample)
	useFake(e.server, hc)
	expect(t, e.do("POST", "/api/users", map[string]any{"email": "ed@example.com", "role": "member", "password": "long enough pw",
		"teams": []map[string]any{{"team_id": store.DefaultTeamID, "role": store.TeamEditor}}}), 201)
	ed := e.as("ed@example.com", "long enough pw")
	r := ed.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey, "base_url": hc.URL})
	if r.status != 403 || !strings.Contains(string(r.body), "server administrator") {
		t.Fatalf("editor with an address: %d %s", r.status, r.body)
	}
	expect(t, ed.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey}), 200)
	expect(t, e.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey, "base_url": hc.URL}), 200)
}

func TestImportHealthchecksRateLimit(t *testing.T) {
	e := newEnv(t)
	e.setup()
	useFake(e.server, fakeHealthchecks(t, `{"checks": []}`))
	statuses := []int{}
	for range 7 {
		statuses = append(statuses, e.do("POST", "/api/import/healthchecks", map[string]any{"api_key": hcKey}).status)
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
	useFake(e.server, fakeHealthchecks(t, hcSample))
	b, _ := json.Marshal(map[string]any{"api_key": hcKey})
	expect(t, e.bearer("POST", "/api/import/healthchecks", tok.Token, string(b)), 200)
}

func TestHealthchecksBase(t *testing.T) {
	for raw, want := range map[string]string{
		"https://hc.example.com":          "https://hc.example.com",
		"https://hc.example.com/":         "https://hc.example.com",
		"https://hc.example.com:8443/hc/": "https://hc.example.com:8443/hc",
		"https://[2001:db8::1]:8443":      "https://[2001:db8::1]:8443",
		"http://hc.example.com":           "",
		"https://user:pw@hc.example.com":  "",
		"https://hc.example.com/?x=1":     "",
		"https://hc.example.com/#top":     "",
		"https://hc.example.com/a%20b":    "",
		"https://hc.example.com/a;b":      "",
		"https://hc_example.com":          "",
		"https://hc.example.com.:443":     "",
		"https://hc.example.com/a/../b":   "https://hc.example.com/a/../b",
		"https://":                        "",
		"https:///api":                    "",
	} {
		got, err := healthchecksBase(raw)
		if want == "" {
			if err == nil {
				t.Errorf("%q: %q, want an error", raw, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", raw, got, err, want)
		}
	}
}
