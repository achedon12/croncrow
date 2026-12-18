package monitor

import (
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/store"
)

func TestPersonalRoutes(t *testing.T) {
	e := setup(t)
	e.m.Sender.SMTP = notify.SMTPConfig{Host: "smtp.example.com", Port: 25, From: "croncrow@example.com"}
	mk := func(email string) int64 {
		u, err := e.s.CreateUser(ctx, email, "h", store.RoleViewer)
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	all, dbOnly, quiet, none := mk("all@example.com"), mk("db@example.com"), mk("night@example.com"), mk("none@example.com")
	_ = none // no preferences saved: every web push, no email
	for _, p := range []store.NotifyPrefs{
		{UserID: all, Email: true, Severities: store.Severities},
		{UserID: dbOnly, Email: true, Tags: []string{"db"}, Severities: []string{store.SeverityCritical}},
		{UserID: quiet, Email: true, Severities: store.Severities, QuietStart: "22:00", QuietEnd: "07:00", QuietTimezone: "Europe/Paris", QuietCritical: true},
	} {
		if err := e.s.SetNotifyPrefs(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	// Personal email goes only to confirmed addresses: "none" is not
	// confirmed (and has no email turned on), the others are.
	e.exec(t, `UPDATE notification_prefs SET email_verified = (SELECT lower(email) FROM users WHERE users.id = user_id)`)
	unconfirmed := mk("unconfirmed@example.com")
	_ = e.s.SetNotifyPrefs(ctx, store.NotifyPrefs{UserID: unconfirmed, Email: true, Severities: store.Severities})
	// 23:30 in Paris (22:30 UTC in December): quiet hours for "night".
	e.now = time.Date(2026, 12, 10, 22, 30, 0, 0, time.UTC)
	route := func(typ string, tags ...string) (map[string]bool, map[int64]bool) {
		msg := notify.Message{Type: typ}
		got := map[string]bool{}
		for _, c := range e.m.personal(ctx, &msg, tags) {
			got[c.Config["to"]] = true
		}
		return got, msg.SkipUsers
	}

	to, skip := route(store.AlertFailure, "web")
	if to["unconfirmed@example.com"] {
		t.Fatal("an unconfirmed address was mailed")
	}
	if !to["all@example.com"] || to["db@example.com"] || !to["night@example.com"] || to["none@example.com"] || !skip[dbOnly] || skip[all] {
		t.Fatalf("failure on web: to %v, skip %v", to, skip)
	}
	to, skip = route(store.AlertRecovered, "db")
	if !to["all@example.com"] || to["db@example.com"] || to["night@example.com"] || !skip[dbOnly] || !skip[quiet] {
		t.Fatalf("recovery on db at night: to %v, skip %v", to, skip)
	}
	to, _ = route(store.AlertMissed, "db")
	if !to["db@example.com"] {
		t.Fatalf("missed on db: %v", to)
	}
	// Morning: the quiet hours are over.
	e.now = time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	if to, _ = route(store.AlertRecovered); !to["night@example.com"] {
		t.Fatalf("morning: %v", to)
	}
	// No SMTP: no personal email, the web push filter still applies.
	e.m.Sender.SMTP = notify.SMTPConfig{}
	to, skip = route(store.AlertFailure, "web")
	if len(to) != 0 || !skip[dbOnly] {
		t.Fatalf("without SMTP: to %v, skip %v", to, skip)
	}
	// The weekly digest is not an alert.
	if to, skip = route(notify.EventDigest); len(to) != 0 || skip != nil {
		t.Fatal("digest routed")
	}
}

func TestQuietHours(t *testing.T) {
	p := store.NotifyPrefs{QuietStart: "09:00", QuietEnd: "17:30"}
	for at, want := range map[string]bool{"08:59": false, "09:00": true, "17:29": true, "17:30": false} {
		tm, _ := time.Parse("15:04", at)
		if p.Quiet(tm) != want {
			t.Errorf("%s: %v", at, !want)
		}
	}
	if (store.NotifyPrefs{QuietStart: "10:00", QuietEnd: "10:00"}).Quiet(time.Now()) {
		t.Fatal("equal start and end mean no quiet hours")
	}
}

func TestPersonalMessageCarriesNoOutput(t *testing.T) {
	msg := notify.Message{Type: store.AlertFailure, Title: "backup failed", Text: "ERROR: password=hunter2 in the output",
		Hostname: "db-1", Job: "backup", Status: "failed", URL: "https://cron.example.com/jobs/4"}
	p := personalMessage(msg)
	body := string(notify.EmailBody("from@example.com", []string{"to@example.com"}, p))
	if strings.Contains(body, "hunter2") || !strings.Contains(body, "backup failed") || !strings.Contains(body, "Host: db-1") ||
		!strings.Contains(body, "https://cron.example.com/jobs/4") {
		t.Fatalf("body = %s", body)
	}
}
