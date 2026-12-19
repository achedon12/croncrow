package notify

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/url"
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
		{Name: "tg", Type: TypeTelegram, Config: map[string]string{"token": "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11", "chat_id": "-1001234567890"}},
		{Name: "tg2", Type: TypeTelegram, Config: map[string]string{"token": "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11", "chat_id": "@ops_alerts"}},
		{Name: "g", Type: TypeGotify, Config: map[string]string{"url": "https://gotify.example.com", "token": "AbCdEf.123"}},
		{Name: "m", Type: TypeMatrix, Config: map[string]string{"url": "https://matrix.example.org", "token": "syt_abc_123", "room_id": "!AbCdEf:example.org"}},
		{Name: "p", Type: TypePushover, Config: map[string]string{"token": "azGDORePK8gMaC0QOYAMyEEuzJnyUi", "user_key": "uQiRzpo4DXghDmr9QzzfQu27cmVRsG"}},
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
		{Name: "x", Type: TypeTelegram, Config: map[string]string{"token": "nope", "chat_id": "1"}},
		{Name: "x", Type: TypeTelegram, Config: map[string]string{"token": "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11", "chat_id": "../x"}},
		{Name: "x", Type: TypeTelegram, Config: map[string]string{"token": "1/../../x:ABC-DEF1234ghIkl-zyx57W2v1u123ew11", "chat_id": "1"}},
		{Name: "x", Type: TypeGotify, Config: map[string]string{"url": "https://g.example.com", "token": ""}},
		{Name: "x", Type: TypeGotify, Config: map[string]string{"url": "file:///etc", "token": "a"}},
		{Name: "x", Type: TypeMatrix, Config: map[string]string{"url": "https://m.example.org", "token": "t", "room_id": "#alias:example.org"}},
		{Name: "x", Type: TypeMatrix, Config: map[string]string{"url": "https://m.example.org", "token": "t\nx", "room_id": "!a:example.org"}},
		{Name: "x", Type: TypePushover, Config: map[string]string{"token": "short", "user_key": "uQiRzpo4DXghDmr9QzzfQu27cmVRsG"}},
		{Name: "x", Type: TypePushover, Config: map[string]string{"token": "azGDORePK8gMaC0QOYAMyEEuzJnyUi"}},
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
	s := NewSender(Policy{AllowLoopback: true})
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
	s := NewSender(Policy{AllowLoopback: true})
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

func TestCheckIP(t *testing.T) {
	permissive := Policy{AllowLoopback: true}
	always := []string{"169.254.169.254", "fe80::1", "0.0.0.0", "::", "224.0.0.1", "ff02::1", "100.100.100.200", "fd00:ec2::254"}
	for _, a := range always {
		if permissive.CheckIP(net.ParseIP(a)) == nil {
			t.Errorf("%s allowed", a)
		}
	}
	def := Policy{}
	for _, a := range []string{"127.0.0.1", "::1", "127.1.2.3"} {
		if def.CheckIP(net.ParseIP(a)) == nil {
			t.Errorf("loopback %s allowed by default", a)
		}
		if permissive.CheckIP(net.ParseIP(a)) != nil {
			t.Errorf("loopback %s refused with AllowLoopback", a)
		}
	}
	private := []string{"10.1.2.3", "192.168.1.10", "172.16.0.1", "fd00::1", "100.64.0.1", "100.101.102.103"}
	for _, a := range private {
		if def.CheckIP(net.ParseIP(a)) != nil {
			t.Errorf("%s refused by default", a)
		}
		if (Policy{BlockPrivate: true}).CheckIP(net.ParseIP(a)) == nil {
			t.Errorf("%s allowed with BlockPrivate", a)
		}
	}
	if (Policy{BlockPrivate: true}).CheckIP(net.ParseIP("93.184.215.14")) != nil {
		t.Error("public address refused")
	}
}

func TestDeliveryLogsHideURLPath(t *testing.T) {
	var buf strings.Builder
	s := NewSender(Policy{})
	s.Log = slog.New(slog.NewTextHandler(&buf, nil))
	srvURL := "http://127.0.0.1:9/api/webhooks/123/SECRET-TOKEN?key=SECRET2"
	err := s.Send(context.Background(), &store.Channel{Type: TypeDiscord, Config: map[string]string{"url": srvURL}}, msg)
	if err == nil {
		t.Fatal("loopback must be refused by default")
	}
	if strings.Contains(buf.String(), "SECRET") || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("secret leaked: log=%q err=%q", buf.String(), err.Error())
	}
	if !strings.Contains(buf.String(), "http://127.0.0.1:9") {
		t.Errorf("log lacks target host: %s", buf.String())
	}
	var de *DeliveryError
	if !errors.As(err, &de) || strings.Contains(de.Detail.Error(), "SECRET") {
		t.Errorf("detail leaks URL: %v", de)
	}
}

func TestWebhookSSRFGuards(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("internal secret details"))
	}))
	defer srv.Close()

	// Loopback refused by default.
	err := NewSender(Policy{}).Send(ctx, &store.Channel{Type: TypeWebhook, Config: map[string]string{"url": srv.URL}}, msg)
	if !errors.Is(err, ErrBlockedAddress) || err.Error() != "delivery failed (destination address not allowed)" {
		t.Fatalf("blocked: %v", err)
	}
	// Link-local is always refused, before any connection.
	err = NewSender(Policy{AllowLoopback: true}).Send(ctx, &store.Channel{Type: TypeWebhook, Config: map[string]string{"url": "http://169.254.169.254/x"}}, msg)
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("metadata endpoint: %v", err)
	}
	// Redirects are not followed and count as failures.
	err = NewSender(Policy{AllowLoopback: true}).Send(ctx, &store.Channel{Type: TypeWebhook, Config: map[string]string{"url": srv.URL + "/redirect"}}, msg)
	if err == nil || err.Error() != "delivery failed (HTTP 302)" {
		t.Fatalf("redirect: %v", err)
	}
	// The remote body is never echoed.
	err = NewSender(Policy{AllowLoopback: true}).Send(ctx, &store.Channel{Type: TypeWebhook, Config: map[string]string{"url": srv.URL + "/x"}}, msg)
	if err == nil || strings.Contains(err.Error(), "secret") || err.Error() != "delivery failed (HTTP 418)" {
		t.Fatalf("error = %v", err)
	}
	// Connection errors stay generic.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	err = NewSender(Policy{AllowLoopback: true}).Send(ctx, &store.Channel{Type: TypeSlack, Config: map[string]string{"url": "http://" + addr}}, msg)
	if err == nil || err.Error() != "delivery failed (connection error)" {
		t.Fatalf("conn error = %v", err)
	}
}

func TestSendPushServices(t *testing.T) {
	var mu sync.Mutex
	got := map[string]*http.Request{}
	bodies := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		key := r.URL.Path
		if strings.HasPrefix(key, "/_matrix/") {
			key = "matrix"
		}
		got[key] = r
		bodies[key] = string(b)
	}))
	defer srv.Close()
	s := NewSender(Policy{AllowLoopback: true})
	s.TelegramAPI, s.PushoverAPI = srv.URL, srv.URL
	ctx := context.Background()
	send := func(typ string, cfg map[string]string) {
		t.Helper()
		c := &store.Channel{Name: typ, Type: typ, Config: cfg}
		if err := Validate(c); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		if err := s.Send(ctx, c, msg); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
	}

	tgToken := "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11"
	send(TypeTelegram, map[string]string{"token": tgToken, "chat_id": "-100123"})
	var tg map[string]any
	if r := got["/bot"+tgToken+"/sendMessage"]; r == nil || r.Method != http.MethodPost {
		t.Fatalf("telegram requests = %v", got)
	}
	_ = json.Unmarshal([]byte(bodies["/bot"+tgToken+"/sendMessage"]), &tg)
	if tg["chat_id"] != "-100123" || !strings.Contains(tg["text"].(string), msg.Title) || !strings.Contains(tg["text"].(string), msg.URL) {
		t.Errorf("telegram body = %v", tg)
	}

	send(TypeGotify, map[string]string{"url": srv.URL + "/", "token": "AppToken.1"})
	r := got["/message"]
	var gm map[string]any
	_ = json.Unmarshal([]byte(bodies["/message"]), &gm)
	if r == nil || r.Header.Get("X-Gotify-Key") != "AppToken.1" || gm["title"] != msg.Title || gm["priority"] != float64(8) {
		t.Errorf("gotify = %v %v", r, gm)
	}

	send(TypeMatrix, map[string]string{"url": srv.URL, "token": "syt_tok", "room_id": "!room:example.org"})
	r = got["matrix"]
	if r == nil || r.Method != http.MethodPut || r.Header.Get("Authorization") != "Bearer syt_tok" ||
		!strings.HasPrefix(r.URL.EscapedPath(), "/_matrix/client/v3/rooms/%21room:example.org/send/m.room.message/croncrow-") ||
		!strings.Contains(bodies["matrix"], `"msgtype":"m.text"`) {
		t.Errorf("matrix = %v %s", r, bodies["matrix"])
	}

	send(TypePushover, map[string]string{"token": "azGDORePK8gMaC0QOYAMyEEuzJnyUi", "user_key": "uQiRzpo4DXghDmr9QzzfQu27cmVRsG"})
	r = got["/1/messages.json"]
	form, _ := url.ParseQuery(bodies["/1/messages.json"])
	if r == nil || form.Get("user") != "uQiRzpo4DXghDmr9QzzfQu27cmVRsG" || form.Get("title") != msg.Title || form.Get("priority") != "1" || form.Get("url") != msg.URL {
		t.Errorf("pushover = %v", form)
	}
}

func TestPushServicesKeepTokensOutOfLogs(t *testing.T) {
	var buf strings.Builder
	s := NewSender(Policy{})
	s.Log = slog.New(slog.NewTextHandler(&buf, nil))
	s.TelegramAPI = "http://127.0.0.1:9"
	err := s.Send(context.Background(), &store.Channel{Type: TypeTelegram, Config: map[string]string{"token": "123456:SECRETSECRETSECRETSECRET", "chat_id": "1"}}, msg)
	if err == nil || strings.Contains(buf.String(), "SECRET") || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("log=%q err=%v", buf.String(), err)
	}
}

// A line break in a title or an address never adds a header, and the body
// is quoted-printable: a blank line in the text does not end the headers.
func TestEmailBodyHeaderInjection(t *testing.T) {
	m := Message{Title: "backup failed\r\nBcc: victim@example.net", Text: "line one\r\n\r\nBcc: other@example.net\nline three",
		Time: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)}
	raw := EmailBody("Croncrow <cron@example.com>\r\nReply-To: evil@example.net", []string{"ops@example.com\nCc: x@example.net"}, m)
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"Bcc", "Cc", "Reply-To"} {
		if v := msg.Header.Get(h); v != "" {
			t.Errorf("injected header %s: %q", h, v)
		}
	}
	if len(msg.Header) != 7 {
		t.Errorf("headers = %v", msg.Header)
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil || subject != "[Croncrow] backup failed  Bcc: victim@example.net" {
		t.Errorf("subject = %q %v", subject, err)
	}
	if got := msg.Header.Get("To"); got != "ops@example.com Cc: x@example.net" {
		t.Errorf("to = %q", got)
	}
	body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "line one\r\n\r\nBcc: other@example.net\r\nline three") {
		t.Errorf("body = %q", body)
	}
	if !strings.HasSuffix(string(body), "-- \r\nCroncrow\r\n") {
		t.Errorf("signature = %q", body)
	}
	for _, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 78 {
			t.Errorf("line longer than 78 characters: %q", line)
		}
	}
	if strings.Contains(strings.ReplaceAll(string(raw), "\r\n", ""), "\n") || strings.Contains(strings.ReplaceAll(string(raw), "\r\n", ""), "\r") {
		t.Error("bare CR or LF in the message")
	}
}

// Control characters never reach a header, and the body only keeps its
// line breaks and tabs.
func TestEmailBodyControlCharacters(t *testing.T) {
	m := Message{Title: "a\x00b\x1b[31mc\x7fd\u0085e", Text: "out\x1b[0m\tok\rend\x00\nnext",
		Time: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)}
	raw := EmailBody("a@example.com\x0b", []string{"b@example.com\x0c"}, m)
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil || subject != "[Croncrow] ab[31mcde" {
		t.Errorf("subject = %q %v", subject, err)
	}
	if msg.Header.Get("From") != "a@example.com" || msg.Header.Get("To") != "b@example.com" {
		t.Errorf("headers = %v", msg.Header)
	}
	body, _ := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if !strings.HasPrefix(string(body), "out [0m\tok end \r\nnext") {
		t.Errorf("body = %q", body)
	}
	for i := range 256 {
		c := byte(i)
		if h := emailHeaderBytes[c]; h == '\r' || h == '\n' {
			t.Errorf("header byte %#x becomes a line break", c)
		}
		if b := emailBodyBytes[c]; b == '\r' || (b < 0x20 && b != '\n' && b != '\t') {
			t.Errorf("body byte %#x kept as %#x", c, b)
		}
	}
}

func TestEmailBodyLongLines(t *testing.T) {
	m := Message{Title: "t", Text: strings.Repeat("é", 2000)}
	raw := EmailBody("a@example.com", []string{"b@example.com"}, m)
	for _, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 78 {
			t.Fatalf("line of %d characters", len(line))
		}
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if !strings.HasPrefix(string(body), strings.Repeat("é", 2000)) {
		t.Fatal("body changed")
	}
}
