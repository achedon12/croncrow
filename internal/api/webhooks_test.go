package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type captured struct {
	mu      sync.Mutex
	bodies  []string
	headers []http.Header
}

func (c *captured) server(t *testing.T, status int) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.bodies = append(c.bodies, string(b))
		c.headers = append(c.headers, r.Header.Clone())
		c.mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestWebhookTemplatesAndHeaders(t *testing.T) {
	e := newEnv(t)
	e.setup()
	got := &captured{}
	hook := got.server(t, 200)
	tmpl := `{"text": {{json .title}}, "event": {{json .event}}}`
	body := func(cfg map[string]string, events ...string) map[string]any {
		cfg["url"] = hook.URL
		return map[string]any{"name": "ha", "type": "webhook", "config": cfg, "events": events}
	}

	// Template errors are refused when saving, with the reason.
	for src, want := range map[string]string{
		`{{.title`:                     "unclosed action",
		`{"t": {{.title}}}`:            "not valid JSON",
		`{{.command}}`:                 "command",
		`{{range 100}}{{end}}`:         "range only works over",
		strings.Repeat("x", 16*1024+1): "too long",
	} {
		r := e.do("POST", "/api/channels", body(map[string]string{"template": src}, "failure"))
		if r.status != 400 || !strings.Contains(string(r.body), want) {
			t.Errorf("%.20q: %d %s", src, r.status, r.body)
		}
	}
	expect(t, e.do("POST", "/api/channels", body(map[string]string{"headers": "Host: evil.example"}, "failure")), 400)
	expect(t, e.do("POST", "/api/channels", body(map[string]string{"headers": "Authorization: " + secretMask}, "failure")), 400)
	expect(t, e.do("POST", "/api/channels", body(map[string]string{"template": "x", "content_type": "bad type"}, "failure")), 400)

	r := e.do("POST", "/api/channels", body(map[string]string{"template": tmpl, "headers": "Authorization: Bearer s3cret-token\nX-Team: ops"}, "failure", "digest"))
	expect(t, r, 201)
	var ch channelJSON
	r.json(t, &ch)
	if ch.Config["headers"] != "Authorization: "+secretMask+"\nX-Team: "+secretMask || ch.Config["template"] != tmpl || strings.Contains(string(r.body), "s3cret") {
		t.Fatalf("created = %s", r.body)
	}
	r = e.do("GET", "/api/channels", nil)
	if strings.Contains(string(r.body), "s3cret") {
		t.Fatalf("list leaks a header: %s", r.body)
	}

	// The test button sends the rendered body with the headers.
	path := "/api/channels/" + itoa(ch.ID)
	expect(t, e.do("POST", path+"/test", nil), 204)
	if len(got.bodies) != 1 || got.bodies[0] != `{"text": "Croncrow test notification", "event": "test"}` ||
		got.headers[0].Get("Authorization") != "Bearer s3cret-token" || got.headers[0].Get("Content-Type") != "application/json" {
		t.Fatalf("sent %v %v", got.bodies, got.headers)
	}

	// Masked values are kept on save; a new value replaces the stored one.
	expect(t, e.do("PUT", path, body(map[string]string{"template": tmpl, "headers": ch.Config["headers"] + "\nX-New: 1"}, "failure")), 200)
	stored, _ := e.server.Store.ChannelByID(t.Context(), ch.ID)
	if stored.Config["headers"] != "Authorization: Bearer s3cret-token\nX-Team: ops\nX-New: 1" {
		t.Fatalf("stored = %q", stored.Config["headers"])
	}
	// Kept values never follow the channel to another URL.
	other := body(map[string]string{"headers": "Authorization: " + secretMask}, "failure")
	other["config"].(map[string]string)["url"] = "https://elsewhere.example.com/hook"
	if r := e.do("PUT", path, other); r.status != 400 || !strings.Contains(string(r.body), "the URL changed") {
		t.Fatalf("other host: %d %s", r.status, r.body)
	}

	// A template that fails at sending time (here, one stored before the
	// rules allowed it) is reported by the test button, and nothing is sent.
	_, _ = e.server.Store.DB.Exec(`UPDATE channels SET config = json_set(config, '$.template', ?) WHERE id = ?`,
		strings.Repeat(`{{.}}`, 3000), ch.ID)
	_, _ = e.server.Store.DB.Exec(`UPDATE channels SET config = json_set(config, '$.content_type', 'text/plain') WHERE id = ?`, ch.ID)
	r = e.do("POST", path+"/test", nil)
	if r.status != 502 || !strings.Contains(string(r.body), "body template: template: 200 actions") || len(got.bodies) != 1 {
		t.Fatalf("test = %d %s", r.status, r.body)
	}
}

func TestTemplatePreview(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var out struct {
		Body        string `json:"body"`
		ContentType string `json:"content_type"`
		Error       string `json:"error"`
	}
	r := e.do("POST", "/api/channels/preview", map[string]any{"template": `{"job": {{json .job_label}}, "code": {{.exit_code}}}`})
	expect(t, r, 200)
	r.json(t, &out)
	if out.Body != `{"job": "backup", "code": 1}` || out.ContentType != "application/json" {
		t.Fatalf("preview = %+v", out)
	}
	r = e.do("POST", "/api/channels/preview", map[string]any{"template": `{{range .digest.top_failing}}{{.job_label}} {{end}}`, "content_type": "text/plain", "event": "digest"})
	expect(t, r, 200)
	r.json(t, &out)
	if out.Body != "backup nightly-report " {
		t.Fatalf("digest preview = %+v", out)
	}
	r = e.do("POST", "/api/channels/preview", map[string]any{"template": `{{.digest.runs}}`, "event": "failure"})
	r.json(t, &out)
	if r.status != 400 || !strings.Contains(out.Error, "digest") {
		t.Fatalf("error = %d %+v", r.status, out)
	}
	expect(t, e.do("POST", "/api/channels/preview", map[string]any{"template": "x", "event": "reboot"}), 400)
	expect(t, e.do("POST", "/api/channels/preview", map[string]any{"template": ""}), 400)
}

func TestDigestSettingsAndSendNow(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var st settingsDTO
	e.do("GET", "/api/settings", nil).json(t, &st)
	if st.DigestWeekday != 1 || st.DigestHour != 8 || st.DigestTimezone != "UTC" || st.DigestLastSentAt != nil || !st.DigestNextAt.After(time.Now()) {
		t.Fatalf("defaults = %+v", st)
	}
	for _, bad := range []map[string]any{{"digest_weekday": 7}, {"digest_weekday": -1}, {"digest_hour": 24}, {"digest_timezone": "Mars/Olympus"}, {"digest_timezone": "../../etc/passwd"}} {
		expect(t, e.do("PUT", "/api/settings", bad), 400)
	}
	r := e.do("PUT", "/api/settings", map[string]any{"digest_weekday": 5, "digest_hour": 17, "digest_timezone": "Europe/Paris"})
	expect(t, r, 200)
	r.json(t, &st)
	paris, _ := time.LoadLocation("Europe/Paris")
	next := st.DigestNextAt.In(paris)
	if st.DigestWeekday != 5 || st.DigestHour != 17 || st.DigestTimezone != "Europe/Paris" || next.Weekday() != time.Friday || next.Hour() != 17 {
		t.Fatalf("settings = %+v (next %s)", st, next)
	}

	// Send now: nothing subscribed, then one channel that works and one that fails.
	var res struct {
		Sent   int `json:"sent"`
		Failed []struct {
			Name  string `json:"name"`
			Error string `json:"error"`
		} `json:"failed"`
	}
	e.do("POST", "/api/digest/send", nil).json(t, &res)
	if res.Sent != 0 || len(res.Failed) != 0 {
		t.Fatalf("res = %+v", res)
	}
	ok, bad := &captured{}, &captured{}
	okSrv, badSrv := ok.server(t, 200), bad.server(t, 500)
	expect(t, e.do("POST", "/api/channels", map[string]any{"name": "ok", "type": "webhook", "config": map[string]string{"url": okSrv.URL}, "events": []string{"digest"}}), 201)
	expect(t, e.do("POST", "/api/channels", map[string]any{"name": "down", "type": "webhook", "config": map[string]string{"url": badSrv.URL}, "events": []string{"digest"}}), 201)
	expect(t, e.do("POST", "/api/channels", map[string]any{"name": "alerts only", "type": "webhook", "config": map[string]string{"url": badSrv.URL}, "events": []string{"failure"}}), 201)
	r = e.do("POST", "/api/digest/send", nil)
	expect(t, r, 200)
	r.json(t, &res)
	if res.Sent != 1 || len(res.Failed) != 1 || res.Failed[0].Name != "down" || res.Failed[0].Error != "delivery failed (HTTP 500)" {
		t.Fatalf("res = %+v", res)
	}
	if len(ok.bodies) != 1 || !strings.Contains(ok.bodies[0], `"event":"digest"`) || !strings.Contains(ok.bodies[0], `"digest":{`) || len(bad.bodies) != 1 {
		t.Fatalf("sent %v / %v", ok.bodies, bad.bodies)
	}
	// Sending now does not count as the week's digest.
	e.do("GET", "/api/settings", nil).json(t, &st)
	if st.DigestLastSentAt != nil {
		t.Fatal("send now recorded as the weekly digest")
	}
}
