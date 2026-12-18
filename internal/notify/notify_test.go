package notify

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

var msg = Message{Type: store.AlertFailure, Title: "backup failed on db-1", Text: "Exit code 2", Hostname: "db-1", Job: "backup.sh", URL: "https://cron.example.com/jobs/4", Time: time.Unix(1797588000, 0)}

func TestValidate(t *testing.T) {
	ok := []store.Channel{
		{Name: "mail", Type: TypeEmail, Config: map[string]string{"to": "a@example.com, b@example.com"}, Events: []string{"failure", "host_offline"}},
		{Name: "hook", Type: TypeWebhook, Config: map[string]string{"url": "https://hooks.example.com/x", "secret": "s"}},
		{Name: "d", Type: TypeDiscord, Config: map[string]string{"url": "https://discord.com/api/webhooks/1/abc"}},
		{Name: "n", Type: TypeNtfy, Config: map[string]string{"url": "https://ntfy.sh", "topic": "ops"}},
		{Name: "n2", Type: TypeNtfy, Config: map[string]string{"url": "https://ntfy.sh/ops"}},
	}
	for _, c := range ok {
		if err := Validate(&c); err != nil {
			t.Errorf("%s: %v", c.Name, err)
		}
	}
	bad := []store.Channel{
		{Name: "", Type: TypeEmail, Config: map[string]string{"to": "a@example.com"}},
		{Name: "x", Type: TypeEmail, Config: map[string]string{"to": ""}},
		{Name: "x", Type: TypeEmail, Config: map[string]string{"to": "a@example.com\r\nBcc: z@x"}},
		{Name: "x", Type: TypeWebhook, Config: map[string]string{"url": "ftp://x"}},
		{Name: "x", Type: TypeNtfy, Config: map[string]string{"url": "https://ntfy.sh"}},
		{Name: "x", Type: "sms", Config: map[string]string{}},
		{Name: "x", Type: TypeSlack, Config: map[string]string{"url": "https://x"}, Events: []string{"reboot"}},
	}
	for _, c := range bad {
		if err := Validate(&c); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
}

func TestWebhookBodies(t *testing.T) {
	b, ct, _ := WebhookBody(TypeWebhook, msg)
	var generic map[string]any
	if err := json.Unmarshal(b, &generic); err != nil || ct != "application/json" || generic["event"] != "failure" || generic["host"] != "db-1" {
		t.Errorf("generic = %s", b)
	}
	b, _, _ = WebhookBody(TypeSlack, msg)
	if !strings.Contains(string(b), `"text":`) || !strings.Contains(string(b), "*backup failed on db-1*") {
		t.Errorf("slack = %s", b)
	}
	b, _, _ = WebhookBody(TypeDiscord, msg)
	if !strings.Contains(string(b), `"embeds"`) || !strings.Contains(string(b), `"color":14427686`) {
		t.Errorf("discord = %s", b)
	}
	b, ct, _ = WebhookBody(TypeNtfy, msg)
	if !strings.HasPrefix(ct, "text/plain") || !strings.Contains(string(b), "Exit code 2") {
		t.Errorf("ntfy = %s", b)
	}
}

func TestSendWebhooks(t *testing.T) {
	var mu sync.Mutex
	got := map[string]*http.Request{}
	bodies := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got[r.URL.Path] = r
		bodies[r.URL.Path] = string(b)
		mu.Unlock()
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	s := NewSender()
	ctx := context.Background()

	if err := s.Send(ctx, &store.Channel{Type: TypeWebhook, Config: map[string]string{"url": srv.URL + "/hook", "secret": "k"}}, msg); err != nil {
		t.Fatal(err)
	}
	if sig := got["/hook"].Header.Get("X-Croncrow-Signature"); sig != Signature("k", []byte(bodies["/hook"])) || !strings.HasPrefix(sig, "sha256=") {
		t.Errorf("signature = %q", sig)
	}
	if err := s.Send(ctx, &store.Channel{Type: TypeNtfy, Config: map[string]string{"url": srv.URL, "topic": "ops alerts", "token": "tk"}}, msg); err != nil {
		t.Fatal(err)
	}
	r := got["/ops alerts"]
	if r == nil || r.Header.Get("Title") != msg.Title || r.Header.Get("Priority") != "high" || r.Header.Get("Authorization") != "Bearer tk" || r.Header.Get("Click") != msg.URL {
		t.Fatalf("ntfy request = %+v", r)
	}
	if err := s.Send(ctx, &store.Channel{Type: TypeSlack, Config: map[string]string{"url": srv.URL + "/fail"}}, msg); err == nil {
		t.Error("5xx not reported")
	}
}

// fakeSMTP is a minimal SMTP server for one message.
func fakeSMTP(t *testing.T) (addr string, received chan string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	received = make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		ln.Close()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		write := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
		write("220 test ESMTP")
		var data strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			cmd := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
				write("250 test")
			case strings.HasPrefix(cmd, "MAIL"), strings.HasPrefix(cmd, "RCPT"):
				data.WriteString(strings.TrimSpace(line) + "\n")
				write("250 ok")
			case cmd == "DATA":
				write("354 go")
				for {
					l, err := r.ReadString('\n')
					if err != nil || l == ".\r\n" {
						break
					}
					data.WriteString(l)
				}
				write("250 queued")
			case cmd == "QUIT":
				write("221 bye")
				received <- data.String()
				return
			default:
				write("500 what")
			}
		}
	}()
	return ln.Addr().String(), received
}

func TestSendEmail(t *testing.T) {
	addr, received := fakeSMTP(t)
	host, port, _ := net.SplitHostPort(addr)
	s := NewSender()
	s.SMTP = SMTPConfig{Host: host, From: "croncrow@example.com", TLS: "none"}
	_, _ = port, host
	s.Dial = func(ctx context.Context, _ string) (net.Conn, error) { return net.Dial("tcp", addr) }
	ch := &store.Channel{Type: TypeEmail, Config: map[string]string{"to": "ops@example.com, oncall@example.com"}}
	if err := s.Send(context.Background(), ch, msg); err != nil {
		t.Fatal(err)
	}
	select {
	case d := <-received:
		for _, want := range []string{"RCPT TO:<ops@example.com>", "RCPT TO:<oncall@example.com>", "Subject: [Croncrow] backup failed on db-1", "Exit code 2", msg.URL} {
			if !strings.Contains(d, want) {
				t.Errorf("mail missing %q:\n%s", want, d)
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no mail received")
	}
	s.SMTP = SMTPConfig{}
	if err := s.Send(context.Background(), ch, msg); !errors.Is(err, ErrSMTPNotConfigured) {
		t.Fatalf("unconfigured smtp: %v", err)
	}
}

func TestNtfyURL(t *testing.T) {
	if u := NtfyURL("https://ntfy.sh/", "/ops/"); u != "https://ntfy.sh/ops" {
		t.Error(u)
	}
	if u := NtfyURL("https://ntfy.sh/ops", ""); u != "https://ntfy.sh/ops" {
		t.Error(u)
	}
}
