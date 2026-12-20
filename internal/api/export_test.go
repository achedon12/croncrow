package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// fakeLokiAPI records the pushes' headers.
type fakeLokiAPI struct {
	*httptest.Server
	mu      sync.Mutex
	headers []http.Header
}

func newFakeLokiAPI(t *testing.T) *fakeLokiAPI {
	f := &fakeLokiAPI{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/loki/api/v1/push" {
			http.NotFound(w, r)
			return
		}
		f.mu.Lock()
		f.headers = append(f.headers, r.Header.Clone())
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeLokiAPI) last() http.Header {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.headers) == 0 {
		return nil
	}
	return f.headers[len(f.headers)-1]
}

func newExportEnv(t *testing.T, key, private bool) *testEnv {
	t.Helper()
	e := newEnvWith(t, func(c *Config) {
		if key {
			c.SecretKey = bytes.Repeat([]byte{42}, 32)
		}
		c.ExportAllowPrivate = private
		c.exportLoopback = private
	})
	e.setup()
	return e
}

type exportDTO struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	URL       string   `json:"url"`
	Auth      string   `json:"auth"`
	Username  string   `json:"username"`
	SecretSet bool     `json:"secret_set"`
	Status    string   `json:"status"`
	Queued    int      `json:"queued"`
	Kinds     []string `json:"kinds"`
	Teams     []int64  `json:"teams"`
	Transport string   `json:"transport"`
	Facility  int      `json:"facility"`
}

func TestExportDestinations(t *testing.T) {
	e := newExportEnv(t, true, true)
	f := newFakeLokiAPI(t)
	const secret = "pa55-w0rd-very-secret"
	r := e.do("POST", "/api/export/destinations", map[string]any{"name": "Grafana", "type": "loki", "url": f.URL, "tenant": "ops",
		"auth": "basic", "username": "croncrow", "secret": secret, "kinds": []string{"run", "audit"}})
	expect(t, r, http.StatusCreated)
	if strings.Contains(string(r.body), secret) {
		t.Fatalf("secret in the response: %s", r.body)
	}
	var d exportDTO
	r.json(t, &d)
	if !d.SecretSet || d.Auth != "basic" || d.Username != "croncrow" || d.Status != "new" || len(d.Kinds) != 2 {
		t.Fatalf("created %+v", d)
	}
	path := "/api/export/destinations/" + itoa(d.ID)
	// The test button sends with the credential and the tenant.
	var res struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	e.do("POST", path+"/test", nil).json(t, &res)
	h := f.last()
	if !res.OK || h == nil || h.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("croncrow:"+secret)) || h.Get("X-Scope-OrgID") != "ops" {
		t.Fatalf("test %+v, headers %v", res, h)
	}
	// Renaming keeps the credential; another URL needs it again.
	expect(t, e.do("PATCH", path, map[string]any{"name": "Grafana Cloud"}), http.StatusOK)
	other := f.URL + "/tenant-b"
	r = e.do("PATCH", path, map[string]any{"url": other})
	if r.status != http.StatusBadRequest || !strings.Contains(string(r.body), "again") {
		t.Fatalf("%d %s", r.status, r.body)
	}
	expect(t, e.do("PATCH", path, map[string]any{"auth": "bearer"}), http.StatusBadRequest)
	expect(t, e.do("PATCH", path, map[string]any{"url": other, "secret": "another one"}), http.StatusOK)
	expect(t, e.do("PATCH", path, map[string]any{"type": "syslog"}), http.StatusBadRequest)
	// Auth none drops the credential.
	r = e.do("PATCH", path, map[string]any{"auth": "none"})
	expect(t, r, http.StatusOK)
	r.json(t, &d)
	if d.SecretSet || d.Username != "" {
		t.Fatalf("after auth none %+v", d)
	}
	// A syslog destination, limited to a team.
	r = e.do("POST", "/api/export/destinations", map[string]any{"name": "rsyslog", "type": "syslog", "address": "127.0.0.1:514",
		"transport": "udp", "facility": 3, "team_filter": true, "teams": []int64{1}, "statuses": []string{"failed", "missed"}})
	expect(t, r, http.StatusCreated)
	var s exportDTO
	r.json(t, &s)
	if s.Transport != "udp" || s.Facility != 3 || len(s.Teams) != 1 {
		t.Fatalf("syslog %+v", s)
	}
	for _, bad := range []map[string]any{
		{"name": "x", "type": "syslog", "address": "127.0.0.1:514", "transport": "sctp"},
		{"name": "x", "type": "syslog", "address": "127.0.0.1", "transport": "tcp"},
		{"name": "x", "type": "syslog", "address": "127.0.0.1:514", "facility": 24},
		{"name": "x", "type": "syslog", "address": "127.0.0.1:514", "team_filter": true, "teams": []int64{}},
		{"name": "x", "type": "syslog", "address": "127.0.0.1:514", "team_filter": true, "teams": []int64{999}},
		{"name": "x", "type": "syslog", "address": "127.0.0.1:514", "kinds": []string{"everything"}},
		{"name": "x", "type": "syslog", "address": "127.0.0.1:514", "tags": []string{"Not a tag!"}},
		{"name": "x", "type": "syslog", "address": "127.0.0.1:514", "transport": "tls", "ca_pem": "nope"},
		{"name": "x", "type": "loki", "url": f.URL, "auth": "basic", "username": "u"},
		{"name": "x", "type": "loki", "url": f.URL, "auth": "bearer", "secret": "a\r\nX-Evil: 1"},
		{"name": "x", "type": "loki", "url": f.URL, "tenant": "a b"},
		{"name": "x", "type": "loki", "url": f.URL, "secret": "orphan"},
		{"name": "", "type": "loki", "url": f.URL},
		{"name": "x", "type": "kafka"},
	} {
		if r := e.do("POST", "/api/export/destinations", bad); r.status != http.StatusBadRequest {
			t.Errorf("%v: %d %s", bad, r.status, r.body)
		}
	}
	expect(t, e.do("POST", "/api/export/destinations", map[string]any{"name": "grafana cloud", "type": "loki", "url": f.URL}), http.StatusConflict)
	var list struct {
		Items []exportDTO `json:"items"`
	}
	e.do("GET", "/api/export/destinations", nil).json(t, &list)
	if len(list.Items) != 2 || list.Items[0].Name != "Grafana Cloud" {
		t.Fatalf("list %+v", list.Items)
	}
	// The audit log names the changes, never the credential.
	var audit struct {
		Items []store.AuditEntry `json:"items"`
	}
	e.do("GET", "/api/audit?action=export_destination.", nil).json(t, &audit)
	if len(audit.Items) < 6 {
		t.Fatalf("audit %+v", audit.Items)
	}
	for _, a := range audit.Items {
		if strings.Contains(a.Details, secret) || strings.Contains(a.Details, "another one") {
			t.Fatalf("secret in the audit log: %+v", a)
		}
	}
	expect(t, e.do("DELETE", path, nil), http.StatusNoContent)
	expect(t, e.do("GET", path, nil), http.StatusNotFound)
	expect(t, e.do("POST", path+"/test", nil), http.StatusNotFound)
}

func TestExportIsForServerAdmins(t *testing.T) {
	e := newExportEnv(t, true, true)
	f := newFakeLokiAPI(t)
	r := e.do("POST", "/api/export/destinations", map[string]any{"name": "Loki", "type": "loki", "url": f.URL})
	expect(t, r, http.StatusCreated)
	var d exportDTO
	r.json(t, &d)
	expect(t, e.do("POST", "/api/users", map[string]any{"email": "lead@example.com", "role": "member", "password": "long enough pw",
		"teams": []map[string]any{{"team_id": 1, "role": store.TeamAdmin}}}), http.StatusCreated)
	lead := e.as("lead@example.com", "long enough pw")
	path := "/api/export/destinations/" + itoa(d.ID)
	for _, r := range []resp{
		lead.do("GET", "/api/export/destinations", nil),
		lead.do("POST", "/api/export/destinations", map[string]any{"name": "mine", "type": "loki", "url": f.URL}),
		lead.do("GET", path, nil),
		lead.do("PATCH", path, map[string]any{"enabled": false}),
		lead.do("DELETE", path, nil),
		lead.do("POST", path+"/test", nil),
	} {
		expect(t, r, http.StatusForbidden)
	}
}

func TestExportAddressesArePublicByDefault(t *testing.T) {
	e := newExportEnv(t, true, false)
	for _, bad := range []map[string]any{
		{"name": "x", "type": "loki", "url": "http://loki.example.com"},
		{"name": "x", "type": "loki", "url": "https://10.0.0.5:3100"},
		{"name": "x", "type": "loki", "url": "https://127.0.0.1:3100"},
		{"name": "x", "type": "loki", "url": "https://localhost:3100"},
		{"name": "x", "type": "loki", "url": "https://169.254.169.254"},
		{"name": "x", "type": "syslog", "address": "192.168.1.10:514"},
		{"name": "x", "type": "syslog", "address": "[fd00::1]:514"},
	} {
		r := e.do("POST", "/api/export/destinations", bad)
		if r.status != http.StatusBadRequest || !(strings.Contains(string(r.body), "CRONCROW_EXPORT_ALLOW_PRIVATE") || strings.Contains(string(r.body), "https only")) {
			t.Errorf("%v: %d %s", bad, r.status, r.body)
		}
	}
	expect(t, e.do("POST", "/api/export/destinations", map[string]any{"name": "cloud", "type": "loki", "url": "https://logs.example.com"}), http.StatusCreated)
	expect(t, e.do("POST", "/api/export/destinations", map[string]any{"name": "s", "type": "syslog", "address": "syslog.example.com:6514", "transport": "tls"}), http.StatusCreated)
	// Allowed private networks never include link-local addresses.
	p := newExportEnv(t, true, true)
	expect(t, p.do("POST", "/api/export/destinations", map[string]any{"name": "x", "type": "loki", "url": "http://10.0.0.5:3100"}), http.StatusCreated)
	expect(t, p.do("POST", "/api/export/destinations", map[string]any{"name": "y", "type": "syslog", "address": "169.254.169.254:514"}), http.StatusBadRequest)
}

func TestExportCredentialsNeedTheSecretKey(t *testing.T) {
	e := newExportEnv(t, false, true)
	f := newFakeLokiAPI(t)
	r := e.do("POST", "/api/export/destinations", map[string]any{"name": "x", "type": "loki", "url": f.URL, "auth": "bearer", "secret": "tok"})
	if r.status != http.StatusConflict || !strings.Contains(string(r.body), "CRONCROW_SECRET_KEY") {
		t.Fatalf("%d %s", r.status, r.body)
	}
	expect(t, e.do("POST", "/api/export/destinations", map[string]any{"name": "x", "type": "loki", "url": f.URL}), http.StatusCreated)
}

// TestExportTeamDeleted checks a destination filtered on a team that is
// deleted sends nothing, not even the events of a team made afterwards,
// which never takes the deleted team's id.
func TestExportTeamDeleted(t *testing.T) {
	e := newExportEnv(t, true, true)
	filtered, all := newFakeLokiAPI(t), newFakeLokiAPI(t)
	newTeam := func(name string) int64 {
		r := e.do("POST", "/api/teams", map[string]string{"name": name})
		expect(t, r, http.StatusCreated)
		var team teamDTO
		r.json(t, &team)
		return team.ID
	}
	a := newTeam("Ops")
	r := e.do("POST", "/api/export/destinations", map[string]any{"name": "ops only", "type": "loki", "url": filtered.URL, "team_filter": true, "teams": []int64{a}})
	expect(t, r, http.StatusCreated)
	var d exportDTO
	r.json(t, &d)
	expect(t, e.do("POST", "/api/export/destinations", map[string]any{"name": "everything", "type": "loki", "url": all.URL}), http.StatusCreated)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		e.server.RunExport(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	expect(t, e.do("DELETE", "/api/teams/"+itoa(a), nil), http.StatusNoContent)
	b := newTeam("Data")
	if b == a {
		t.Fatalf("team %d took the id of the deleted team", b)
	}
	var got struct {
		TeamFilter bool    `json:"team_filter"`
		Teams      []int64 `json:"teams"`
	}
	e.do("GET", "/api/export/destinations/"+itoa(d.ID), nil).json(t, &got)
	if !got.TeamFilter || len(got.Teams) != 0 {
		t.Fatalf("after the deletion %+v", got)
	}
	// A run of each team: the unfiltered destination gets both, the
	// filtered one nothing.
	exit, dur := 1, int64(10)
	for _, team := range []int64{a, b} {
		e.server.Exporter().ObserveRun(&store.Job{ID: team, HostID: 1, Hostname: "web-1", Type: "cron", Command: "/bin/true", TeamID: team},
			&store.Run{ID: team, Status: store.StatusFailed, StartedAt: time.Now(), ExitCode: &exit, DurationMs: &dur})
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		all.mu.Lock()
		n := len(all.headers)
		all.mu.Unlock()
		if n > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if all.last() == nil {
		t.Fatal("the unfiltered destination got nothing")
	}
	time.Sleep(200 * time.Millisecond)
	if h := filtered.last(); h != nil {
		t.Fatal("the destination of the deleted team got an event")
	}
}
