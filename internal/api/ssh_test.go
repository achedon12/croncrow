package api

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/sshpoll"
	"github.com/achedon12/croncrow/internal/sshpoll/sshtest"
	"github.com/achedon12/croncrow/internal/store"
)

// sshReplies maps the fixed commands to the fixture host's output.
func sshReplies(now time.Time) map[string]sshtest.Reply {
	h := sshtest.Host(now)
	return map[string]sshtest.Reply{
		sshpoll.CmdHostInfo: {Stdout: h["hostinfo"]}, sshpoll.CmdCrontab: {Stdout: h["crontab"]},
		sshpoll.CmdCronFiles: {Stdout: h["cronfiles"]}, sshpoll.CmdTimersJSON: {Stdout: h["timers"]},
		sshpoll.CmdTimerProps: {Stdout: h["timerprops"]}, sshpoll.CmdServiceProps: {Stdout: h["serviceprops"]},
		sshpoll.CmdJournal: {Stdout: h["journal"]}, sshpoll.CmdJournalCatchup: {Stdout: h["journal"]},
		sshpoll.CmdTest: {},
	}
}

// syncBuffer is a log destination tests read while the poller writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newSSHEnv(t *testing.T, secret bool) (*testEnv, *syncBuffer) {
	t.Helper()
	e := newEnvWith(t, func(c *Config) {
		// The test SSH server listens on 127.0.0.1.
		c.Notify.AllowLoopback = true
		if secret {
			c.SecretKey = bytes.Repeat([]byte{42}, 32)
		}
	})
	logs := &syncBuffer{}
	e.server.Log = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.setup()
	return e, logs
}

func TestSSHHostsOff(t *testing.T) {
	e, _ := newSSHEnv(t, false)
	for _, r := range []resp{
		e.do("GET", "/api/ssh-hosts", nil),
		e.do("GET", "/api/ssh-hosts/1", nil),
		e.do("POST", "/api/ssh-hosts", map[string]any{"address": "192.0.2.1", "username": "u", "generate_key": true}),
		e.do("POST", "/api/ssh-hosts/1/test", nil),
	} {
		if r.status != http.StatusConflict || !strings.Contains(string(r.body), "CRONCROW_SECRET_KEY") {
			t.Fatalf("%d %s", r.status, r.body)
		}
	}
	// The server runs without them.
	e.server.RunSSH(t.Context())
}

func TestSSHHostsValidation(t *testing.T) {
	e, _ := newSSHEnv(t, true)
	key, _ := sshpoll.GenerateKey()
	for _, body := range []map[string]any{
		{"username": "u", "generate_key": true},
		{"address": "192.0.2.1", "generate_key": true},
		{"address": "192.0.2.1", "username": "u"},
		{"address": "169.254.169.254", "username": "u", "generate_key": true},
		{"address": "fe80::1", "username": "u", "generate_key": true},
		{"address": "-oProxyCommand=x", "username": "u", "generate_key": true},
		{"address": "host name", "username": "u", "generate_key": true},
		{"address": "192.0.2.1", "username": "-x", "generate_key": true},
		{"address": "192.0.2.1", "username": "a b", "generate_key": true},
		{"address": "192.0.2.1", "username": "u", "port": 0, "generate_key": true},
		{"address": "192.0.2.1", "username": "u", "port": 70000, "generate_key": true},
		{"address": "192.0.2.1", "username": "u", "interval_seconds": 10, "generate_key": true},
		{"address": "192.0.2.1", "username": "u", "interval_seconds": 7200, "generate_key": true},
		{"address": "192.0.2.1", "username": "u", "private_key": "nope"},
		{"address": "192.0.2.1", "username": "u", "private_key": string(key.PEM), "generate_key": true},
	} {
		if r := e.do("POST", "/api/ssh-hosts", body); r.status != http.StatusBadRequest {
			t.Errorf("%v: %d %s", body, r.status, r.body)
		}
	}
	// Bounded.
	for i := range sshpoll.MaxHosts {
		if _, err := e.server.Store.CreateSSHHost(t.Context(), &store.SSHHost{Address: fmt.Sprintf("10.0.%d.%d", i/250, i%250+1), Port: 22,
			Username: "u", PrivateKey: []byte{1}, IntervalSeconds: 300}); err != nil {
			t.Fatal(err)
		}
	}
	expect(t, e.do("POST", "/api/ssh-hosts", map[string]any{"address": "192.0.2.1", "username": "u", "generate_key": true}), http.StatusConflict)
}

// TestSSHHosts adds a host polled over SSH, confirms its host key, polls it,
// and checks that its key never comes out.
func TestSSHHosts(t *testing.T) {
	e, logs := newSSHEnv(t, true)
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer", "password": "long enough pw"}), 201)
	viewer := e.as("v@example.com", "long enough pw")

	// A generated key: only its public half is shown.
	r := e.do("POST", "/api/ssh-hosts", map[string]any{"address": "nas.example.com", "username": "croncrow", "generate_key": true})
	expect(t, r, http.StatusCreated)
	var gen sshHostDTO
	r.json(t, &gen)
	if gen.KeyType != "ssh-ed25519" || !strings.HasPrefix(gen.PublicKey, "ssh-ed25519 ") || !strings.HasPrefix(gen.KeyFingerprint, "SHA256:") ||
		gen.Port != 22 || gen.IntervalSeconds != 300 || gen.Status != "new" || gen.Hostname != "nas.example.com" {
		t.Fatalf("generated = %+v", gen)
	}

	// A pasted key, for the test server.
	key, _ := sshpoll.GenerateKey()
	signer, _ := sshpoll.Signer(key.PEM)
	srv := sshtest.New(t, signer.PublicKey(), sshReplies(time.Now()))
	r = e.do("POST", "/api/ssh-hosts", map[string]any{"address": srv.Addr, "port": srv.Port, "username": "croncrow", "private_key": string(key.PEM), "interval_seconds": 60})
	expect(t, r, http.StatusCreated)
	var h sshHostDTO
	r.json(t, &h)
	if h.KeyFingerprint != key.Fingerprint || h.PublicKey != key.PublicKey {
		t.Fatalf("pasted = %+v", h)
	}
	id := itoa(h.ID)

	// The first connection records the host key; nothing runs.
	var test struct {
		OK    bool       `json:"ok"`
		Error string     `json:"error"`
		Host  sshHostDTO `json:"host"`
	}
	expect(t, viewer.do("POST", "/api/ssh-hosts/"+id+"/test", nil), http.StatusForbidden)
	r = e.do("POST", "/api/ssh-hosts/"+id+"/test", nil)
	expect(t, r, http.StatusOK)
	r.json(t, &test)
	if test.OK || test.Host.Status != "host_key_pending" || test.Host.PendingHostKey != srv.HostKeyFingerprint() || len(srv.Commands()) != 0 {
		t.Fatalf("first test = %+v, commands %v", test, srv.Commands())
	}

	// Confirming: only the key the host presented.
	expect(t, viewer.do("POST", "/api/ssh-hosts/"+id+"/confirm-host-key", map[string]string{"fingerprint": test.Host.PendingHostKey}), http.StatusForbidden)
	expect(t, e.do("POST", "/api/ssh-hosts/"+id+"/confirm-host-key", map[string]string{"fingerprint": "SHA256:not-it"}), http.StatusConflict)
	expect(t, e.do("POST", "/api/ssh-hosts/"+id+"/confirm-host-key", map[string]string{}), http.StatusBadRequest)
	r = e.do("POST", "/api/ssh-hosts/"+id+"/confirm-host-key", map[string]string{"fingerprint": test.Host.PendingHostKey})
	expect(t, r, http.StatusOK)
	r.json(t, &h)
	if h.HostKey != srv.HostKeyFingerprint() || h.Status != "waiting" {
		t.Fatalf("confirmed = %+v", h)
	}
	r = e.do("POST", "/api/ssh-hosts/"+id+"/test", nil)
	r.json(t, &test)
	if !test.OK || len(srv.Commands()) != 1 || srv.Commands()[0] != "true" {
		t.Fatalf("test = %+v, commands %v", test, srv.Commands())
	}

	// Polling: the host shows up like an agent's, jobs and runs included.
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		e.server.RunSSH(ctx)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	var host hostDTO
	deadline := time.Now().Add(20 * time.Second)
	for {
		e.do("GET", "/api/hosts/"+id, nil).json(t, &host)
		if host.Status == "online" || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !host.SSH || host.Hostname != "web-2" || host.Timezone != "Europe/Paris" || host.JobCount != 6 || host.FailingCount != 1 ||
		host.Status != "online" || host.AllowRunNow || host.AgentOutdated {
		t.Fatalf("host = %+v", host)
	}
	e.do("GET", "/api/ssh-hosts/"+id, nil).json(t, &h)
	if h.Status != "ok" || h.LastSuccessAt == nil || h.LastDurationMs == nil {
		t.Fatalf("after the poll = %+v", h)
	}
	for _, j := range host.Jobs {
		if j.Runnable {
			t.Fatalf("job of an SSH host runnable: %+v", j)
		}
	}

	// Viewers see SSH hosts, never a private key.
	r = viewer.do("GET", "/api/ssh-hosts", nil)
	expect(t, r, http.StatusOK)
	var list paged[sshHostDTO]
	r.json(t, &list)
	if list.Total != 2 {
		t.Fatalf("list = %+v", list)
	}
	expect(t, viewer.do("GET", "/api/ssh-hosts/"+id, nil), http.StatusOK)
	expect(t, viewer.do("PATCH", "/api/ssh-hosts/"+id, map[string]any{"interval_seconds": 120}), http.StatusForbidden)
	expect(t, viewer.do("DELETE", "/api/ssh-hosts/"+id, nil), http.StatusForbidden)

	// Changes.
	expect(t, e.do("PATCH", "/api/ssh-hosts/"+id, map[string]any{"private_key": "garbage"}), http.StatusBadRequest)
	r = e.do("PATCH", "/api/ssh-hosts/"+id, map[string]any{"interval_seconds": 120})
	expect(t, r, http.StatusOK)
	r.json(t, &h)
	if h.IntervalSeconds != 120 || h.HostKey == "" || h.KeyFingerprint != key.Fingerprint {
		t.Fatalf("patched = %+v", h)
	}

	// The host key changes: polling stops, an alert says why.
	srv.RotateHostKey(t)
	r = e.do("POST", "/api/ssh-hosts/"+id+"/test", nil)
	r.json(t, &test)
	if test.OK || test.Host.Status != "host_key_changed" || test.Host.PendingHostKey != srv.HostKeyFingerprint() || !strings.Contains(test.Error, "host key changed") {
		t.Fatalf("changed = %+v", test)
	}
	if r := e.do("GET", "/api/alerts", nil); !strings.Contains(string(r.body), "SSH host key changed") {
		t.Fatalf("alerts = %s", r.body)
	}
	if e.do("GET", "/api/hosts/"+id, nil).json(t, &host); host.Status != "offline" {
		t.Fatalf("host after the change = %+v", host)
	}

	// The audit log names every change, never a key.
	r = e.do("GET", "/api/audit?per_page=200", nil)
	for _, action := range []string{"ssh_host.create", "ssh_host.test", "ssh_host.confirm_host_key", "ssh_host.update"} {
		if !strings.Contains(string(r.body), action) {
			t.Errorf("audit log without %s", action)
		}
	}
	if !strings.Contains(string(r.body), "key: generated ssh-ed25519 SHA256:") {
		t.Errorf("audit log does not name the key: %s", r.body)
	}

	// Nothing ever shows the private key, not even the configuration.
	for _, out := range []string{
		string(e.do("GET", "/api/ssh-hosts", nil).body),
		string(r.body),
		string(e.do("GET", "/api/config/export", nil).body),
		string(e.do("GET", "/api/hosts", nil).body),
		logs.String(),
	} {
		if strings.Contains(out, "PRIVATE KEY") || strings.Contains(out, "private_key") || strings.Contains(out, string(key.PEM[40:80])) {
			t.Fatalf("private key material in %s", out)
		}
	}
	if export := string(e.do("GET", "/api/config/export", nil).body); strings.Contains(export, "ssh-ed25519") {
		t.Fatalf("export = %s", export)
	}

	// Deleting.
	expect(t, e.do("DELETE", "/api/ssh-hosts/"+id, nil), http.StatusNoContent)
	expect(t, e.do("GET", "/api/ssh-hosts/"+id, nil), http.StatusNotFound)
	expect(t, e.do("GET", "/api/hosts/"+id, nil), http.StatusNotFound)
	expect(t, e.do("DELETE", "/api/ssh-hosts/"+id, nil), http.StatusNotFound)
}

func TestSecretKeyConfig(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "CRONCROW_SECRET_KEY" {
				return v
			}
			return ""
		}
	}
	c, err := ConfigFromEnv(env("KioqKioqKioqKioqKioqKioqKioqKioqKioqKioqKio="))
	if err != nil || len(c.SecretKey) != 32 {
		t.Fatalf("base64 key: %v", err)
	}
	if c, err = ConfigFromEnv(env("")); err != nil || c.SecretKey != nil {
		t.Fatalf("no key: %v", err)
	}
	if _, err := ConfigFromEnv(env("too short")); err == nil || !strings.Contains(err.Error(), "openssl rand -base64 32") {
		t.Fatalf("bad key: %v", err)
	}
}
