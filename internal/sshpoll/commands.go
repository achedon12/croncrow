package sshpoll

import "regexp"

// The commands run on an SSH host, the only ones Croncrow ever sends. They
// are constants: no host, user, job or unit name, nor anything else read
// from the database or from the host, is ever put into them, so nothing
// can be injected. They only read; docs/ssh.md lists them for admins.
//
// Scripts go through sh -c so they behave the same whatever the account's
// login shell is (zsh, fish...); they hold no single quote.
const (
	// CmdHostInfo: host name, kernel, architecture, time zone and OS.
	CmdHostInfo = `sh -c 'echo "hostname=$(uname -n)"; echo "kernel=$(uname -r)"; echo "arch=$(uname -m)"; echo "timezone=$(cat /etc/timezone 2>/dev/null)"; echo "localtime=$(readlink /etc/localtime 2>/dev/null)"; grep -E "^(PRETTY_NAME|NAME)=" /etc/os-release 2>/dev/null; true'`

	// CmdCrontab: the crontab of the account Croncrow signs in with.
	CmdCrontab = `crontab -l`

	// CmdCronFiles: the system crontab, /etc/cron.d, anacrontab and the
	// run-parts folders. Each file is a record: \036, its path, \037, its
	// type (f file, l symbolic link) and x if executable, \037, then the
	// content of crontabs (at most 1 MiB each; links in /etc/cron.d, which
	// the agent skips too, run-parts scripts and the anacron program are
	// only listed).
	CmdCronFiles = `sh -c 'for f in /etc/crontab /etc/anacrontab /etc/cron.d/* /etc/cron.hourly/* /etc/cron.daily/* /etc/cron.weekly/* /etc/cron.monthly/* /usr/sbin/anacron; do if [ -L "$f" ]; then t=l; elif [ -f "$f" ]; then t=f; else continue; fi; [ -x "$f" ] && t="${t}x"; printf "\036%s\037%s\037" "$f" "$t"; case "$f" in /etc/crontab|/etc/anacrontab) head -c 1048576 "$f" 2>/dev/null;; /etc/cron.d/*) [ "${t#l}" = "$t" ] && head -c 1048576 "$f" 2>/dev/null;; esac; done; true'`

	// CmdTimersJSON and CmdTimersText (systemd before 250, without JSON
	// output) list the systemd timers.
	CmdTimersJSON = `systemctl list-timers --all --no-pager --output=json`
	CmdTimersText = `systemctl list-timers --all --no-pager --no-legend`

	// CmdTimerProps and CmdServiceProps: the properties of every loaded
	// timer and service, by pattern rather than by name.
	CmdTimerProps   = `systemctl show --no-pager -p Id,Description,TimersCalendar,TimersMonotonic,NextElapseUSecRealtime,LastTriggerUSec,Unit,ActiveState '*.timer'`
	CmdServiceProps = `systemctl show --no-pager -p Id,Description,ExecStart,User '*.service'`

	// CmdJournal reads the last 2 hours of the journal entries of cron,
	// run-parts and anacron and of systemd itself (unit starts and ends),
	// the last 3000 at most; CmdJournalCatchup reads 24 hours, after a
	// host was out of reach.
	CmdJournal        = `journalctl -o json --no-pager --quiet --since=-2h -n 3000 ` + journalFilter
	CmdJournalCatchup = `journalctl -o json --no-pager --quiet --since=-24h -n 3000 ` + journalFilter

	journalFilter = `--output-fields=MESSAGE,MESSAGE_ID,SYSLOG_IDENTIFIER,_PID,_UID,_COMM,_TRANSPORT,UNIT,USER_UNIT,_SYSTEMD_UNIT,EXIT_CODE,EXIT_STATUS,UNIT_RESULT,JOB_RESULT ` +
		`SYSLOG_IDENTIFIER=CRON SYSLOG_IDENTIFIER=cron SYSLOG_IDENTIFIER=crond SYSLOG_IDENTIFIER=CROND SYSLOG_IDENTIFIER=run-parts SYSLOG_IDENTIFIER=anacron + _PID=1`

	// CmdTest is what a connection test runs.
	CmdTest = `true`
)

// Commands lists every command Croncrow may run on an SSH host.
var Commands = []string{
	CmdHostInfo, CmdCrontab, CmdCronFiles, CmdTimersJSON, CmdTimersText,
	CmdTimerProps, CmdServiceProps, CmdJournal, CmdJournalCatchup, CmdTest,
}

// unitName is what a timer or service name read from a host must look
// like to be kept: plain characters, ending in .timer or .service.
var unitName = regexp.MustCompile(`^[A-Za-z0-9@._:-]{1,200}\.(service|timer)$`)

// ValidUnitName reports whether a unit name read from a host is kept.
func ValidUnitName(name string) bool { return unitName.MatchString(name) }
