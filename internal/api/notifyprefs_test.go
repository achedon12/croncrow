package api

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/monitor"
	"github.com/achedon12/croncrow/internal/store"
)

func TestNotifyPrefsAPI(t *testing.T) {
	e := newEnv(t)
	e.setup()
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer", "password": "long enough pw"}), 201)
	v := e.as("v@example.com", "long enough pw")

	var p notifyPrefsDTO
	v.do("GET", "/api/account/notifications", nil).json(t, &p)
	if p.Set || p.Email || len(p.Severities) != 3 || !p.QuietCritical || p.Address != "v@example.com" || p.SMTPConfigured {
		t.Fatalf("defaults = %+v", p)
	}
	for _, bad := range []map[string]any{
		{"severities": []string{"fatal"}},
		{"tags": []string{"Not A Tag!"}},
		{"quiet_start": "22:00"},
		{"quiet_start": "25:00", "quiet_end": "07:00"},
		{"quiet_start": "22:00", "quiet_end": "07:00", "quiet_timezone": "Mars/Base"},
	} {
		expect(t, v.do("PUT", "/api/account/notifications", bad), 400)
	}
	// No SMTP configured: no personal email.
	expect(t, v.do("PUT", "/api/account/notifications", map[string]any{"email": true, "severities": []string{"critical"}}), 409)

	r := v.do("PUT", "/api/account/notifications", map[string]any{"severities": []string{"critical", "critical"}, "tags": []string{"db"},
		"quiet_start": "22:00", "quiet_end": "07:00", "quiet_timezone": "Europe/Paris", "quiet_critical": false})
	expect(t, r, 200)
	r.json(t, &p)
	if !p.Set || len(p.Severities) != 1 || p.Tags[0] != "db" || p.QuietTimezone != "Europe/Paris" || p.QuietCritical {
		t.Fatalf("saved = %+v", p)
	}
	// Each account sees and changes only its own.
	var mine notifyPrefsDTO
	e.do("GET", "/api/account/notifications", nil).json(t, &mine)
	if mine.Set {
		t.Fatalf("the admin got the viewer's preferences: %+v", mine)
	}
}

// smtpSink is a minimal SMTP server that keeps the messages it gets.
func smtpSink(t *testing.T) (addr string, mails chan string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	mails = make(chan string, 10)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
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
					switch cmd := strings.ToUpper(strings.TrimSpace(line)); {
					case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"), strings.HasPrefix(cmd, "MAIL"):
						write("250 ok")
					case strings.HasPrefix(cmd, "RCPT"):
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
						mails <- data.String()
						return
					default:
						write("500 what")
					}
				}
			}()
		}
	}()
	return ln.Addr().String(), mails
}

var verifyLink = regexp.MustCompile(`/verify-email/([A-Za-z0-9_-]{32})`)

func TestPersonalEmailNeedsConfirmation(t *testing.T) {
	addr, mails := smtpSink(t)
	e := newEnvWith(t, func(c *Config) {
		c.SMTP.Host, c.SMTP.From, c.SMTP.TLS = "127.0.0.1", "croncrow@example.com", "none"
	})
	e.server.Monitor.Sender.SMTP = e.server.Config.SMTP
	e.server.Monitor.Sender.Dial = func(ctx context.Context, _ string) (net.Conn, error) { return net.Dial("tcp", addr) }
	e.setup()
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer", "password": "long enough pw"}), 201)
	v := e.as("v@example.com", "long enough pw")

	// Turning personal email on is not enough: the address is not
	// confirmed, so nothing is sent to it.
	var p notifyPrefsDTO
	r := v.do("PUT", "/api/account/notifications", map[string]any{"email": true, "severities": []string{"critical"}})
	expect(t, r, 200)
	r.json(t, &p)
	if !p.Email || p.Verified {
		t.Fatalf("prefs = %+v", p)
	}
	prefs, _ := e.server.Store.AllNotifyPrefs(t.Context())
	if len(prefs) != 1 || prefs[0].SendsEmail() {
		t.Fatalf("an unconfirmed address would be mailed: %+v", prefs)
	}

	// No public URL: the link would lead nowhere.
	expect(t, v.do("POST", "/api/account/notifications/verify", nil), 409)
	_ = e.server.Store.SetSetting(t.Context(), monitor.KeyPublicURL, "https://cron.example.com")

	expect(t, v.do("POST", "/api/account/notifications/verify", nil), 202)
	mail := <-mails
	if !strings.Contains(mail, "RCPT TO:<v@example.com>") {
		t.Fatalf("mail = %s", mail)
	}
	m := verifyLink.FindStringSubmatch(mail)
	if m == nil {
		t.Fatalf("no link in %s", mail)
	}
	token := m[1]
	// The token is not kept in clear.
	var n int
	_ = e.server.Store.DB.QueryRow(`SELECT COUNT(*) FROM email_verifications WHERE token_hash = ?`, token).Scan(&n)
	if n != 0 {
		t.Fatal("token stored in clear")
	}

	// Opening the link changes nothing; the button confirms, once.
	page := e.fresh().do("GET", "/verify-email/"+token, nil)
	expect(t, page, 200)
	if prefs, _ = e.server.Store.AllNotifyPrefs(t.Context()); prefs[0].Verified {
		t.Fatal("a GET confirmed the address")
	}
	expect(t, e.fresh().do("POST", "/verify-email/"+token, nil, "Origin", "https://evil.example.com"), 403)
	expect(t, e.fresh().do("POST", "/verify-email/"+token, nil, "Origin", e.srv.URL), 200)
	expect(t, e.fresh().do("POST", "/verify-email/"+token, nil, "Origin", e.srv.URL), 404)
	v.do("GET", "/api/account/notifications", nil).json(t, &p)
	if !p.Verified {
		t.Fatalf("not confirmed: %+v", p)
	}
	if prefs, _ = e.server.Store.AllNotifyPrefs(t.Context()); !prefs[0].SendsEmail() {
		t.Fatal("confirmed address not used")
	}
	expect(t, v.do("POST", "/api/account/notifications/verify", nil), 409) // already confirmed

	// A new account email turns personal email off until it is confirmed.
	expect(t, v.do("PUT", "/api/account", map[string]any{"current_password": "long enough pw", "email": "elsewhere@example.net"}), 204)
	v.do("GET", "/api/account/notifications", nil).json(t, &p)
	if p.Email || p.Verified || p.Address != "elsewhere@example.net" {
		t.Fatalf("after the email change: %+v", p)
	}
	// A password change alone keeps it.
	expect(t, v.do("PUT", "/api/account/notifications", map[string]any{"email": true, "severities": []string{"critical"}}), 200)
	expect(t, v.do("POST", "/api/account/notifications/verify", nil), 202)
	m = verifyLink.FindStringSubmatch(<-mails)
	expect(t, e.fresh().do("POST", "/verify-email/"+m[1], nil, "Origin", e.srv.URL), 200)
	expect(t, v.do("PUT", "/api/account", map[string]any{"current_password": "long enough pw", "new_password": "another long pw"}), 204)
	v = e.as("elsewhere@example.net", "another long pw")
	v.do("GET", "/api/account/notifications", nil).json(t, &p)
	if !p.Email || !p.Verified {
		t.Fatalf("after a password change: %+v", p)
	}

	// A link sent before an email change is useless after it.
	expect(t, v.do("PUT", "/api/account", map[string]any{"current_password": "another long pw", "email": "third@example.org"}), 204)
	expect(t, v.do("POST", "/api/account/notifications/verify", nil), 202)
	m = verifyLink.FindStringSubmatch(<-mails)
	expect(t, v.do("PUT", "/api/account", map[string]any{"current_password": "another long pw", "email": "fourth@example.org"}), 204)
	expect(t, e.fresh().do("POST", "/verify-email/"+m[1], nil, "Origin", e.srv.URL), 404)

	// At most three links an hour, email changes or not.
	v = e.as("fourth@example.org", "another long pw")
	expect(t, v.do("POST", "/api/account/notifications/verify", nil), 429)
}

func TestEmailChangesDoNotResetTheLimits(t *testing.T) {
	addr, mails := smtpSink(t)
	e := newEnvWith(t, func(c *Config) {
		c.SMTP.Host, c.SMTP.From, c.SMTP.TLS = "127.0.0.1", "croncrow@example.com", "none"
	})
	e.server.Monitor.Sender.SMTP = e.server.Config.SMTP
	e.server.Monitor.Sender.Dial = func(ctx context.Context, _ string) (net.Conn, error) { return net.Dial("tcp", addr) }
	e.setup()
	_ = e.server.Store.SetSetting(t.Context(), monitor.KeyPublicURL, "https://cron.example.com")
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer", "password": "long enough pw"}), 201)
	v := e.as("v@example.com", "long enough pw")

	// Alternating email changes and links: the links already sent still
	// count, and the old ones stop working.
	sent := 0
	var links []string
	for i := range 5 {
		r := v.do("POST", "/api/account/notifications/verify", nil)
		if r.status == 202 {
			sent++
			links = append(links, verifyLink.FindStringSubmatch(<-mails)[1])
		} else {
			expect(t, r, 429)
		}
		expect(t, v.do("PUT", "/api/account", map[string]any{"current_password": "long enough pw", "email": fmt.Sprintf("target%d@example.net", i)}), 204)
	}
	if sent != store.MaxEmailVerificationsPerHour {
		t.Fatalf("%d links sent in an hour across email changes", sent)
	}
	for _, l := range links {
		expect(t, e.fresh().do("POST", "/verify-email/"+l, nil, "Origin", e.srv.URL), 404)
	}
	// Five email changes a day.
	expect(t, v.do("PUT", "/api/account", map[string]any{"current_password": "long enough pw", "email": "sixth@example.net"}), 429)
	expect(t, v.do("PUT", "/api/account", map[string]any{"current_password": "long enough pw", "new_password": "another long pw"}), 204)
}

func TestVerificationLimitsPerAddressAndDay(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ctx := t.Context()
	st := e.server.Store
	a, _ := st.CreateUser(ctx, "a@example.com", "h", store.RoleViewer)
	b, _ := st.CreateUser(ctx, "b@example.com", "h", store.RoleViewer)
	now := time.Now()
	// Three links a day to one address, whichever account asks.
	for i := range 3 {
		if err := st.CreateEmailVerification(ctx, fmt.Sprint("x", i), []int64{a.ID, b.ID, a.ID}[i], "Victim@example.com", now.Add(time.Duration(i-10)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.CreateEmailVerification(ctx, "x3", b.ID, "victim@example.com", now); !errors.Is(err, store.ErrTooMany) {
		t.Fatalf("fourth link to the address: %v", err)
	}
	// Ten a day per account (b already had one), spread over hours.
	for i := range 9 {
		if err := st.CreateEmailVerification(ctx, fmt.Sprint("y", i), b.ID, fmt.Sprintf("b%d@example.com", i), now.Add(time.Duration(i-20)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.CreateEmailVerification(ctx, "y9", b.ID, "b9@example.com", now); !errors.Is(err, store.ErrTooMany) {
		t.Fatalf("eleventh link of the day: %v", err)
	}
}

func TestEmailVerificationExpires(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ctx := t.Context()
	u, _ := e.server.Store.UserByEmail(ctx, "admin@example.com")
	now := time.Now().UTC()
	if err := e.server.Store.CreateEmailVerification(ctx, auth.HashToken("old"), u.ID, u.Email, now.Add(-25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.server.Store.ConfirmEmailVerification(ctx, auth.HashToken("old"), now); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired link: %v", err)
	}
	if err := e.server.Store.CreateEmailVerification(ctx, auth.HashToken("new"), u.ID, u.Email, now); err != nil {
		t.Fatal(err)
	}
	if id, _, err := e.server.Store.ConfirmEmailVerification(ctx, auth.HashToken("new"), now); err != nil || id != u.ID {
		t.Fatalf("fresh link: %d %v", id, err)
	}
	if _, _, err := e.server.Store.ConfirmEmailVerification(ctx, auth.HashToken("new"), now); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second use: %v", err)
	}
	// Bad tokens never reach the store.
	expect(t, e.fresh().do("GET", "/verify-email/short", nil), 404)
}

func TestNotifyPrefsWithSMTP(t *testing.T) {
	e := newEnvWith(t, func(c *Config) {
		c.SMTP.Host, c.SMTP.Port, c.SMTP.From = "smtp.example.com", 25, "croncrow@example.com"
	})
	e.setup()
	expect(t, e.do("PUT", "/api/account/notifications", map[string]any{"email": true, "severities": []string{"critical", "warning"}}), 200)
	var p notifyPrefsDTO
	e.do("GET", "/api/account/notifications", nil).json(t, &p)
	if !p.Email || !p.SMTPConfigured || p.Verified {
		t.Fatalf("prefs = %+v", p)
	}
}
