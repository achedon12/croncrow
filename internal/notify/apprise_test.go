package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/store"
)

func TestValidateApprise(t *testing.T) {
	ch := func(cfg map[string]string) store.Channel {
		return store.Channel{Name: "a", Type: TypeApprise, Config: cfg}
	}
	ok := []store.Channel{
		ch(map[string]string{"url": "https://apprise.example.com", "config_key": "croncrow_alerts-1"}),
		ch(map[string]string{"url": "http://apprise.lan:8000/", "config_key": "ops", "tag": "devops, admins", "format": "markdown", "token": "s3cr3t"}),
		ch(map[string]string{"url": "https://proxy.example.com/apprise", "urls": "mailto://user:pass@example.com\ntgram://123:abc/456, json://hooks.example.com/x",
			"username": "croncrow", "password": "pw with spaces"}),
	}
	for _, c := range ok {
		if err := Validate(&c); err != nil {
			t.Errorf("%v: %v", c.Config, err)
		}
	}
	many := strings.Repeat("json://example.com/x\n", MaxAppriseURLs+1)
	bad := map[string]map[string]string{
		"no mode":          {"url": "https://apprise.example.com"},
		"both modes":       {"url": "https://apprise.example.com", "config_key": "ops", "urls": "json://example.com"},
		"key with a slash": {"url": "https://apprise.example.com", "config_key": "ops/../x"},
		"key with a dot":   {"url": "https://apprise.example.com", "config_key": "ops.x"},
		"long key":         {"url": "https://apprise.example.com", "config_key": strings.Repeat("k", 65)},
		"not a url":        {"url": "https://apprise.example.com", "urls": "just text"},
		"long url":         {"url": "https://apprise.example.com", "urls": "json://" + strings.Repeat("a", MaxAppriseURLLength)},
		"too many urls":    {"url": "https://apprise.example.com", "urls": many},
		"tag on urls":      {"url": "https://apprise.example.com", "urls": "json://example.com", "tag": "ops"},
		"bad tag":          {"url": "https://apprise.example.com", "config_key": "ops", "tag": "a;b"},
		"bad format":       {"url": "https://apprise.example.com", "config_key": "ops", "format": "html"},
		"token and basic":  {"url": "https://apprise.example.com", "config_key": "ops", "token": "t", "username": "u", "password": "p"},
		"username alone":   {"url": "https://apprise.example.com", "config_key": "ops", "username": "u"},
		"colon in user":    {"url": "https://apprise.example.com", "config_key": "ops", "username": "u:x", "password": "p"},
		"userinfo":         {"url": "https://u:p@apprise.example.com", "config_key": "ops"},
		"query":            {"url": "https://apprise.example.com/?x=1", "config_key": "ops"},
		"ftp":              {"url": "ftp://apprise.example.com", "config_key": "ops"},
	}
	for name, cfg := range bad {
		c := ch(cfg)
		if err := Validate(&c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The error about a service URL never repeats it.
	c := ch(map[string]string{"url": "https://apprise.example.com", "urls": "json://ok.example.com secret-password-here"})
	if err := Validate(&c); err == nil || strings.Contains(err.Error(), "secret-password") {
		t.Fatalf("err = %v", err)
	}
}

func TestAppriseType(t *testing.T) {
	cases := map[string]Message{
		"failure": {Type: store.AlertFailure},
		"success": {Type: store.AlertRecovered},
		"warning": {Type: store.AlertDuration},
		"info":    {Type: "test"},
	}
	for want, m := range cases {
		if got := AppriseType(m); got != want {
			t.Errorf("%s: %s, want %s", m.Type, got, want)
		}
	}
	for _, typ := range []string{store.AlertMissed, store.AlertOffline, store.AlertChain} {
		if AppriseType(Message{Type: typ}) != "failure" {
			t.Errorf("%s is not a failure", typ)
		}
	}
	for _, typ := range []string{store.AlertDurationAnomaly, store.AlertFreeze, store.AlertDiskSpace, store.AlertSLO} {
		if AppriseType(Message{Type: typ}) != "warning" {
			t.Errorf("%s is not a warning", typ)
		}
	}
	if AppriseType(Message{Type: store.AlertSLO, Resolve: true}) != "success" || AppriseType(Message{Type: store.AlertDiskSpace, Resolve: true}) != "success" {
		t.Error("a recovered objective or disk is not a success")
	}
	for _, typ := range []string{store.AlertScheduleChanged, EventDigest} {
		if AppriseType(Message{Type: typ}) != "info" {
			t.Errorf("%s is not info", typ)
		}
	}
}

func TestAppriseDelivery(t *testing.T) {
	type call struct {
		path, auth string
		body       map[string]string
	}
	var got []call
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("request %s %s", r.Method, r.Header.Get("Content-Type"))
		}
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		got = append(got, call{r.URL.EscapedPath(), r.Header.Get("Authorization"), b})
		w.WriteHeader(status)
		_, _ = w.Write([]byte("mailto://user:leaked@example.com failed"))
	}))
	defer srv.Close()
	s := NewSender(Policy{AllowLoopback: true})
	ctx := context.Background()

	// Stateful: the key in the path, the tag in the body, a bearer token.
	stateful := &store.Channel{Type: TypeApprise, Config: map[string]string{"url": srv.URL + "/", "config_key": "ops_alerts", "tag": "devops", "token": "tok"}}
	if err := s.Send(ctx, stateful, msg); err != nil {
		t.Fatal(err)
	}
	c := got[0]
	if c.path != "/notify/ops_alerts" || c.auth != "Bearer tok" || c.body["tag"] != "devops" || c.body["urls"] != "" {
		t.Fatalf("stateful = %+v", c)
	}
	if c.body["title"] != "backup failed on db-1" || c.body["type"] != "failure" || c.body["format"] != "text" ||
		c.body["body"] != "Exit code 2\nhttps://cron.example.com/jobs/4" {
		t.Fatalf("body = %v", c.body)
	}

	// Stateless: the URLs in the body, basic authentication, Markdown.
	stateless := &store.Channel{Type: TypeApprise, Config: map[string]string{"url": srv.URL + "/apprise", "urls": "json://a.example.com\nmailto://u:p@example.com",
		"username": "cc", "password": "pw", "format": "markdown"}}
	rec := msg
	rec.Type = store.AlertRecovered
	if err := s.Send(ctx, stateless, rec); err != nil {
		t.Fatal(err)
	}
	c = got[1]
	if c.path != "/apprise/notify/" || !strings.HasPrefix(c.auth, "Basic ") || c.body["urls"] != "json://a.example.com,mailto://u:p@example.com" ||
		c.body["type"] != "success" || c.body["format"] != "markdown" || c.body["tag"] != "" {
		t.Fatalf("stateless = %+v", c)
	}

	// 424: some services failed. 204: nothing to notify. Neither counts,
	// and the response (which can name the services) is not echoed.
	for code, want := range map[int]string{
		http.StatusFailedDependency:    "could not notify one or more services",
		http.StatusNoContent:           "no service to notify",
		http.StatusUnauthorized:        "HTTP 401",
		http.StatusInternalServerError: "HTTP 500",
	} {
		status = code
		err := s.Send(ctx, stateless, msg)
		var de *DeliveryError
		if !errors.As(err, &de) || !strings.Contains(de.Public, want) || strings.Contains(de.Public, "leaked") || strings.Contains(de.Public, "u:p") {
			t.Errorf("%d: %v", code, err)
		}
	}
}

func TestAppriseKeyIsEscaped(t *testing.T) {
	// Validate refuses such keys; the target escapes them anyway.
	if got := AppriseTarget(map[string]string{"url": "https://a.example.com", "config_key": "../x?y"}); got != "https://a.example.com/notify/..%2Fx%3Fy" {
		t.Fatalf("target = %s", got)
	}
}

func TestApprisePrivateAddresses(t *testing.T) {
	ctx := context.Background()
	c := &store.Channel{Type: TypeApprise, Config: map[string]string{"url": "http://10.0.0.5:8000", "config_key": "ops"}}
	// Refused when CRONCROW_NOTIFY_BLOCK_PRIVATE is on, like the other
	// self-hosted channels.
	err := NewSender(Policy{BlockPrivate: true}).Send(ctx, c, msg)
	if !errors.Is(err, ErrBlockedAddress) || err.Error() != "delivery failed (destination address not allowed)" {
		t.Fatalf("private: %v", err)
	}
	// Metadata and loopback addresses always.
	for _, u := range []string{"http://169.254.169.254", "http://127.0.0.1:8000"} {
		c.Config["url"] = u
		if err := NewSender(Policy{}).Send(ctx, c, msg); !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("%s: %v", u, err)
		}
	}
}
