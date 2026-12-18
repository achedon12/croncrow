package redact

import (
	"strings"
	"testing"
)

func TestCommand(t *testing.T) {
	cases := []struct{ in, secret string }{
		{"PGPASSWORD=hunter2 pg_dump db", "hunter2"},
		{"API_KEY='abc def' /opt/sync", "abc def"},
		{`curl -H "Authorization: Bearer tok123" https://x`, "tok123"},
		{`curl -H 'Authorization: Basic dXNlcjpwYXNz' https://x`, "dXNlcjpwYXNz"},
		{"mysqldump -u root -psecretpw db", "secretpw"},
		{"mysqldump -u root -p 'secret pw' db", "secret pw"},
		{"backup --password=s3cr3t --verbose", "s3cr3t"},
		{"tool --token abcdef --x", "abcdef"},
		{"tool --api-key=K1 run", "K1"},
		{"rsync rsync://bob:pa55@host/mod /dst", "pa55"},
		{"curl https://api.example.com/hook?token=zzz&x=1", "zzz"},
		{"wget 'https://x/y?a=1&api_key=QQQ'", "QQQ"},
	}
	for _, c := range cases {
		got := Command(c.in)
		if strings.Contains(got, c.secret) || !strings.Contains(got, Mask) {
			t.Errorf("Command(%q) = %q", c.in, got)
		}
	}
	for _, safe := range []string{"/usr/local/bin/backup.sh --all", "cd / && run-parts --report /etc/cron.daily", "curl https://example.com/health"} {
		if got := Command(safe); got != safe {
			t.Errorf("changed a harmless command: %q -> %q", safe, got)
		}
	}
	if got := Command("rsync rsync://bob:pa55@host/mod"); !strings.Contains(got, "bob:****@host") {
		t.Errorf("userinfo = %q", got)
	}
}
