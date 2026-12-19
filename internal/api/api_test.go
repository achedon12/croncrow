package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/achedon12/croncrow/internal/monitor"
	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

type testEnv struct {
	t      *testing.T
	srv    *httptest.Server
	server *Server
	client *http.Client
	csrf   string
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	return newEnvWith(t, nil)
}

// newEnvWith is newEnv with a configuration changed by edit first.
func newEnvWith(t *testing.T, edit func(*Config)) *testEnv {
	t.Helper()
	cfg, err := ConfigFromEnv(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		edit(cfg)
	}
	cfg.DataDir = t.TempDir()
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mon := &monitor.Monitor{Store: st, Sender: notify.NewSender(notify.Policy{AllowLoopback: true}), Sync: true,
		Defaults: monitor.Defaults{RetentionDays: 30, GraceMinutes: 5}}
	cfg.SetupToken = testSetupToken
	mon.Sender.WebPush = notify.NewWebPush(st, func(ctx context.Context) string { return VAPIDSubject(cfg.WebPushSubject, mon.Settings(ctx).PublicURL) })
	mon.Sender.Store, mon.Sender.TicketAllowPrivate = st, cfg.TicketAllowPrivate()
	s := New(cfg, st, mon, nil)
	if _, _, err := s.PrepareSetup(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.InstallScript = []byte("#!/bin/sh\nVERSION=\"__CRONCROW_VERSION__\"\nURL=\"__CRONCROW_DOWNLOAD_URL__\"\n")
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return &testEnv{t: t, srv: srv, server: s, client: &http.Client{Jar: jar}}
}

type resp struct {
	status int
	body   []byte
	header http.Header
}

func (r resp) json(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.body, v); err != nil {
		t.Fatalf("decode %s: %v", r.body, err)
	}
}

func (e *testEnv) do(method, path string, body any, headers ...string) resp {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if e.csrf != "" {
		req.Header.Set("X-CSRF-Token", e.csrf)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, b, res.Header}
}

func (e *testEnv) agent(key, path string, body any) resp {
	e.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+protocol.APIPrefix+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	rb, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, rb, res.Header}
}

func expect(t *testing.T, r resp, status int) {
	t.Helper()
	if r.status != status {
		t.Fatalf("status %d, want %d: %s", r.status, status, r.body)
	}
}

const testSetupToken = "test-setup-token-0123456789"

func (e *testEnv) setup() {
	e.t.Helper()
	r := e.do("POST", "/api/setup", map[string]string{"setup_token": testSetupToken, "email": "admin@example.com", "password": "correct horse battery"})
	expect(e.t, r, http.StatusCreated)
	var s struct {
		CSRF string `json:"csrf_token"`
	}
	r.json(e.t, &s)
	e.csrf = s.CSRF
}

func TestHealthAndStatic(t *testing.T) {
	e := newEnv(t)
	r := e.do("GET", "/api/health", nil)
	expect(t, r, 200)
	if !strings.Contains(string(r.body), `"status":"ok"`) {
		t.Fatal(string(r.body))
	}
	r = e.do("GET", "/", nil)
	if r.status != 200 || !strings.Contains(string(r.body), "does not include the web UI") {
		t.Fatalf("placeholder: %d", r.status)
	}
	r = e.do("GET", "/install.sh", nil)
	if !strings.Contains(string(r.body), `VERSION="latest"`) || !strings.Contains(string(r.body), "github.com/achedon12/croncrow/releases") {
		t.Fatalf("install.sh = %s", r.body)
	}
	expect(t, e.do("GET", "/api/nope", nil), 404)
	if h := e.do("GET", "/api/health", nil).header.Get("X-Content-Type-Options"); h != "nosniff" {
		t.Error("security headers missing")
	}

	e.server.UI = fstest.MapFS{
		"index.html":    {Data: []byte("<html>app</html>")},
		"assets/app.js": {Data: []byte("console.log(1)")},
		"favicon.svg":   {Data: []byte("<svg/>")},
	}
	if r := e.do("GET", "/jobs/12", nil); r.status != 200 || string(r.body) != "<html>app</html>" {
		t.Fatalf("spa fallback: %d %s", r.status, r.body)
	}
	if r := e.do("GET", "/assets/app.js", nil); r.status != 200 || !strings.Contains(r.header.Get("Cache-Control"), "immutable") {
		t.Fatalf("asset: %d", r.status)
	}
	expect(t, e.do("GET", "/assets/missing.js", nil), 404)
}

func TestSetupLoginAndSession(t *testing.T) {
	e := newEnv(t)
	var setup struct{ Needed bool }
	e.do("GET", "/api/setup", nil).json(t, &setup)
	if !setup.Needed {
		t.Fatal("setup must be needed")
	}
	expect(t, e.do("GET", "/api/session", nil), 401)
	// The setup token is required.
	expect(t, e.do("POST", "/api/setup", map[string]string{"email": "a@example.com", "password": "correct horse battery"}), 403)
	expect(t, e.do("POST", "/api/setup", map[string]string{"setup_token": testSetupToken + "x", "email": "a@example.com", "password": "correct horse battery"}), 403)
	expect(t, e.do("POST", "/api/setup", map[string]string{"setup_token": "", "email": "a@example.com", "password": "correct horse battery"}), 403)
	expect(t, e.do("POST", "/api/setup", map[string]string{"setup_token": testSetupToken, "email": "bad", "password": "correct horse battery"}), 400)
	expect(t, e.do("POST", "/api/setup", map[string]string{"setup_token": testSetupToken, "email": "a@example.com", "password": "short"}), 400)
	e.setup()
	expect(t, e.do("POST", "/api/setup", map[string]string{"setup_token": testSetupToken, "email": "b@example.com", "password": "correct horse battery"}), 409)
	if e.server.checkSetupToken(testSetupToken) {
		t.Error("setup token still valid after setup")
	}

	r := e.do("GET", "/api/session", nil)
	expect(t, r, 200)
	var sess struct {
		Email     string `json:"email"`
		CSRFToken string `json:"csrf_token"`
	}
	r.json(t, &sess)
	if sess.Email != "admin@example.com" || sess.CSRFToken != e.csrf {
		t.Fatalf("session = %+v", sess)
	}

	// Logout needs the CSRF token.
	csrf := e.csrf
	e.csrf = ""
	expect(t, e.do("POST", "/api/logout", nil), 403)
	e.csrf = csrf
	expect(t, e.do("POST", "/api/logout", nil), 204)
	expect(t, e.do("GET", "/api/session", nil), 401)
	e.csrf = ""

	expect(t, e.do("POST", "/api/login", map[string]string{"email": "admin@example.com", "password": "wrong password!"}), 401)
	expect(t, e.do("POST", "/api/login", map[string]string{"email": "ADMIN@example.com", "password": "correct horse battery"}), 204)
	expect(t, e.do("GET", "/api/session", nil), 200)
	// Cross-site login attempts are refused.
	expect(t, e.do("POST", "/api/login", map[string]string{"email": "admin@example.com", "password": "x"}, "Origin", "https://evil.example"), 403)
}

func TestSetupTokenAndURL(t *testing.T) {
	e := newEnv(t)
	e.server.Config.SetupToken = ""
	tok, needed, err := e.server.PrepareSetup(t.Context())
	if err != nil || !needed || !strings.HasPrefix(tok, "ccsu_") || len(tok) < 30 {
		t.Fatalf("random token = %q %v %v", tok, needed, err)
	}
	if tok2, _, _ := e.server.PrepareSetup(t.Context()); tok2 == tok {
		t.Error("tokens are not random")
	}
	e.server.Config.Addr = ":8080"
	if u := e.server.SetupURL(t.Context(), "tok"); u != "http://localhost:8080/setup?token=tok" {
		t.Errorf("url = %s", u)
	}
	e.server.Config.Addr = "127.0.0.1:9000"
	if u := e.server.SetupURL(t.Context(), "a b"); u != "http://127.0.0.1:9000/setup?token=a+b" {
		t.Errorf("url = %s", u)
	}
	_ = e.server.Store.SetSetting(t.Context(), monitor.KeyPublicURL, "https://cron.example.com")
	if u := e.server.SetupURL(t.Context(), "tok"); u != "https://cron.example.com/setup?token=tok" {
		t.Errorf("url = %s", u)
	}
	// Once an admin exists there is no setup token anymore.
	if _, err := e.server.Store.CreateFirstUser(t.Context(), "a@example.com", "h"); err != nil {
		t.Fatal(err)
	}
	if _, needed, _ := e.server.PrepareSetup(t.Context()); needed {
		t.Error("setup still needed")
	}
}

func TestSetupTokenAnnouncedFiledAndSingleUse(t *testing.T) {
	e := newEnv(t)
	var logs bytes.Buffer
	e.server.Log = slog.New(slog.NewTextHandler(&logs, nil))
	// A token from CRONCROW_SETUP_TOKEN is never logged nor written.
	var out bytes.Buffer
	e.server.AnnounceSetup(t.Context(), &out, testSetupToken)
	if strings.Contains(logs.String()+out.String(), testSetupToken) || !strings.Contains(logs.String(), "CRONCROW_SETUP_TOKEN") {
		t.Fatalf("env token announced: %q %q", logs.String(), out.String())
	}
	path := filepath.Join(e.server.Config.DataDir, SetupTokenFile)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("env token written to a file")
	}

	// A random one is printed as one plain line and filed with 0600.
	e.server.Config.SetupToken = ""
	old, _, err := e.server.PrepareSetup(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != 0o600 || !info.Mode().IsRegular() {
		t.Fatalf("token file: %v %v", info, err)
	}
	b, _ := os.ReadFile(path)
	if strings.TrimSpace(string(b)) != old {
		t.Fatalf("file holds %q", b)
	}
	out.Reset()
	logs.Reset()
	e.server.AnnounceSetup(t.Context(), &out, old)
	if !strings.Contains(out.String(), "/setup?token="+old) || strings.Contains(logs.String(), old) {
		t.Fatalf("announce: %q / logs %q", out.String(), logs.String())
	}

	// A restart generates a new token: the old one stops working, and a
	// link planted in place of the file is replaced, not followed.
	target := filepath.Join(t.TempDir(), "target")
	_ = os.WriteFile(target, []byte("keep"), 0o600)
	_ = os.Remove(path)
	_ = os.Symlink(target, path)
	tok, _, err := e.server.PrepareSetup(t.Context())
	if err != nil || tok == old {
		t.Fatalf("restart token = %q %v", tok, err)
	}
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Fatal("symlink followed")
	}
	expect(t, e.do("POST", "/api/setup", map[string]string{"setup_token": old, "email": "admin@example.com", "password": "correct horse battery"}), 403)
	expect(t, e.do("POST", "/api/setup", map[string]string{"setup_token": tok, "email": "admin@example.com", "password": "correct horse battery"}), 201)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("token file kept after setup")
	}
	if e.server.checkSetupToken(tok) {
		t.Fatal("token accepted after setup")
	}
}

func TestClientIPOnlyTrustsConfiguredProxies(t *testing.T) {
	proxies, err := ParseTrustedProxies("10.0.0.0/8, 192.168.1.5")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseTrustedProxies("10.0.0.0/8,nope"); err == nil {
		t.Fatal("bad entry accepted")
	}
	s := &Server{Config: &Config{TrustedProxies: proxies}}
	req := func(remote string, xff ...string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		for _, v := range xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		r.Header.Set("X-Forwarded-Proto", "https")
		return r
	}
	cases := []struct {
		r    *http.Request
		want string
	}{
		{req("203.0.113.9:1234", "1.2.3.4"), "203.0.113.9"},                  // not a proxy: header ignored
		{req("10.0.0.2:1234", "1.2.3.4"), "1.2.3.4"},                         // one trusted proxy
		{req("10.0.0.2:1234", "6.6.6.6, 1.2.3.4"), "1.2.3.4"},                // client-written entries on the left
		{req("10.0.0.2:1234", "6.6.6.6", "1.2.3.4, 192.168.1.5"), "1.2.3.4"}, // two proxies, two headers
		{req("10.0.0.2:1234", "1.2.3.4, garbage"), "10.0.0.2"},               // garbage stops the walk
		{req("10.0.0.2:1234"), "10.0.0.2"},                                   // no header
		{req("[::ffff:10.0.0.2]:1234", "1.2.3.4"), "1.2.3.4"},                // IPv4-mapped proxy
	}
	for i, c := range cases {
		if got := s.clientIP(c.r); got != c.want {
			t.Errorf("case %d: %s, want %s", i, got, c.want)
		}
	}
	if s.isHTTPS(req("203.0.113.9:1", "")) || !s.isHTTPS(req("10.1.1.1:1", "")) {
		t.Error("X-Forwarded-Proto trusted from the wrong peer")
	}
	if _, err := ConfigFromEnv(func(k string) string {
		return map[string]string{"CRONCROW_TRUST_PROXY": "true"}[k]
	}); err == nil {
		t.Error("CRONCROW_TRUST_PROXY still accepted")
	}
}

func TestLoginFailuresSlowDownButNeverLockOut(t *testing.T) {
	e := newEnv(t)
	e.setup()
	e.csrf = ""
	// The admin logs in once from their browser: it gets a device cookie.
	r := e.do("POST", "/api/login", map[string]string{"email": "admin@example.com", "password": "correct horse battery"})
	expect(t, r, 204)
	var device *http.Cookie
	for _, c := range r.header.Values("Set-Cookie") {
		if strings.HasPrefix(c, deviceCookie+"=") {
			device, _ = http.ParseSetCookie(c)
		}
	}
	if device == nil {
		t.Fatal("no device cookie")
	}
	e.client = &http.Client{} // no cookie jar: cookies only where the test sends them
	// An attacker spreads guesses on the admin's email over many addresses
	// (each under its own limits): after a failure, unknown browsers wait.
	e.server.Config.TrustedProxies, _ = ParseTrustedProxies("127.0.0.0/8")
	try := func(ip, password string, cookie ...string) resp {
		h := []string{"X-Forwarded-For", ip}
		if len(cookie) > 0 {
			h = append(h, "Cookie", cookie[0])
		}
		return e.do("POST", "/api/login", map[string]string{"email": "admin@example.com", "password": password}, h...)
	}
	expect(t, try("198.51.100.1", "guess"), 401)
	r = try("198.51.100.2", "guess")
	expect(t, r, 429)
	if r.header.Get("Retry-After") == "" {
		t.Error("Retry-After missing")
	}
	expect(t, try("198.51.100.3", "correct horse battery"), 429) // the right password too, from an unknown browser
	// The admin's own browser gets in at once, and that resets the backoff.
	expect(t, try("198.51.100.4", "correct horse battery", device.Name+"="+device.Value), 204)
	expect(t, try("198.51.100.5", "guess"), 401)
	// A forged device cookie does not help.
	expect(t, try("198.51.100.6", "correct horse battery", device.Name+"=1.9999999999.forged"), 429)
}

func TestLoginGuardReservesAttempts(t *testing.T) {
	var g loginGuard
	now := time.Now()
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ok, _ := g.allow("fresh@example.com", now); ok {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if allowed != 1 {
		t.Fatalf("%d attempts checked at once on a fresh email", allowed)
	}
	// Once that attempt fails, the backoff applies.
	g.fail("fresh@example.com", now, true)
	if ok, wait := g.allow("fresh@example.com", now); ok || wait != time.Second {
		t.Fatalf("after the failure: %v %v", ok, wait)
	}
	if ok, _ := g.allow("fresh@example.com", now.Add(time.Second)); !ok {
		t.Fatal("not allowed once the wait is over")
	}
}

func TestLoginBackoffGrowsAndCapsPerDay(t *testing.T) {
	var g loginGuard
	now := time.Now()
	for i := 1; i <= 12; i++ {
		ok, _ := g.allow("a", now)
		if !ok {
			t.Fatalf("attempt %d refused once its wait was over", i)
		}
		g.fail("a", now, true)
		if ok, wait := g.allow("a", now); ok || wait != loginDelay(i) {
			t.Fatalf("after %d failures: ok=%v wait=%v, want %v", i, ok, wait, loginDelay(i))
		}
		now = now.Add(loginDelay(i))
	}
	if loginDelay(10) != 512*time.Second || loginDelay(11) != loginMaxBackoff || loginDelay(40) != loginMaxBackoff {
		t.Fatalf("delays: %v %v", loginDelay(11), loginDelay(12))
	}
	// The daily cap holds even when the waits are over.
	g.accounts["a"].dayFails = loginDailyCap
	if ok, wait := g.allow("a", now.Add(loginMaxBackoff)); ok || wait <= 0 {
		t.Fatal("daily cap not enforced")
	}
	if ok, _ := g.allow("b", now); !ok {
		t.Fatal("another email slowed down")
	}
	g.reset("a")
	if ok, _ := g.allow("a", now); !ok {
		t.Fatal("not reset")
	}
	if limitKey("2001:db8:1:2:3:4:5:6") != limitKey("2001:db8:1:2:ffff::1") || limitKey("2001:db8:1:2::1") == limitKey("2001:db8:1:3::1") ||
		limitKey("192.0.2.1") == limitKey("192.0.2.2") || limitKey("::ffff:192.0.2.1") != "192.0.2.1" {
		t.Fatal("address grouping")
	}
}

func TestLoginRateLimit(t *testing.T) {
	e := newEnv(t)
	e.setup()
	e.csrf = ""
	var last resp
	for i := 0; i < 11; i++ {
		last = e.do("POST", "/api/login", map[string]string{"email": "admin@example.com", "password": "nope nope nope"})
	}
	expect(t, last, 429)
	if last.header.Get("Retry-After") == "" {
		t.Error("Retry-After missing")
	}
}

func TestCSRFAndAuthRequired(t *testing.T) {
	e := newEnv(t)
	expect(t, e.do("GET", "/api/hosts", nil), 401)
	e.setup()
	csrf := e.csrf
	e.csrf = ""
	expect(t, e.do("POST", "/api/enrollment-tokens", map[string]string{"name": "x"}), 403)
	e.csrf = "wrong"
	expect(t, e.do("POST", "/api/enrollment-tokens", map[string]string{"name": "x"}), 403)
	e.csrf = csrf
	expect(t, e.do("POST", "/api/enrollment-tokens", map[string]string{"name": "x"}, "Origin", "https://evil.example"), 403)
	expect(t, e.do("POST", "/api/enrollment-tokens", map[string]string{"name": "x"}, "Sec-Fetch-Site", "cross-site"), 403)
	expect(t, e.do("POST", "/api/enrollment-tokens", map[string]string{"name": "x"}, "Origin", e.srv.URL), 201)
}

func (e *testEnv) enroll() (string, string) {
	e.t.Helper()
	r := e.do("POST", "/api/enrollment-tokens", map[string]any{"name": "web servers", "expires_in_hours": 24})
	expect(e.t, r, 201)
	var tok struct {
		ID             int64  `json:"id"`
		Token          string `json:"token"`
		InstallCommand string `json:"install_command"`
	}
	r.json(e.t, &tok)
	if !strings.HasPrefix(tok.Token, "ccen_") || !strings.Contains(tok.InstallCommand, "CRONCROW_TOKEN='"+tok.Token+"' sudo --preserve-env=CRONCROW_TOKEN sh") ||
		strings.Contains(tok.InstallCommand, "--token") ||
		!strings.Contains(tok.InstallCommand, "'"+e.srv.URL+"/install.sh'") || !strings.HasSuffix(tok.InstallCommand, "--insecure") {
		e.t.Fatalf("token = %+v", tok)
	}
	r = e.agent("", "/register", protocol.RegisterRequest{Token: tok.Token, Host: protocol.HostInfo{Hostname: "web-1", OS: "Debian 13", Timezone: "UTC", AllowCrontabEdits: true}})
	expect(e.t, r, 201)
	var reg protocol.RegisterResponse
	r.json(e.t, &reg)
	if !strings.HasPrefix(reg.APIKey, "ccak_") || reg.HeartbeatInterval != 60 {
		e.t.Fatalf("register = %+v", reg)
	}
	return tok.Token, reg.APIKey
}

func TestEnrollmentTokensAreSingleUseAndShortLived(t *testing.T) {
	e := newEnv(t)
	e.setup()
	r := e.do("POST", "/api/enrollment-tokens", map[string]any{"name": "one"})
	expect(t, r, 201)
	var tok struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
		Uses      int       `json:"uses"`
	}
	r.json(t, &tok)
	if tok.Uses != 1 || tok.ExpiresAt.Before(time.Now().Add(59*time.Minute)) || tok.ExpiresAt.After(time.Now().Add(61*time.Minute)) {
		t.Fatalf("defaults = %+v", tok)
	}
	reg := func(token, host string) int {
		return e.agent("", "/register", protocol.RegisterRequest{Token: token, Host: protocol.HostInfo{Hostname: host}}).status
	}
	if reg(tok.Token, "a") != 201 || reg(tok.Token, "b") != 403 {
		t.Fatal("default token registered two hosts")
	}
	r = e.do("POST", "/api/enrollment-tokens", map[string]any{"name": "fleet", "uses": 0, "expires_in_hours": 24})
	expect(t, r, 201)
	r.json(t, &tok)
	if tok.Uses != 0 || reg(tok.Token, "c") != 201 || reg(tok.Token, "d") != 201 {
		t.Fatal("multi-use token refused")
	}
	expect(t, e.do("POST", "/api/enrollment-tokens", map[string]any{"name": "x", "uses": -1}), 400)
	r = e.do("GET", "/api/enrollment-tokens", nil)
	var list []struct {
		Uses   int  `json:"uses"`
		UsedUp bool `json:"used_up"`
	}
	r.json(t, &list)
	if len(list) != 2 || list[0].Uses != 0 || list[0].UsedUp || list[1].Uses != 1 || !list[1].UsedUp {
		t.Fatalf("list = %+v", list)
	}
}

func TestInstallCommandQuotesEverything(t *testing.T) {
	got := InstallCommand("https://cron.example.com/a'b;rm -rf /", "ccen_x")
	want := `curl -fsSL 'https://cron.example.com/a'\''b;rm -rf //install.sh' | CRONCROW_TOKEN='ccen_x' sudo --preserve-env=CRONCROW_TOKEN sh -s -- --server 'https://cron.example.com/a'\''b;rm -rf /'`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestAgentFlowAndUI(t *testing.T) {
	e := newEnv(t)
	e.setup()
	token, key := e.enroll()

	expect(t, e.agent("", "/register", protocol.RegisterRequest{Token: "ccen_nope", Hostname: "x"}), 403)
	expect(t, e.agent("ccak_wrong", "/heartbeat", protocol.HeartbeatRequest{}), 401)
	expect(t, e.agent("", "/heartbeat", protocol.HeartbeatRequest{}), 401)

	r := e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1", Timezone: "Europe/Paris", AllowCrontabEdits: true, LogSource: "journal"}})
	expect(t, r, 200)
	next := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	inv := protocol.Inventory{Jobs: []protocol.Job{
		{Key: "k-backup", Type: protocol.JobCron, Source: "/etc/cron.d/backup", Line: 3, User: "root", Schedule: "30 3 * * *", Command: "/usr/local/bin/backup.sh --all", Trackable: true},
		{Key: "k-cert", Type: protocol.JobTimer, Source: "certbot.timer", Unit: "certbot.timer", Service: "certbot.service", Schedule: "OnCalendar=*-*-* 00,12:00:00", Command: "/usr/bin/certbot -q renew", NextRunAt: &next},
		{Key: "bad", Type: "at-job"},
	}}
	expect(t, e.agent(key, "/inventory", inv), 204)

	start := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	end := start.Add(2 * time.Second)
	code := 1
	r = e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "w-1", JobKey: "k-backup", Source: protocol.SourceWrapper, StartedAt: start},
		{RunID: "w-1", JobKey: "k-backup", Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &code, Output: "\x1b[31merror:\x1b[0m disk full\n"},
		{RunID: "x", JobKey: "unknown", Source: protocol.SourceWrapper, StartedAt: start},
		{RunID: "y", JobKey: "k-cert", Source: "bogus", StartedAt: start},
	}})
	expect(t, r, 200)
	var er protocol.EventsResponse
	r.json(t, &er)
	if er.Accepted != 2 || er.Ignored != 2 {
		t.Fatalf("events = %+v", er)
	}

	// Jobs list with filters.
	var jobs paged[jobDTO]
	e.do("GET", "/api/jobs", nil).json(t, &jobs)
	if jobs.Total != 2 || len(jobs.Items) != 2 {
		t.Fatalf("jobs = %+v", jobs)
	}
	e.do("GET", "/api/jobs?status=failing", nil).json(t, &jobs)
	if jobs.Total != 1 || jobs.Items[0].Label != "backup" || jobs.Items[0].LastRun == nil || *jobs.Items[0].LastRun.ExitCode != 1 {
		t.Fatalf("failing = %+v", jobs.Items)
	}
	backup := jobs.Items[0]
	if backup.Timezone != "Europe/Paris" || backup.Unit != nil || backup.GraceMinutes != 5 || !backup.Trackable {
		t.Errorf("backup = %+v", backup)
	}
	e.do("GET", "/api/jobs?type=timer&q=certbot", nil).json(t, &jobs)
	if jobs.Total != 1 || jobs.Items[0].Status != "unknown" || jobs.Items[0].Unit == nil || jobs.Items[0].NextRunAt == nil {
		t.Fatalf("timer = %+v", jobs.Items)
	}
	e.do("GET", "/api/jobs?per_page=1&page=2", nil).json(t, &jobs)
	if jobs.Total != 2 || len(jobs.Items) != 1 {
		t.Fatalf("paging = %+v", jobs)
	}
	expect(t, e.do("GET", "/api/jobs?status=weird", nil), 400)

	// Job detail and runs.
	var detail jobDTO
	e.do("GET", "/api/jobs/"+itoa(backup.ID), nil).json(t, &detail)
	if detail.NextRuns == nil || len(*detail.NextRuns) != 5 || (*detail.NextRuns)[0].In(mustLoc(t, "Europe/Paris")).Hour() != 3 {
		t.Fatalf("next runs = %v", detail.NextRuns)
	}
	var runs paged[runDTO]
	e.do("GET", "/api/jobs/"+itoa(backup.ID)+"/runs", nil).json(t, &runs)
	if runs.Total != 1 || runs.Items[0].Status != "failed" || *runs.Items[0].DurationMs != 2000 || runs.Items[0].Output != nil {
		t.Fatalf("runs = %+v", runs)
	}
	var run runDTO
	e.do("GET", "/api/runs/"+itoa(runs.Items[0].ID), nil).json(t, &run)
	if run.Output == nil || !strings.Contains(*run.Output, "disk full") {
		t.Fatalf("run = %+v", run)
	}
	expect(t, e.do("GET", "/api/runs/999", nil), 404)
	expect(t, e.do("GET", "/api/jobs/abc", nil), 404)

	// Overview shows the failure.
	var ov struct {
		Hosts          map[string]int `json:"hosts"`
		Jobs           map[string]int `json:"jobs"`
		RecentFailures []runDTO       `json:"recent_failures"`
		Missed         []jobRef       `json:"missed"`
		OfflineHosts   []hostDTO      `json:"offline_hosts"`
	}
	e.do("GET", "/api/overview", nil).json(t, &ov)
	if ov.Hosts["total"] != 1 || ov.Hosts["online"] != 1 || ov.Jobs["total"] != 2 || ov.Jobs["failing"] != 1 || ov.Jobs["unknown"] != 1 {
		t.Fatalf("overview = %+v", ov)
	}
	if len(ov.RecentFailures) != 1 || ov.RecentFailures[0].Job == nil || ov.RecentFailures[0].Job.Label != "backup" || ov.RecentFailures[0].Job.Hostname != "web-1" {
		t.Fatalf("recent failures = %+v", ov.RecentFailures)
	}

	// Alerts.
	var alerts paged[alertDTO]
	e.do("GET", "/api/alerts", nil).json(t, &alerts)
	if alerts.Total != 1 || alerts.Items[0].Kind != "failure" || alerts.Items[0].JobLabel == nil || *alerts.Items[0].JobLabel != "backup" {
		t.Fatalf("alerts = %+v", alerts)
	}

	// Patch grace and mute.
	r = e.do("PATCH", "/api/jobs/"+itoa(backup.ID), map[string]any{"grace_minutes": 15, "muted": true})
	expect(t, r, 200)
	r.json(t, &detail)
	if detail.GraceMinutes != 15 || detail.GraceIsDefault || !detail.Muted {
		t.Fatalf("patched = %+v", detail)
	}
	e.do("PATCH", "/api/jobs/"+itoa(backup.ID), map[string]any{"grace_minutes": nil}).json(t, &detail)
	if detail.GraceMinutes != 5 || !detail.GraceIsDefault {
		t.Fatalf("reset grace = %+v", detail)
	}
	expect(t, e.do("PATCH", "/api/jobs/"+itoa(backup.ID), map[string]any{"grace_minutes": -1}), 400)

	// Full tracking round trip.
	e.do("GET", "/api/jobs?type=timer", nil).json(t, &jobs)
	timer := jobs.Items[0]
	expect(t, e.do("POST", "/api/jobs/"+itoa(timer.ID)+"/full-tracking", map[string]bool{"enabled": true}), 409)
	r = e.do("POST", "/api/jobs/"+itoa(backup.ID)+"/full-tracking", map[string]bool{"enabled": true})
	expect(t, r, 202)
	var hb protocol.HeartbeatResponse
	e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1", AllowCrontabEdits: true}}).json(t, &hb)
	if len(hb.Instructions) != 1 || hb.Instructions[0].JobKey != "k-backup" || !hb.Instructions[0].Enabled {
		t.Fatalf("instructions = %+v", hb.Instructions)
	}
	e.do("GET", "/api/jobs/"+itoa(backup.ID), nil).json(t, &detail)
	if !detail.FullTrackingPending {
		t.Error("pending flag missing")
	}
	expect(t, e.agent(key, "/instructions/"+itoa(hb.Instructions[0].ID)+"/result", protocol.InstructionResult{OK: true}), 204)
	inv.Jobs[0].FullTracking = true
	expect(t, e.agent(key, "/inventory", inv), 204)
	e.do("GET", "/api/jobs/"+itoa(backup.ID), nil).json(t, &detail)
	if !detail.FullTracking || detail.FullTrackingPending {
		t.Fatalf("tracking = %+v", detail)
	}

	// A host that forbids edits.
	e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1", AllowCrontabEdits: false}})
	expect(t, e.do("POST", "/api/jobs/"+itoa(backup.ID)+"/full-tracking", map[string]bool{"enabled": false}), 409)

	// Hosts.
	var hosts []hostDTO
	e.do("GET", "/api/hosts", nil).json(t, &hosts)
	if len(hosts) != 1 || hosts[0].Status != "online" || hosts[0].JobCount != 2 || hosts[0].FailingCount != 1 {
		t.Fatalf("hosts = %+v", hosts)
	}
	var host hostDTO
	e.do("GET", "/api/hosts/"+itoa(hosts[0].ID), nil).json(t, &host)
	if len(host.Jobs) != 2 {
		t.Fatalf("host jobs = %d", len(host.Jobs))
	}

	// Tokens: list, revoke, reuse refused.
	var toks []map[string]any
	e.do("GET", "/api/enrollment-tokens", nil).json(t, &toks)
	if len(toks) != 1 || toks[0]["used_count"].(float64) != 1 || toks[0]["revoked"].(bool) || !strings.HasPrefix(toks[0]["token_prefix"].(string), "ccen_") {
		t.Fatalf("tokens = %+v", toks)
	}
	expect(t, e.do("DELETE", "/api/enrollment-tokens/"+itoa(int64(toks[0]["id"].(float64))), nil), 204)
	expect(t, e.agent("", "/register", protocol.RegisterRequest{Token: token, Hostname: "web-2"}), 403)

	// Deleting the host revokes its key.
	expect(t, e.do("DELETE", "/api/hosts/"+itoa(hosts[0].ID), nil), 204)
	expect(t, e.agent(key, "/heartbeat", protocol.HeartbeatRequest{}), 401)
}

func TestEventsRefuseImplausibleTimes(t *testing.T) {
	e := newEnv(t)
	e.setup()
	_, key := e.enroll()
	expect(t, e.agent(key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{{Key: "k", Type: protocol.JobCron, Schedule: "* * * * *", Command: "true"}}}), 204)
	now := time.Now().UTC()
	far := now.Add(25 * time.Hour)
	old := now.AddDate(0, 0, -31)
	early := now.Add(-time.Hour)
	r := e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "w-future", JobKey: "k", Source: protocol.SourceWrapper, StartedAt: far},
		{RunID: "w-old", JobKey: "k", Source: protocol.SourceWrapper, StartedAt: old},
		{RunID: "w-end-future", JobKey: "k", Source: protocol.SourceWrapper, StartedAt: now, EndedAt: &far},
		{RunID: "w-end-before-start", JobKey: "k", Source: protocol.SourceWrapper, StartedAt: now, EndedAt: &early},
		{RunID: "w-ok", JobKey: "k", Source: protocol.SourceWrapper, StartedAt: now.Add(time.Hour)},
	}})
	expect(t, r, 200)
	var er protocol.EventsResponse
	r.json(t, &er)
	if er.Accepted != 1 || er.Ignored != 4 {
		t.Fatalf("events = %+v", er)
	}
	var jobs paged[jobDTO]
	e.do("GET", "/api/jobs", nil).json(t, &jobs)
	if jobs.Items[0].LastRun == nil || jobs.Items[0].LastRun.StartedAt.After(time.Now()) {
		t.Fatalf("a run is dated in the future: %+v", jobs.Items[0].LastRun)
	}
}

func TestRunVolumeLimits(t *testing.T) {
	e := newEnv(t)
	e.server.Config.MaxRunsPerJobHour = 3
	e.server.Config.MaxRunsPerHostDay = 5
	e.server.Config.MaxOutputMBPerHostDay = 1
	e.setup()
	_, key := e.enroll()
	expect(t, e.agent(key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "a", Type: protocol.JobCron, Schedule: "* * * * *", Command: "a"},
		{Key: "b", Type: protocol.JobCron, Schedule: "* * * * *", Command: "b"},
	}}), 204)
	send := func(runs ...protocol.RunEvent) protocol.EventsResponse {
		t.Helper()
		r := e.agent(key, "/events", protocol.EventsRequest{Runs: runs})
		expect(t, r, 200)
		var er protocol.EventsResponse
		r.json(t, &er)
		return er
	}
	hour := time.Now().UTC().Truncate(time.Hour)
	if hour.Add(10 * time.Minute).After(time.Now()) {
		hour = hour.Add(-time.Hour)
	}
	ev := func(job, id string, at time.Time) protocol.RunEvent {
		return protocol.RunEvent{RunID: id, JobKey: job, Source: protocol.SourceWrapper, StartedAt: at}
	}
	// Per job: 3 runs starting in the same hour, the next hour is new.
	er := send(ev("a", "1", hour), ev("a", "2", hour.Add(time.Minute)), ev("a", "3", hour.Add(2*time.Minute)), ev("a", "4", hour.Add(3*time.Minute)),
		ev("a", "5", hour.Add(-time.Minute)))
	if er.Accepted != 4 || er.Ignored != 1 {
		t.Fatalf("per job: %+v", er)
	}
	// Updates of existing runs still go through.
	code := 0
	end := hour.Add(5 * time.Minute)
	if er := send(protocol.RunEvent{RunID: "1", JobKey: "a", Source: protocol.SourceWrapper, StartedAt: hour, EndedAt: &end, ExitCode: &code}); er.Accepted != 1 {
		t.Fatalf("update: %+v", er)
	}
	// Per host and day: 5 new runs in all.
	if er := send(ev("b", "1", hour), ev("b", "2", hour)); er.Accepted != 1 || er.Ignored != 1 {
		t.Fatalf("per host: %+v", er)
	}
	// Output: 1 MB per host and day, the rest is dropped and the run
	// marked truncated.
	big := strings.Repeat("x", 200*1024)
	e.server.Config.MaxRunsPerHostDay = 0
	var last protocol.RunEvent
	for i := 0; i < 8; i++ {
		last = protocol.RunEvent{RunID: "o" + strconv.Itoa(i), JobKey: "b", Source: protocol.SourceWrapper, StartedAt: hour.Add(-time.Duration(i+2) * time.Hour), Output: big}
		send(last)
	}
	var total int
	if err := e.server.Store.DB.QueryRow(`SELECT SUM(length(output)) FROM runs`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total > 1<<20 || total < 1<<20-200*1024 {
		t.Fatalf("output stored = %d", total)
	}
	var trunc int
	_ = e.server.Store.DB.QueryRow(`SELECT output_truncated FROM runs WHERE agent_run_id = ?`, last.RunID).Scan(&trunc)
	if trunc != 1 {
		t.Error("run over the budget not marked truncated")
	}
}

func TestInboxRunsAreBoundedWithinTheHostBudget(t *testing.T) {
	e := newEnv(t)
	e.server.Config.MaxRunsPerHostDay = 20 // inbox: 10 in all, 2 per user
	e.server.Config.MaxRunsPerJobHour = 0
	e.setup()
	_, key := e.enroll()
	inv := []protocol.Job{{Key: "root-backup", Type: protocol.JobCron, Schedule: "* * * * *", Command: "backup", User: "root"}}
	for i := 0; i < 10; i++ {
		u := "user" + strconv.Itoa(i)
		inv = append(inv, protocol.Job{Key: "job-" + u, Type: protocol.JobCron, Schedule: "* * * * *", Command: u, User: u})
	}
	expect(t, e.agent(key, "/inventory", protocol.Inventory{Jobs: inv}), 204)
	now := time.Now().UTC()
	n := 0
	send := func(user, job string, count int) protocol.EventsResponse {
		t.Helper()
		req := protocol.EventsRequest{InboxUser: user}
		for i := 0; i < count; i++ {
			n++
			req.Runs = append(req.Runs, protocol.RunEvent{RunID: "r" + strconv.Itoa(n), JobKey: job, Source: protocol.SourceWrapper, StartedAt: now})
		}
		r := e.agent(key, "/events", req)
		expect(t, r, 200)
		var er protocol.EventsResponse
		r.json(t, &er)
		return er
	}
	// One user gets their own share only.
	if er := send("user0", "job-user0", 5); er.Accepted != 2 || er.Ignored != 3 {
		t.Fatalf("one user: %+v", er)
	}
	// A run claimed for another user's job, or for root's, is refused.
	if er := send("user0", "job-user1", 1); er.Ignored != 1 {
		t.Fatalf("other user's job accepted: %+v", er)
	}
	if er := send("root", "root-backup", 1); er.Ignored != 1 {
		t.Fatalf("inbox run for root accepted: %+v", er)
	}
	// Many users together cannot go past the inbox's share...
	accepted := 2
	for i := 1; i < 10; i++ {
		u := "user" + strconv.Itoa(i)
		accepted += send(u, "job-"+u, 2).Accepted
	}
	if accepted != 10 {
		t.Fatalf("inbox runs accepted = %d, want 10", accepted)
	}
	// ...and the rest stays for the host's system jobs.
	if er := send("", "root-backup", 12); er.Accepted != 10 || er.Ignored != 2 {
		t.Fatalf("system runs: %+v", er)
	}
}

func TestBudgetReservationIsAtomicAndBounded(t *testing.T) {
	var b budgets
	now := time.Now()
	var wg sync.WaitGroup
	var mu sync.Mutex
	runs, bytes := 0, 0
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := b.reserve(1, "", now, 10, 1000, 300)
			created := r.run
			b.settle(r, created, r.bytes)
			mu.Lock()
			if created {
				runs++
			}
			bytes += r.bytes
			mu.Unlock()
		}()
	}
	wg.Wait()
	if runs != 10 || bytes != 1000 {
		t.Fatalf("runs = %d, bytes = %d", runs, bytes)
	}
	// What an event does not use is given back.
	var b2 budgets
	r := b2.reserve(1, "", now, 1, 1000, 500)
	b2.settle(r, false, 100)
	if r2 := b2.reserve(1, "", now, 1, 1000, 1000); !r2.run || r2.bytes != 900 {
		t.Fatalf("after refund: %+v", r2)
	}
	// However many user names a host claims, its total does not grow and
	// the number of budgets it holds stays bounded.
	var b3 budgets
	got := 0
	for i := 0; i < 1000; i++ {
		if b3.reserve(7, "u"+strconv.Itoa(i), now, 100, 0, 0).run {
			got++
		}
	}
	if got != 50 || b3.userCount(7) > maxUserBudgets {
		t.Fatalf("runs = %d, user budgets = %d", got, b3.userCount(7))
	}
	if !b3.reserve(7, "", now, 100, 0, 0).run {
		t.Fatal("system share eaten by inbox runs")
	}
	b3.forget(7)
	if len(b3.hosts) != 0 {
		t.Fatal("deleted host's budgets kept")
	}
}

func TestAgentStringsAreCleaned(t *testing.T) {
	cases := map[string]string{
		"web-1":                  "web-1",
		"evil\x1b[31mhost\n":     "evil[31mhost",
		"admin\u202Egnp.exe":     "admingnp.exe",
		"bad\xffutf8":            "bad\uFFFDutf8",
		strings.Repeat("é", 200): strings.Repeat("é", 126), // 253 bytes cut on a character
	}
	for in, want := range cases {
		if got := cleanText(in, 253); got != want {
			t.Errorf("cleanText(%q) = %q, want %q", in, got, want)
		}
	}
	if got := cleanOutput("line 1\n\tline\x002\x1b[0m\xff"); got != "line 1\n\tline2\x1b[0m\uFFFD" {
		t.Errorf("cleanOutput = %q", got)
	}
	e := newEnv(t)
	e.setup()
	_, key := e.enroll()
	expect(t, e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1\r\nFAKE LOG LINE", Timezone: "UTC"}}), 200)
	expect(t, e.agent(key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "k1", Type: protocol.JobCron, Schedule: "* * * * *", Command: "echo hi\x1b]0;title\x07", User: "root\n"},
		{Key: "k\n2", Type: protocol.JobCron, Schedule: "* * * * *", Command: "x"},
	}}), 204)
	hosts, _ := e.server.Store.Hosts(t.Context())
	if len(hosts) != 1 || hosts[0].Hostname != "web-1FAKE LOG LINE" {
		t.Fatalf("hostname = %q", hosts[0].Hostname)
	}
	j, err := e.server.Store.JobByKey(t.Context(), hosts[0].ID, "k1")
	if err != nil || j.Command != "echo hi]0;title" || j.User != "root" {
		t.Fatalf("job = %+v %v", j, err)
	}
	if _, err := e.server.Store.JobByKey(t.Context(), hosts[0].ID, "k\n2"); err == nil {
		t.Fatal("key with a control character stored")
	}
}

func TestURLsWrittenIntoScriptsAreSafe(t *testing.T) {
	for _, u := range []string{"https://cron.example.com", "http://10.0.0.5:8080/croncrow", "https://[2001:db8::1]:8443", "https://github.com/achedon12/croncrow/releases"} {
		if !SafeURL(u) {
			t.Errorf("%s refused", u)
		}
	}
	for _, u := range []string{"https://x.example/$(id)", "https://x.example/a\"b", "https://x.example/`id`", "https://x.example/a;b", "https://x.example/a b", "https://x.example/'", "ftp://x.example"} {
		if SafeURL(u) {
			t.Errorf("%s accepted", u)
		}
	}
	env := func(k, v string) func(string) string {
		return func(key string) string {
			if key == k {
				return v
			}
			return ""
		}
	}
	if _, err := ConfigFromEnv(env("CRONCROW_AGENT_DOWNLOAD_URL", `https://evil.example/"$(id)"`)); err == nil {
		t.Error("unsafe download URL accepted")
	}
	if _, err := ConfigFromEnv(env("CRONCROW_PUBLIC_URL", "https://cron.example.com/a'b")); err == nil {
		t.Error("unsafe public URL accepted")
	}
	e := newEnv(t)
	e.setup()
	expect(t, e.do("PUT", "/api/settings", map[string]any{"public_url": "https://cron.example.com/$(reboot)"}), 400)
}

func TestChannelURLsAreMasked(t *testing.T) {
	cases := []struct{ typ, in, want string }{
		{"discord", "https://discord.com/api/webhooks/1234/AbCdEf-token", "https://discord.com/api/webhooks/1234/" + secretMask},
		{"slack", "https://hooks.slack.com/services/T0/B0/XyZ", "https://hooks.slack.com/services/T0/B0/" + secretMask},
		{"webhook", "https://user:pw@example.com/hook?token=abc&x=1#frag", "https://" + secretMask + "@example.com/hook?token=" + secretMask + "&x=" + secretMask + "#" + secretMask},
		{"webhook", "https://example.com/hooks/0123456789abcdef0123/run", "https://example.com/hooks/" + secretMask + "/run"},
		{"ntfy", "https://ntfy.sh/backups", "https://ntfy.sh/backups"},
		{"webhook", "::not a url", secretMask},
	}
	for _, c := range cases {
		if got := maskURL(c.in, c.typ); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.typ, c.in, got, c.want)
		}
	}

	e := newEnv(t)
	e.setup()
	discord := "https://discord.com/api/webhooks/1234/AbCdEf-token"
	r := e.do("POST", "/api/channels", map[string]any{"name": "d", "type": "discord", "config": map[string]string{"url": discord}, "events": []string{"failure"}})
	expect(t, r, 201)
	var got struct {
		ID     int64             `json:"id"`
		Config map[string]string `json:"config"`
	}
	r.json(t, &got)
	if strings.Contains(string(r.body), "AbCdEf") || got.Config["url"] != maskURL(discord, "discord") {
		t.Fatalf("returned = %s", r.body)
	}
	// Sending the masked URL back keeps the stored one; a URL with a
	// masked part that is not the stored one is refused.
	path := "/api/channels/" + itoa(got.ID)
	expect(t, e.do("PUT", path, map[string]any{"name": "d2", "type": "discord", "config": map[string]string{"url": got.Config["url"]}, "events": []string{"failure"}}), 200)
	if ch, _ := e.server.Store.ChannelByID(t.Context(), got.ID); ch.Config["url"] != discord || ch.Name != "d2" {
		t.Fatalf("stored = %+v", ch.Config)
	}
	expect(t, e.do("PUT", path, map[string]any{"name": "d", "type": "discord", "config": map[string]string{"url": "https://discord.com/api/webhooks/9999/" + secretMask}, "events": []string{"failure"}}), 400)

	// A kept ntfy token stays with its URL only.
	r = e.do("POST", "/api/channels", map[string]any{"name": "n", "type": "ntfy", "config": map[string]string{"url": "https://ntfy.example.com", "topic": "t", "token": "tk_secret"}, "events": []string{"failure"}})
	expect(t, r, 201)
	r.json(t, &got)
	path = "/api/channels/" + itoa(got.ID)
	expect(t, e.do("PUT", path, map[string]any{"name": "n", "type": "ntfy", "config": map[string]string{"url": "https://ntfy.example.com", "topic": "t2", "token": secretMask}, "events": []string{"failure"}}), 200)
	if ch, _ := e.server.Store.ChannelByID(t.Context(), got.ID); ch.Config["token"] != "tk_secret" {
		t.Fatal("token not kept for the same URL")
	}
	// Another host, scheme or port: the token must be given again.
	for _, u := range []string{"https://evil.example.net", "http://ntfy.example.com", "https://ntfy.example.com:8443", "https://ntfy.example.com/other"} {
		r = e.do("PUT", path, map[string]any{"name": "n", "type": "ntfy", "config": map[string]string{"url": u, "topic": "t2", "token": secretMask}, "events": []string{"failure"}})
		expect(t, r, 400)
		if !strings.Contains(string(r.body), "enter the token") {
			t.Fatalf("%s: %s", u, r.body)
		}
	}
	if ch, _ := e.server.Store.ChannelByID(t.Context(), got.ID); ch.Config["token"] != "tk_secret" || ch.Config["url"] != "https://ntfy.example.com" {
		t.Fatalf("stored = %+v", ch.Config)
	}
	// With a new token, the URL may change.
	expect(t, e.do("PUT", path, map[string]any{"name": "n", "type": "ntfy", "config": map[string]string{"url": "http://ntfy.example.com", "topic": "t2", "token": "tk_new"}, "events": []string{"failure"}}), 200)
}

func TestChannelsAndSettings(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var got map[string]any
	hits := 0
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.Header.Get("X-Croncrow-Signature") == "" {
			w.WriteHeader(400)
		}
	}))
	defer hook.Close()

	expect(t, e.do("POST", "/api/channels", map[string]any{"name": "x", "type": "webhook", "config": map[string]string{"url": "ftp://x"}}), 400)
	r := e.do("POST", "/api/channels", map[string]any{"name": "Ops hook", "type": "webhook", "config": map[string]string{"url": hook.URL, "secret": "s3cret"},
		"events": []string{"failure", "host_offline"}, "enabled": true})
	expect(t, r, 201)
	r.json(t, &got)
	cfg := got["config"].(map[string]any)
	if cfg["secret"] != secretMask {
		t.Fatalf("secret not masked: %v", cfg)
	}
	id := itoa(int64(got["id"].(float64)))
	expect(t, e.do("POST", "/api/channels/"+id+"/test", nil), 204)
	if hits != 1 {
		t.Fatal("test notification not sent")
	}
	// Sending the mask back keeps the stored secret.
	r = e.do("PUT", "/api/channels/"+id, map[string]any{"name": "Ops", "type": "webhook", "config": map[string]string{"url": hook.URL, "secret": secretMask},
		"events": []string{"failure"}, "enabled": false})
	expect(t, r, 200)
	ch, _ := e.server.Store.ChannelByID(t.Context(), int64(got["id"].(float64)))
	if ch.Config["secret"] != "s3cret" || ch.Enabled || ch.Name != "Ops" {
		t.Fatalf("stored channel = %+v", ch)
	}
	var list []map[string]any
	e.do("GET", "/api/channels", nil).json(t, &list)
	if len(list) != 1 {
		t.Fatal("list")
	}
	r = e.do("POST", "/api/channels", map[string]any{"name": "Mail", "type": "email", "config": map[string]string{"to": "ops@example.com"}, "events": []string{"missed"}})
	expect(t, r, 201)
	r.json(t, &got)
	r = e.do("POST", "/api/channels/"+itoa(int64(got["id"].(float64)))+"/test", nil)
	if r.status != 502 || !strings.Contains(string(r.body), "CRONCROW_SMTP_HOST") {
		t.Fatalf("email test without smtp: %d %s", r.status, r.body)
	}
	expect(t, e.do("DELETE", "/api/channels/"+id, nil), 204)
	expect(t, e.do("DELETE", "/api/channels/"+id, nil), 404)

	var st settingsDTO
	e.do("GET", "/api/settings", nil).json(t, &st)
	if st.RetentionDays != 30 || st.DefaultGraceMinutes != 5 || st.PublicURL != "" {
		t.Fatalf("settings = %+v", st)
	}
	expect(t, e.do("PUT", "/api/settings", map[string]any{"retention_days": 0}), 400)
	expect(t, e.do("PUT", "/api/settings", map[string]any{"public_url": "javascript:alert(1)"}), 400)
	r = e.do("PUT", "/api/settings", map[string]any{"retention_days": 7, "default_grace_minutes": 10, "public_url": "https://cron.example.com/"})
	expect(t, r, 200)
	r.json(t, &st)
	if st.RetentionDays != 7 || st.DefaultGraceMinutes != 10 || st.PublicURL != "https://cron.example.com" {
		t.Fatalf("settings = %+v", st)
	}
	// The public URL is used in install commands.
	var tok map[string]any
	e.do("POST", "/api/enrollment-tokens", map[string]any{"name": "t"}, "Origin", "https://cron.example.com").json(t, &tok)
	if !strings.HasPrefix(tok["install_command"].(string), "curl -fsSL 'https://cron.example.com/install.sh'") {
		t.Fatalf("install command = %v", tok["install_command"])
	}
}

func TestAccount(t *testing.T) {
	e := newEnv(t)
	e.setup()
	expect(t, e.do("PUT", "/api/account", map[string]any{"current_password": "wrong", "new_password": "another long password"}), 403)
	expect(t, e.do("PUT", "/api/account", map[string]any{"current_password": "correct horse battery", "new_password": "short"}), 400)
	expect(t, e.do("PUT", "/api/account", map[string]any{"current_password": "correct horse battery", "email": "new@example.com", "new_password": "another long password"}), 204)
	e.csrf = ""
	expect(t, e.do("POST", "/api/login", map[string]string{"email": "new@example.com", "password": "another long password"}), 204)
}

func TestConfigFromEnv(t *testing.T) {
	env := map[string]string{
		"CRONCROW_ADDR": ":9000", "CRONCROW_RETENTION_DAYS": "7", "CRONCROW_NOTIFY_BLOCK_PRIVATE": "true",
		"CRONCROW_SMTP_HOST": "smtp.example.com", "CRONCROW_SMTP_PORT": "2525", "CRONCROW_PUBLIC_URL": "https://c.example.com/",
	}
	cfg, err := ConfigFromEnv(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":9000" || cfg.RetentionDays != 7 || !cfg.Notify.BlockPrivate || cfg.Notify.AllowLoopback || cfg.SMTP.Port != 2525 || cfg.PublicURL != "https://c.example.com" || cfg.DataDir != "/data" {
		t.Fatalf("cfg = %+v", cfg)
	}
	for k, v := range map[string]string{"CRONCROW_RETENTION_DAYS": "0", "CRONCROW_TRUSTED_PROXIES": "10.0.0.0/33", "CRONCROW_SECURE_COOKIES": "sometimes", "CRONCROW_PUBLIC_URL": "ftp://x", "CRONCROW_SMTP_TLS": "ssl", "CRONCROW_SETUP_TOKEN": "short"} {
		if _, err := ConfigFromEnv(func(key string) string {
			if key == k {
				return v
			}
			return ""
		}); err == nil {
			t.Errorf("%s=%s accepted", k, v)
		}
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func mustLoc(t *testing.T, name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}
