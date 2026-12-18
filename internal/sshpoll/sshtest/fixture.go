package sshtest

import (
	"fmt"
	"strings"
	"time"
)

// Host returns what a Debian host with a few jobs prints, by name:
// hostinfo, crontab (crontab -l), cronfiles, timers (JSON), timerprops,
// serviceprops and journal (entries of the last hour, relative to now).
//
// Jobs: /etc/cron.d/backup (root, /usr/local/bin/backup.sh, started 30
// minutes ago), the crontab -l job /home/croncrow/bin/sync.sh, the
// run-parts script /etc/cron.daily/logrotate and backup.timer, whose
// backup.service failed with exit status 3 twenty minutes ago. A timer
// with an unsafe name and a forged cron line are there to be ignored.
func Host(now time.Time) map[string]string {
	us := func(d time.Duration) int64 { return now.Add(d).UnixMicro() }
	rec := func(path, kind, content string) string { return "\036" + path + "\037" + kind + "\037" + content }
	journal := []string{
		fmt.Sprintf(`{"__CURSOR":"s=1;i=1","__REALTIME_TIMESTAMP":"%d","SYSLOG_IDENTIFIER":"CRON","_PID":"4242","_UID":"0","_COMM":"cron","MESSAGE":"(root) CMD (/usr/local/bin/backup.sh)"}`, us(-30*time.Minute)),
		fmt.Sprintf(`{"__CURSOR":"s=1;i=2","__REALTIME_TIMESTAMP":"%d","SYSLOG_IDENTIFIER":"CRON","_PID":"4243","_UID":"1000","_COMM":"logger","MESSAGE":"(root) CMD (/usr/local/bin/backup.sh)"}`, us(-29*time.Minute)),
		fmt.Sprintf(`{"__CURSOR":"s=1;i=3","__REALTIME_TIMESTAMP":"%d","SYSLOG_IDENTIFIER":"systemd","_PID":"1","_UID":"0","_COMM":"systemd","UNIT":"backup.service","MESSAGE_ID":"7d4958e842da4a758f6c1cdc7b36dcc5","MESSAGE":"Starting backup.service - Backup..."}`, us(-20*time.Minute)),
		fmt.Sprintf(`{"__CURSOR":"s=1;i=4","__REALTIME_TIMESTAMP":"%d","SYSLOG_IDENTIFIER":"systemd","_PID":"1","_UID":"0","_COMM":"systemd","UNIT":"backup.service","MESSAGE_ID":"98e322203f7a4ed290d09fe03c09fe15","EXIT_CODE":"exited","EXIT_STATUS":"3","MESSAGE":"backup.service: Main process exited, code=exited, status=3/NOTIMPLEMENTED"}`, us(-19*time.Minute)),
		fmt.Sprintf(`{"__CURSOR":"s=1;i=5","__REALTIME_TIMESTAMP":"%d","SYSLOG_IDENTIFIER":"systemd","_PID":"1","_UID":"0","_COMM":"systemd","UNIT":"backup.service","MESSAGE_ID":"d9b373ed55a64feb8242e02dbe79a49c","MESSAGE":"backup.service: Failed with result 'exit-code'."}`, us(-19*time.Minute)),
	}
	return map[string]string{
		"hostinfo": "hostname=web-2\nkernel=6.1.0-18-amd64\narch=x86_64\ntimezone=Europe/Paris\nlocaltime=/usr/share/zoneinfo/Europe/Paris\n" +
			"PRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\nNAME=\"Debian GNU/Linux\"\n",
		"crontab": "# m h dom mon dow command\n*/5 * * * * /home/croncrow/bin/sync.sh\n",
		"cronfiles": rec("/etc/crontab", "f", "SHELL=/bin/sh\n17 * * * * root cd / && run-parts --report /etc/cron.hourly\n25 6 * * * root cd / && run-parts --report /etc/cron.daily\n") +
			rec("/etc/cron.d/backup", "f", "30 2 * * * root /usr/local/bin/backup.sh\n") +
			rec("/etc/cron.d/linked", "l", "") +
			rec("/etc/cron.daily/logrotate", "fx", "") +
			rec("/etc/cron.daily/notes", "f", "") +
			rec("/etc/passwd", "f", "* * * * * root /bin/evil\n"),
		"timers": fmt.Sprintf(`[{"next":%d,"left":0,"last":%d,"passed":0,"unit":"backup.timer","activates":"backup.service"},`+
			`{"next":null,"left":null,"last":null,"passed":null,"unit":"bad;name.timer","activates":"x.service"}]`, us(3*time.Hour), us(-20*time.Minute)),
		"timerprops": "Id=backup.timer\nDescription=Nightly backup\nTimersCalendar={ OnCalendar=*-*-* 03:00:00 ; next_elapse=n/a }\nTimersMonotonic=\n" +
			"NextElapseUSecRealtime=\nLastTriggerUSec=\nUnit=backup.service\nActiveState=active\n\n" +
			"Id=bad;name.timer\nDescription=Bad\nUnit=x.service\n",
		"serviceprops": "Id=backup.service\nDescription=Backup\nExecStart={ path=/usr/local/bin/backup ; argv[]=/usr/local/bin/backup --all ; ignore_errors=no ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }\nUser=\n",
		"journal":      strings.Join(journal, "\n") + "\n",
	}
}
