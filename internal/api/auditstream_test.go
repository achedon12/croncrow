package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// fakeAuditReceiver records the deliveries of the audit log stream.
type fakeAuditReceiver struct {
	*httptest.Server
	mu     sync.Mutex
	header []http.Header
	bodies [][]byte
}

func newFakeAuditReceiver(t *testing.T) *fakeAuditReceiver {
	f := &fakeAuditReceiver{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.header = append(f.header, r.Header.Clone())
		f.bodies = append(f.bodies, b)
		f.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeAuditReceiver) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.bodies)
}

type auditWebhookResp struct {
	Enabled         bool   `json:"enabled"`
	URL             string `json:"url"`
	SecretSet       bool   `json:"secret_set"`
	Secret          string `json:"secret"`
	Status          string `json:"status"`
	Pending         int    `json:"pending"`
	LastDeliveredID *int64 `json:"last_delivered_id"`
	LastError       string `json:"last_error"`
}

func signedBy(secret string, h http.Header, body []byte) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(h.Get("X-Croncrow-Timestamp") + "." + string(body)))
	return hmac.Equal([]byte("sha256="+hex.EncodeToString(mac.Sum(nil))), []byte(h.Get("X-Croncrow-Signature")))
}

func TestAuditWebhookSettings(t *testing.T) {
	e := newExportEnv(t, true, true)
	f := newFakeAuditReceiver(t)
	var wh auditWebhookResp
	e.do("GET", "/api/audit/webhook", nil).json(t, &wh)
	if wh.Enabled || wh.SecretSet || wh.Status != "off" {
		t.Fatalf("before %+v", wh)
	}
	// A secret is needed: generated (shown once) or given.
	expect(t, e.do("PUT", "/api/audit/webhook", map[string]any{"enabled": true, "url": f.URL}), http.StatusBadRequest)
	r := e.do("PUT", "/api/audit/webhook", map[string]any{"enabled": true, "url": f.URL, "generate_secret": true})
	expect(t, r, http.StatusOK)
	r.json(t, &wh)
	secret := wh.Secret
	if !strings.HasPrefix(secret, "whsec_") || !wh.SecretSet || !wh.Enabled || wh.Status != "new" {
		t.Fatalf("saved %+v", wh)
	}
	r = e.do("GET", "/api/audit/webhook", nil)
	if strings.Contains(string(r.body), secret) {
		t.Fatalf("secret shown again: %s", r.body)
	}
	// The test entry is signed with it.
	var res struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	e.do("POST", "/api/audit/webhook/test", nil).json(t, &res)
	if !res.OK || f.count() != 1 || !signedBy(secret, f.header[0], f.bodies[0]) || !strings.Contains(string(f.bodies[0]), "audit.webhook_test") {
		t.Fatalf("test %+v, %d deliveries", res, f.count())
	}
	// Another URL needs the secret again; the same one keeps it.
	other := f.URL + "/other"
	r = e.do("PUT", "/api/audit/webhook", map[string]any{"url": other})
	if r.status != http.StatusBadRequest || !strings.Contains(string(r.body), "again") {
		t.Fatalf("%d %s", r.status, r.body)
	}
	expect(t, e.do("PUT", "/api/audit/webhook", map[string]any{"url": f.URL + "/", "enabled": true}), http.StatusOK)
	const given = "a-secret-given-by-the-siem-team"
	for _, bad := range []map[string]any{
		{"url": other, "secret": "short"},
		{"url": other, "secret": given, "generate_secret": true},
		{"url": other, "secret": "sixteen chars \r\nX-Evil: 1"},
		{"url": "ftp://siem.example.com", "secret": given},
		{"url": "", "secret": given},
	} {
		if r := e.do("PUT", "/api/audit/webhook", bad); r.status != http.StatusBadRequest {
			t.Errorf("%v: %d %s", bad, r.status, r.body)
		}
	}
	r = e.do("PUT", "/api/audit/webhook", map[string]any{"url": other, "secret": given})
	expect(t, r, http.StatusOK)
	wh = auditWebhookResp{}
	r.json(t, &wh)
	if wh.Secret != "" || wh.URL != other {
		t.Fatalf("given secret echoed or URL lost: %+v", wh)
	}
	// The audit log names the changes, never the secrets, nor the URL's
	// path.
	var audit struct {
		Items []store.AuditEntry `json:"items"`
	}
	e.do("GET", "/api/audit?action=audit_webhook.", nil).json(t, &audit)
	if len(audit.Items) < 4 {
		t.Fatalf("audit %+v", audit.Items)
	}
	for _, a := range audit.Items {
		if strings.Contains(a.Details, secret) || strings.Contains(a.Details, given) || strings.Contains(a.Details, "/other") {
			t.Fatalf("secret in the audit log: %+v", a)
		}
	}
	expect(t, e.do("DELETE", "/api/audit/webhook", nil), http.StatusNoContent)
	e.do("GET", "/api/audit/webhook", nil).json(t, &wh)
	if wh.Enabled || wh.SecretSet || wh.URL != "" {
		t.Fatalf("after the deletion %+v", wh)
	}
	expect(t, e.do("POST", "/api/audit/webhook/test", nil), http.StatusNotFound)
}

func TestAuditWebhookStreams(t *testing.T) {
	e := newExportEnv(t, true, true)
	e.server.auditStream().PollInterval = 20 * time.Millisecond
	f := newFakeAuditReceiver(t)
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
	var wh auditWebhookResp
	r := e.do("PUT", "/api/audit/webhook", map[string]any{"enabled": true, "url": f.URL, "generate_secret": true})
	expect(t, r, http.StatusOK)
	r.json(t, &wh)
	expect(t, e.do("POST", "/api/teams", map[string]string{"name": "Ops"}), http.StatusCreated)
	deadline := time.Now().Add(10 * time.Second)
	var entry store.AuditEntry
	for {
		f.mu.Lock()
		for i, b := range f.bodies {
			var a store.AuditEntry
			if json.Unmarshal(b, &a) == nil && a.Action == "team.create" && signedBy(wh.Secret, f.header[i], b) {
				entry = a
			}
		}
		f.mu.Unlock()
		if entry.ID != 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if entry.ID == 0 || entry.Actor != "admin@example.com" {
		t.Fatalf("team.create not delivered: %+v", entry)
	}
	for {
		e.do("GET", "/api/audit/webhook", nil).json(t, &wh)
		if (wh.Status == "ok" && wh.Pending == 0) || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if wh.Status != "ok" || wh.LastDeliveredID == nil || *wh.LastDeliveredID < entry.ID {
		t.Fatalf("status %+v", wh)
	}
}

func TestAuditWebhookRefusals(t *testing.T) {
	// Public addresses only by default.
	e := newExportEnv(t, true, false)
	for _, bad := range []string{"http://siem.example.com/hook", "https://10.0.0.5/hook", "https://127.0.0.1/hook", "https://localhost/hook",
		"https://169.254.169.254/latest/meta-data"} {
		r := e.do("PUT", "/api/audit/webhook", map[string]any{"enabled": true, "url": bad, "generate_secret": true})
		if r.status != http.StatusBadRequest || !(strings.Contains(string(r.body), "CRONCROW_EXPORT_ALLOW_PRIVATE") || strings.Contains(string(r.body), "https only")) {
			t.Errorf("%s: %d %s", bad, r.status, r.body)
		}
	}
	expect(t, e.do("PUT", "/api/audit/webhook", map[string]any{"enabled": true, "url": "https://siem.example.com/hook", "generate_secret": true}), http.StatusOK)
	// Without CRONCROW_SECRET_KEY no secret can be kept.
	k := newExportEnv(t, false, false)
	r := k.do("PUT", "/api/audit/webhook", map[string]any{"enabled": true, "url": "https://siem.example.com/hook", "generate_secret": true})
	if r.status != http.StatusConflict || !strings.Contains(string(r.body), "CRONCROW_SECRET_KEY") {
		t.Fatalf("%d %s", r.status, r.body)
	}
	// Server administrators only: a team admin, a member and a viewer get
	// 403.
	expect(t, e.do("POST", "/api/users", map[string]any{"email": "lead@example.com", "role": "member", "password": "long enough pw",
		"teams": []map[string]any{{"team_id": 1, "role": store.TeamAdmin}}}), http.StatusCreated)
	expect(t, e.do("POST", "/api/users", map[string]any{"email": "v@example.com", "role": "member", "password": "long enough pw",
		"teams": []map[string]any{{"team_id": 1, "role": store.TeamViewer}}}), http.StatusCreated)
	period := "from=2026-01-01T00:00:00Z&to=2026-02-01T00:00:00Z"
	for _, who := range []string{"lead@example.com", "v@example.com"} {
		u := e.as(who, "long enough pw")
		for _, r := range []resp{
			u.do("GET", "/api/audit/webhook", nil),
			u.do("PUT", "/api/audit/webhook", map[string]any{"enabled": false, "url": "https://siem.example.com/hook"}),
			u.do("DELETE", "/api/audit/webhook", nil),
			u.do("POST", "/api/audit/webhook/test", nil),
			u.do("GET", "/api/audit/export?format=csv&"+period, nil),
		} {
			expect(t, r, http.StatusForbidden)
		}
	}
}

func TestAuditExport(t *testing.T) {
	e := newEnv(t)
	e.setup()
	st := e.server.Store
	ctx := context.Background()
	day := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	for _, a := range []store.AuditEntry{
		{At: day.Add(-48 * time.Hour), Action: "user.create", Actor: "admin@example.com", Target: "before the period"},
		{At: day, Action: "channel.create", Actor: "@evil", Target: "=HYPERLINK(\"https://evil.example.com\")", Details: "+1\n-2", IP: "203.0.113.7"},
		{At: day.Add(time.Hour), Action: "channel.update", Actor: "admin@example.com", Target: "ops", Details: "\tcmd"},
		{At: day.Add(2 * time.Hour), Action: "user.delete", Actor: "admin@example.com", Target: "bob"},
	} {
		if err := st.AddAudit(ctx, &a); err != nil {
			t.Fatal(err)
		}
	}
	period := "from=" + url.QueryEscape(day.Add(-time.Hour).Format(time.RFC3339)) + "&to=" + url.QueryEscape(day.Add(24*time.Hour).Format(time.RFC3339))

	// An export never holds its own entry.
	now := time.Now().UTC()
	r := e.do("GET", "/api/audit/export?format=json&action=audit.&from="+url.QueryEscape(now.Add(-time.Hour).Format(time.RFC3339))+
		"&to="+url.QueryEscape(now.Add(time.Hour).Format(time.RFC3339)), nil)
	expect(t, r, http.StatusOK)
	if strings.TrimSpace(string(r.body)) != "[\n]" || r.header.Get("X-Croncrow-Total") != "0" {
		t.Fatalf("own entry exported: %s", r.body)
	}

	r = e.do("GET", "/api/audit/export?format=csv&action=channel.&"+period, nil)
	expect(t, r, http.StatusOK)
	if ct := r.header.Get("Content-Type"); ct != "text/csv; charset=utf-8" || !strings.Contains(r.header.Get("Content-Disposition"), `filename="croncrow-audit-20260310-20260311.csv"`) ||
		r.header.Get("X-Croncrow-Total") != "2" || r.header.Get("X-Croncrow-Truncated") != "" {
		t.Fatalf("headers %v", r.header)
	}
	rows, err := csv.NewReader(strings.NewReader(string(r.body))).ReadAll()
	if err != nil || len(rows) != 3 {
		t.Fatalf("csv %q %v", r.body, err)
	}
	if strings.Join(rows[0], ",") != "id,at,actor,user_id,api_token,action,target_type,target_id,target,details,ip" {
		t.Fatalf("header %v", rows[0])
	}
	// Formulas stay text; oldest first.
	if rows[1][2] != "'@evil" || rows[1][8] != "'=HYPERLINK(\"https://evil.example.com\")" || rows[1][9] != "'+1\n-2" || rows[2][9] != "'\tcmd" ||
		rows[1][1] != "2026-03-10T12:00:00Z" || rows[1][10] != "203.0.113.7" {
		t.Fatalf("rows %q", rows[1:])
	}

	r = e.do("GET", "/api/audit/export?format=json&q=bob&"+period, nil)
	expect(t, r, http.StatusOK)
	var list []store.AuditEntry
	r.json(t, &list)
	if r.header.Get("Content-Type") != "application/json" || len(list) != 1 || list[0].Target != "bob" {
		t.Fatalf("json %s", r.body)
	}
	r = e.do("GET", "/api/audit/export?format=json&user=999&"+period, nil)
	expect(t, r, http.StatusOK)
	r.json(t, &list)
	if len(list) != 0 || strings.TrimSpace(string(r.body)) != "[\n]" {
		t.Fatalf("empty %q", r.body)
	}

	// The period is required and bounded.
	for _, bad := range []string{
		"format=csv",
		"format=csv&from=2026-01-01T00:00:00Z",
		"format=csv&to=2026-01-01T00:00:00Z",
		"format=xlsx&" + period,
		"format=csv&from=2026-02-01T00:00:00Z&to=2026-01-01T00:00:00Z",
		"format=csv&from=2025-01-01T00:00:00Z&to=2026-01-03T00:00:00Z",
		"format=csv&from=yesterday&to=2026-01-01T00:00:00Z",
		"format=csv&user=bob&" + period,
		"format=csv&q=" + strings.Repeat("x", 201) + "&" + period,
	} {
		if r := e.do("GET", "/api/audit/export?"+bad, nil); r.status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", bad, r.status, r.body)
		}
	}
	expect(t, e.do("GET", "/api/audit/export?format=csv&from=2025-01-01T00:00:00Z&to=2026-01-02T00:00:00Z", nil), http.StatusOK)

	// Each export is in the audit log, with its period and filters.
	var audit struct {
		Items []store.AuditEntry `json:"items"`
	}
	e.do("GET", "/api/audit?action=audit.export", nil).json(t, &audit)
	if len(audit.Items) != 5 {
		t.Fatalf("exports recorded %+v", audit.Items)
	}
	first := audit.Items[3]
	if first.Actor != "admin@example.com" || !strings.Contains(first.Details, "csv, 2026-03-10T11:00:00Z to 2026-03-11T12:00:00Z, 2 entries") ||
		!strings.Contains(first.Details, "action=channel.") {
		t.Fatalf("export entry %+v", first)
	}
	if !strings.Contains(audit.Items[2].Details, `q="bob"`) {
		t.Fatalf("export entry %+v", audit.Items[2])
	}
}
