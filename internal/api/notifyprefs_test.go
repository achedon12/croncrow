package api

import (
	"testing"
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

func TestNotifyPrefsWithSMTP(t *testing.T) {
	e := newEnvWith(t, func(c *Config) {
		c.SMTP.Host, c.SMTP.Port, c.SMTP.From = "smtp.example.com", 25, "croncrow@example.com"
	})
	e.setup()
	expect(t, e.do("PUT", "/api/account/notifications", map[string]any{"email": true, "severities": []string{"critical", "warning"}}), 200)
	var p notifyPrefsDTO
	e.do("GET", "/api/account/notifications", nil).json(t, &p)
	if !p.Email || !p.SMTPConfigured {
		t.Fatalf("prefs = %+v", p)
	}
}
