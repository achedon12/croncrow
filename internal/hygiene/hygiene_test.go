package hygiene

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

var now = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

// cron is a line of root's crontab with a known environment.
func cron(schedule, command string) Job {
	return Job{ID: 7, Type: protocol.JobCron, Source: "/var/spool/cron/crontabs/root", User: "root", Schedule: schedule,
		Command: command, Env: &protocol.CronEnv{}}
}

// only returns the finding of one check, nil when there is none.
func only(t *testing.T, j Job, check string) *Finding {
	t.Helper()
	findings, _ := Check(j, now)
	for i := range findings {
		if findings[i].Check == check {
			return &findings[i]
		}
	}
	return nil
}

func TestParseCommand(t *testing.T) {
	got := parseCommand(`cd /srv && FOO=1 sudo -u bob "./run me.sh" 'a;b' >/dev/null 2>&1; echo $(date; true) | logger`)
	if len(got) != 4 {
		t.Fatalf("simple commands = %+v", got)
	}
	if !reflect.DeepEqual(got[1].words, []string{"FOO=1", "sudo", "-u", "bob", "./run me.sh", "a;b"}) {
		t.Fatalf("words = %q", got[1].words)
	}
	if !reflect.DeepEqual(got[1].programs(), []string{"sudo", "./run me.sh"}) {
		t.Fatalf("programs = %q", got[1].programs())
	}
	if r := got[1].redirects; len(r) != 2 || r[0].target != "/dev/null" || r[1].fd != 2 || r[1].op != ">&" || r[1].target != "1" {
		t.Fatalf("redirects = %+v", r)
	}
	if !reflect.DeepEqual(got[2].words, []string{"echo", "$(date; true)"}) {
		t.Fatalf("command substitution = %q", got[2].words)
	}
}

func TestPercent(t *testing.T) {
	for _, tc := range []struct {
		name, command, fix string
	}{
		{"date", "tar czf /backup/$(date +%F).tgz /etc", `0 3 * * * tar czf /backup/$(date +\%F).tgz /etc`},
		{"quoted", `echo "50%" > /tmp/x`, `0 3 * * * echo "50\%" > /tmp/x`},
		{"single quotes do not protect", `date '+%Y-%m-%d' >> /tmp/d`, `0 3 * * * date '+\%Y-\%m-\%d' >> /tmp/d`},
		{"one escaped, one not", `date +\%Y-%m`, `0 3 * * * date +\%Y-\%m`},
		{"escaped", `date +\%F`, ""},
		{"none", "/usr/local/bin/backup.sh", ""},
		{"escaped backslash then escaped percent", `printf '\\\%s'`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := only(t, cron("0 3 * * *", tc.command), CheckPercent)
			if tc.fix == "" {
				if f != nil {
					t.Fatalf("finding = %+v", f)
				}
				return
			}
			if f == nil || f.Fix != tc.fix || f.FixKind != FixLine || f.Severity != SeverityError {
				t.Fatalf("finding = %+v", f)
			}
		})
	}
	// Anacron does not touch %.
	j := cron("0 3 * * *", "date +%F")
	j.Type = protocol.JobAnacron
	if f := only(t, j, CheckPercent); f != nil {
		t.Fatalf("anacron = %+v", f)
	}
	// A tracked line: the command only.
	j = cron("0 3 * * *", "date +%F")
	j.FullTracking = true
	if f := only(t, j, CheckPercent); f == nil || f.Fix != `date +\%F` || f.FixKind != FixCommand {
		t.Fatalf("tracked = %+v", f)
	}
	// /etc/cron.d lines keep their user.
	j = cron("0 3 * * *", "date +%F")
	j.Source, j.User = "/etc/cron.d/backup", "backup"
	if f := only(t, j, CheckPercent); f == nil || f.Fix != `0 3 * * * backup date +\%F` {
		t.Fatalf("cron.d = %+v", f)
	}
}

func TestOutputDiscarded(t *testing.T) {
	for _, tc := range []struct {
		name, command, fix string
		bashism            bool
	}{
		{"both", "/opt/sync.sh >/dev/null 2>&1", "/opt/sync.sh >>/var/log/cron-sync.log 2>&1", false},
		{"spaces", "/opt/sync.sh > /dev/null 2> /dev/null", "/opt/sync.sh >>/var/log/cron-sync.log 2>>/var/log/cron-sync.log", false},
		{"stderr only", "php /srv/app/cron.php 2>/dev/null", "php /srv/app/cron.php 2>>/var/log/cron-php.log", false},
		{"bash", "/opt/sync.sh &>/dev/null", "/opt/sync.sh >>/var/log/cron-sync.log 2>&1", true},
		{"csh style", "/opt/sync.sh >& /dev/null", "/opt/sync.sh >>/var/log/cron-sync.log 2>&1", false},
		{"closed", "/opt/sync.sh 2>&-", "", false},
		{"in a sequence", "cd /srv && ./job.sh 1>/dev/null 2>&1", "cd /srv && ./job.sh >>/var/log/cron-job.log 2>&1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := only(t, cron("*/5 * * * *", tc.command), CheckOutput)
			if f == nil || f.Params["bashism"] != tc.bashism {
				t.Fatalf("finding = %+v", f)
			}
			want := ""
			if tc.fix != "" {
				want = "*/5 * * * * " + tc.fix
			}
			if f.Fix != want {
				t.Fatalf("fix = %q, want %q", f.Fix, want)
			}
		})
	}
	for _, command := range []string{
		"/opt/sync.sh",
		"/opt/sync.sh >/dev/null",                          // errors still mailed
		"/opt/sync.sh 2>&1 >/dev/null",                     // stderr goes where stdout went first
		"/opt/sync.sh >> /var/log/sync.log 2>&1",           // logged
		"test -x /opt/sync.sh 2>/dev/null && /opt/sync.sh", // a test
		`echo ">/dev/null 2>&1"`,                           // quoted text
		`/opt/sync.sh \>/dev/null`,                         // escaped
		"command -v foo >/dev/null 2>&1 && foo",
	} {
		if f := only(t, cron("*/5 * * * *", command), CheckOutput); f != nil {
			t.Errorf("%s: finding = %+v", command, f)
		}
	}
	// A fully tracked line is recorded by Croncrow.
	j := cron("*/5 * * * *", "/opt/sync.sh >/dev/null 2>&1")
	j.FullTracking = true
	if f := only(t, j, CheckOutput); f != nil {
		t.Fatalf("tracked = %+v", f)
	}
	// A user's log goes to their home; bash understands &>.
	j = cron("*/5 * * * *", "/opt/sync.sh &>/dev/null")
	j.User, j.Env = "alice", &protocol.CronEnv{Shell: "/bin/bash"}
	if f := only(t, j, CheckOutput); f == nil || f.Params["bashism"] != false || f.Params["log"] != "$HOME/cron-sync.log" {
		t.Fatalf("bash = %+v", f)
	}
}

func TestPath(t *testing.T) {
	for _, tc := range []struct {
		name, command string
		programs      []string
	}{
		{"sbin", "logrotate /etc/logrotate.conf", []string{"logrotate"}},
		{"behind sudo and nice", "sudo -u www nice -n 10 npm run build", []string{"npm"}},
		{"behind timeout", "timeout 1h service nginx reload", []string{"service"}},
		{"after an assignment", "NODE_ENV=production node /srv/app/job.js", []string{"node"}},
		{"several", "iptables-save > /root/fw && nginx -s reload", []string{"iptables-save", "nginx"}},
		{"full paths", "/usr/sbin/logrotate /etc/logrotate.conf", nil},
		{"in /usr/bin", "php /srv/app/cron.php", nil},
		{"an argument only", "echo nginx", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := only(t, cron("0 4 * * *", tc.command), CheckPath)
			if tc.programs == nil {
				if f != nil {
					t.Fatalf("finding = %+v", f)
				}
				return
			}
			if f == nil || !reflect.DeepEqual(f.Params["programs"], tc.programs) || f.Fix != "PATH="+SuggestedPath || f.FixKind != FixEnv {
				t.Fatalf("finding = %+v", f)
			}
		})
	}
	// The crontab sets a PATH.
	j := cron("0 4 * * *", "logrotate /etc/logrotate.conf")
	j.Env = &protocol.CronEnv{Path: "/usr/sbin:/usr/bin:/bin", Names: []string{"PATH"}}
	if f := only(t, j, CheckPath); f != nil {
		t.Fatalf("with a PATH = %+v", f)
	}
	// An agent that does not report the environment: skipped, not guessed.
	j.Env = nil
	findings, skipped := Check(j, now)
	if !slices.Contains(skipped, CheckPath) {
		t.Fatalf("skipped = %v", skipped)
	}
	for _, f := range findings {
		if f.Check == CheckPath {
			t.Fatalf("unknown environment = %+v", f)
		}
	}
}

func TestOverlap(t *testing.T) {
	j := cron("*/5 * * * *", "/opt/import.sh")
	j.Median = 7 * time.Minute
	f := only(t, j, CheckOverlap)
	if f == nil || f.Params["interval_seconds"] != 300 || f.Params["median_seconds"] != 420 ||
		f.Fix != "*/5 * * * * flock -n /tmp/croncrow-job-7.lock /opt/import.sh" {
		t.Fatalf("finding = %+v", f)
	}
	for name, j := range map[string]Job{
		"short runs": {ID: 7, Type: protocol.JobCron, User: "root", Schedule: "*/5 * * * *", Command: "/opt/import.sh", Median: time.Minute},
		"unknown":    {ID: 7, Type: protocol.JobCron, User: "root", Schedule: "*/5 * * * *", Command: "/opt/import.sh"},
		"locked":     {ID: 7, Type: protocol.JobCron, User: "root", Schedule: "*/5 * * * *", Command: "/usr/bin/flock -n /tmp/i.lock /opt/import.sh", Median: 7 * time.Minute},
		"run-one":    {ID: 7, Type: protocol.JobCron, User: "root", Schedule: "*/5 * * * *", Command: "run-one /opt/import.sh", Median: 7 * time.Minute},
	} {
		if f := only(t, j, CheckOverlap); f != nil {
			t.Errorf("%s: finding = %+v", name, f)
		}
	}
}

func TestRootUser(t *testing.T) {
	for _, tc := range []struct {
		name, command, user, code string
	}{
		{"home", "cd /home/alice/site && ./deploy.sh >> /home/alice/deploy.log 2>&1", "alice", "home"},
		{"www", "/usr/bin/php /var/www/shop/artisan schedule:run", "www-data", "www"},
		{"sudo -u", "sudo -u bob /opt/report.sh", "bob", "switches_user"},
		{"su -c", `su - carol -c "/home/carol/bin/sync"`, "carol", "switches_user"},
		{"runuser", "runuser -u dave -- /srv/dave/job", "dave", "switches_user"},
		{"system paths", "/usr/local/bin/backup.sh /home/alice", "", ""},
		{"two users", "cp /home/alice/a /home/bob/a", "", ""},
		{"privileged", "systemctl restart php-fpm && touch /home/alice/done", "", ""},
		{"sbin", "nginx -s reload; touch /var/www/reloaded", "", ""},
		{"etc", "cp /etc/shadow /home/alice/", "", ""},
		{"nothing", "echo hello", "", ""},
		{"sudo to root", "sudo -u root /home/alice/x", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := only(t, cron("0 2 * * *", tc.command), CheckRoot)
			if tc.user == "" {
				if f != nil {
					t.Fatalf("finding = %+v", f)
				}
				return
			}
			if f == nil || f.Params["user"] != tc.user || f.Code != tc.code || f.Severity != SeverityInfo {
				t.Fatalf("finding = %+v", f)
			}
		})
	}
	j := cron("0 2 * * *", "/home/alice/x")
	j.User = "alice"
	if f := only(t, j, CheckRoot); f != nil {
		t.Fatalf("not root = %+v", f)
	}
	j = cron("0 2 * * *", "/home/alice/x")
	j.Source = "/etc/crontab"
	if f := only(t, j, CheckRoot); f == nil || f.Fix != "0 2 * * * alice /home/alice/x" || f.Params["system"] != true {
		t.Fatalf("system crontab = %+v", f)
	}
}

func TestSchedule(t *testing.T) {
	for _, tc := range []struct {
		schedule, code, severity string
	}{
		{"0 0 30 2 *", "date_never", SeverityError},
		{"0 0 31 4,6,9,11 *", "date_never", SeverityError},
		{"0 0 29 2 *", "date_leap_year", SeverityWarning},
		{"0 0 31 * *", "date_skips_months", SeverityInfo},
		{"0 0 30 * *", "date_skips_months", SeverityInfo},
		{"0 0 28 2 *", "", ""},
		{"0 0 31 2 1", "", ""}, // with a day of the week, it runs on Mondays
		{"@monthly", "", ""},
	} {
		f := only(t, cron(tc.schedule, "/opt/x"), CheckSchedule)
		if tc.code == "" {
			if f != nil {
				t.Errorf("%s: finding = %+v", tc.schedule, f)
			}
			continue
		}
		if f == nil || f.Code != tc.code || f.Severity != tc.severity {
			t.Errorf("%s: finding = %+v", tc.schedule, f)
		}
	}
	f := only(t, cron("0 0 31 * *", "/opt/x"), CheckSchedule)
	if f.Fix != `0 0 28-31 * * [ "$(date -d tomorrow +\%d)" = 01 ] && /opt/x` {
		t.Fatalf("fix = %q", f.Fix)
	}
	if f := only(t, cron("0 0 32 * *", "/opt/x"), CheckSchedule); f == nil || f.Code != "invalid" {
		t.Fatalf("invalid = %+v", f)
	}
}

func TestSameMinute(t *testing.T) {
	at := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	f := SameMinute(cron("0 0 * * *", "/opt/x"), 6, at)
	if f.Params["count"] != 6 || f.Params["time"] != "00:00" || f.Fix != "9 0 * * * /opt/x" || f.Params["minute"] != 9 {
		t.Fatalf("finding = %+v", f)
	}
	f = SameMinute(cron("@hourly", "/opt/x"), 5, at)
	if f.Fix != "9 * * * * /opt/x" {
		t.Fatalf("macro = %+v", f)
	}
	if f = SameMinute(cron("*/15 * * * *", "/opt/x"), 5, at); f.Fix != "" {
		t.Fatalf("a step = %+v", f)
	}
	j := cron("0 0 * * *", "/opt/x")
	j.FullTracking = true
	if f = SameMinute(j, 5, at); f.Fix != "9 0 * * *" || f.FixKind != FixSchedule {
		t.Fatalf("tracked = %+v", f)
	}
}

func TestCheckedTypes(t *testing.T) {
	j := cron("0 0 30 2 *", "date +%F >/dev/null 2>&1")
	j.Type = protocol.JobTimer
	if findings, skipped := Check(j, now); findings != nil || skipped != nil {
		t.Fatalf("timer = %+v %v", findings, skipped)
	}
	if !IsCheck(CheckRoot) || IsCheck("nope") {
		t.Fatal("IsCheck")
	}
}
