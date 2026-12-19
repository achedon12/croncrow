package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// TestAppriseChannel checks an Apprise channel's secrets (configuration
// key, service URLs, token, password) are masked in every answer and the
// configuration export, kept when sent back masked to the same server
// only, and that the test button reaches the server and reports a partial
// failure.
func TestAppriseChannel(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var mu sync.Mutex
	var sent []string
	status := http.StatusOK
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		sent = append(sent, r.URL.Path+" "+r.Header.Get("Authorization")+" "+b["urls"]+" "+b["type"])
		mu.Unlock()
		w.WriteHeader(status)
	}))
	defer fake.Close()

	key, svc, tok := "ops_alerts", "tgram://123456:SecretBotToken/789", "apprise-token-1"
	var got channelJSON
	r := e.do("POST", "/api/channels", map[string]any{"name": "ap", "type": "apprise",
		"config": map[string]string{"url": fake.URL, "config_key": key, "tag": "devops", "token": tok}, "events": []string{"failure"}})
	expect(t, r, 201)
	r.json(t, &got)
	if got.Config["config_key"] != secretMask || got.Config["token"] != secretMask || got.Config["tag"] != "devops" || got.Config["url"] != fake.URL ||
		strings.Contains(string(r.body), tok) {
		t.Fatalf("apprise = %s", r.body)
	}
	path := "/api/channels/" + itoa(got.ID)
	expect(t, e.do("POST", path+"/test", nil), 204)
	if len(sent) != 1 || sent[0] != "/notify/"+key+" Bearer "+tok+"  info" {
		t.Fatalf("sent = %q", sent)
	}

	// Stateless, with the services' URLs: masked too.
	r = e.do("POST", "/api/channels", map[string]any{"name": "ap2", "type": "apprise",
		"config": map[string]string{"url": fake.URL + "/", "urls": svc + "\njson://hooks.example.com/x", "username": "cc", "password": "pw-secret"}, "events": []string{"failure"}})
	expect(t, r, 201)
	var two channelJSON
	r.json(t, &two)
	if two.Config["urls"] != secretMask || two.Config["password"] != secretMask || two.Config["username"] != "cc" || strings.Contains(string(r.body), "SecretBotToken") {
		t.Fatalf("stateless = %s", r.body)
	}
	path2 := "/api/channels/" + itoa(two.ID)
	sent = nil
	expect(t, e.do("POST", path2+"/test", nil), 204)
	if len(sent) != 1 || !strings.HasPrefix(sent[0], "/notify/ Basic ") || !strings.Contains(sent[0], svc+",json://hooks.example.com/x info") {
		t.Fatalf("sent = %q", sent)
	}
	// 424: one of the services failed; the error says so, without a URL.
	status = http.StatusFailedDependency
	r = e.do("POST", path2+"/test", nil)
	expect(t, r, 502)
	if !strings.Contains(string(r.body), "could not notify one or more services") || strings.Contains(string(r.body), "SecretBotToken") {
		t.Fatalf("424 = %s", r.body)
	}
	status = http.StatusOK

	// The masked secrets are kept on the same server.
	put := func(p string, cfg map[string]string) resp {
		return e.do("PUT", p, map[string]any{"name": "ap", "type": "apprise", "config": cfg, "events": []string{"failure", "missed"}})
	}
	expect(t, put(path, map[string]string{"url": fake.URL + "/", "config_key": secretMask, "token": secretMask, "tag": "ops"}), 200)
	if ch, _ := e.server.Store.ChannelByID(t.Context(), got.ID); ch.Config["config_key"] != key || ch.Config["token"] != tok || ch.Config["tag"] != "ops" {
		t.Fatalf("stored = %+v", ch.Config)
	}
	expect(t, put(path2, map[string]string{"url": fake.URL, "urls": secretMask, "username": "cc", "password": secretMask}), 200)
	if ch, _ := e.server.Store.ChannelByID(t.Context(), two.ID); !strings.HasPrefix(ch.Config["urls"], svc) || ch.Config["password"] != "pw-secret" {
		t.Fatalf("stored = %+v", ch.Config)
	}
	// Never sent to another server (host, scheme, port or path): given
	// again, or refused.
	for p, cfg := range map[string]map[string]string{
		path + "?s=":  {"url": strings.Replace(fake.URL, "http://", "https://", 1), "config_key": secretMask},
		path + "?p=":  {"url": "http://127.0.0.1:1", "config_key": secretMask},
		path + "?d=":  {"url": fake.URL + "/apprise", "config_key": secretMask},
		path:          {"url": "https://evil.example.net", "config_key": secretMask},
		path + "?":    {"url": "https://evil.example.net", "config_key": "other", "token": secretMask},
		path2:         {"url": "https://evil.example.net", "urls": secretMask},
		path2 + "?x=": {"url": "https://evil.example.net", "urls": "json://x.example.com", "username": "cc", "password": secretMask},
	} {
		r = put(p, cfg)
		expect(t, r, 400)
		if !strings.Contains(string(r.body), "the URL changed") {
			t.Fatalf("%v: %s", cfg, r.body)
		}
	}
	expect(t, put(path, map[string]string{"url": "https://apprise.example.net", "config_key": "other"}), 200)
	// Never carried over to another type.
	expect(t, e.do("PUT", path2, map[string]any{"name": "ap2", "type": "gotify", "config": map[string]string{"url": fake.URL, "token": secretMask}, "events": []string{"failure"}}), 400)
	// Validation: the key's characters, both modes at once, a tag without a key.
	for _, cfg := range []map[string]string{
		{"url": fake.URL, "config_key": "../admin"},
		{"url": fake.URL, "config_key": strings.Repeat("k", 65)},
		{"url": fake.URL, "config_key": "ops", "urls": "json://x.example.com"},
		{"url": fake.URL, "urls": "json://x.example.com", "tag": "ops"},
		{"url": fake.URL},
	} {
		expect(t, e.do("POST", "/api/channels", map[string]any{"name": "bad", "type": "apprise", "config": cfg, "events": []string{"failure"}}), 400)
	}

	for _, p := range []string{"/api/channels", "/api/config/export"} {
		r = e.do("GET", p, nil)
		expect(t, r, 200)
		if strings.Contains(string(r.body), "SecretBotToken") || strings.Contains(string(r.body), "pw-secret") {
			t.Fatalf("%s leaks a secret: %s", p, r.body)
		}
	}
	if r = e.do("GET", "/api/config/export", nil); !strings.Contains(string(r.body), "${CRONCROW_CFG_AP_URLS}") {
		t.Fatalf("export = %s", r.body)
	}

	// Members cannot see the secrets nor change the channels.
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "m@example.com", "role": "member", "password": "long enough pw"}), 201)
	m := e.as("m@example.com", "long enough pw")
	r = m.do("GET", "/api/channels", nil)
	if strings.Contains(string(r.body), "SecretBotToken") {
		t.Fatalf("a member sees a secret: %s", r.body)
	}
	expect(t, m.do("POST", "/api/channels", map[string]any{"name": "ap3", "type": "apprise", "config": map[string]string{"url": fake.URL, "config_key": "x"}, "events": []string{"failure"}}), 403)
	expect(t, m.do("POST", path2+"/test", nil), 403)
}
