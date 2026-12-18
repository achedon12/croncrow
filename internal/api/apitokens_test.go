package api

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
)

func (e *testEnv) bearer(method, path, token string, body string) resp {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, bytes.NewBufferString(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	// No cookies: a plain client.
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, b, res.Header}
}

func TestReadOnlyAPITokens(t *testing.T) {
	e := newEnv(t)
	expect(t, e.do("GET", "/api/api-tokens", nil), 401)
	e.setup()
	_, jobID := e.agentJob()
	expect(t, e.do("POST", "/api/api-tokens", map[string]any{"name": ""}), 400)
	expect(t, e.do("POST", "/api/api-tokens", map[string]any{"name": strings.Repeat("x", 101)}), 400)
	r := e.do("POST", "/api/api-tokens", map[string]any{"name": "Grafana"})
	expect(t, r, 201)
	var tok apiTokenDTO
	r.json(t, &tok)
	if !strings.HasPrefix(tok.Token, "ccro_") || tok.Prefix != tok.Token[:9] || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("token = %+v", tok)
	}
	// Shown once: the list never has it, and the database only its hash.
	r = e.do("GET", "/api/api-tokens", nil)
	if strings.Contains(string(r.body), tok.Token) {
		t.Fatal("the list shows the token")
	}
	var stored string
	_ = e.server.Store.DB.QueryRow(`SELECT token_hash FROM api_tokens`).Scan(&stored)
	if stored == tok.Token || strings.Contains(stored, tok.Token[5:]) {
		t.Fatal("the token is stored in clear")
	}

	// Reads work.
	for _, path := range []string{"/api/overview", "/api/hosts", "/api/jobs", "/api/jobs/" + itoa(jobID), "/api/jobs/" + itoa(jobID) + "/runs",
		"/api/alerts", "/api/checks", "/api/calendar", "/api/silences"} {
		expect(t, e.bearer("GET", path, tok.Token, ""), 200)
	}
	var list []apiTokenDTO
	e.do("GET", "/api/api-tokens", nil).json(t, &list)
	if len(list) != 1 || list[0].LastUsedAt == nil {
		t.Fatalf("list = %+v", list)
	}
	// Nothing else: no writes, no settings, channels, tokens, statistics,
	// run output or agent API, and no ping URL.
	expect(t, e.bearer("PATCH", "/api/jobs/"+itoa(jobID), tok.Token, `{"muted":true}`), 401)
	expect(t, e.bearer("DELETE", "/api/hosts/1", tok.Token, ""), 401)
	expect(t, e.bearer("POST", "/api/checks", tok.Token, `{"name":"x","period_seconds":3600}`), 401)
	expect(t, e.bearer("POST", "/api/api-tokens", tok.Token, `{"name":"x"}`), 401)
	for _, path := range []string{"/api/api-tokens", "/api/settings", "/api/channels", "/api/enrollment-tokens", "/api/stats", "/api/session"} {
		if r := e.bearer("GET", path, tok.Token, ""); r.status == 200 && path != "/api/session" {
			t.Errorf("%s readable with a token", path)
		}
	}
	expect(t, e.bearer("POST", "/api/agent/v1/heartbeat", tok.Token, `{}`), 401)
	e.do("POST", "/api/checks", map[string]any{"name": "nightly", "period_seconds": 3600})
	if r := e.bearer("GET", "/api/checks", tok.Token, ""); strings.Contains(string(r.body), "/ping/") {
		t.Fatalf("ping URL shown to a token: %s", r.body)
	}
	if r := e.bearer("GET", "/api/session", tok.Token, ""); strings.Contains(string(r.body), `"authenticated":true`) {
		t.Fatal("a token opens a session")
	}

	// Wrong or revoked tokens.
	expect(t, e.bearer("GET", "/api/jobs", tok.Token+"x", ""), 401)
	expect(t, e.bearer("GET", "/api/jobs", "ccen_notatoken", ""), 401)
	expect(t, e.bearer("GET", "/api/jobs", "", ""), 401)
	expect(t, e.do("DELETE", "/api/api-tokens/"+itoa(tok.ID), nil), 204)
	expect(t, e.do("DELETE", "/api/api-tokens/"+itoa(tok.ID), nil), 404)
	expect(t, e.bearer("GET", "/api/jobs", tok.Token, ""), 401)
}
