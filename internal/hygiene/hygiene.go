// Package hygiene looks for the usual mistakes of crontab lines: a % that
// cron turns into a new line, errors thrown away, programs out of cron's
// PATH, runs that overlap, root jobs that need not be, schedules that
// never run, too many jobs starting in the same minute (docs/hygiene.md).
// Everything here is pure: the server gives what it knows of a job.
package hygiene

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/cronexpr"
	"github.com/achedon12/croncrow/internal/discovery"
	"github.com/achedon12/croncrow/internal/protocol"
)

// The checks. Their ids are stable: the interface words them, and an
// ignored check is stored by its id.
const (
	CheckPercent    = "percent"
	CheckOutput     = "output_discarded"
	CheckPath       = "path"
	CheckOverlap    = "overlap"
	CheckRoot       = "root_user"
	CheckSchedule   = "schedule"
	CheckSameMinute = "same_minute"
)

// Checks lists the checks, in the order they are shown.
var Checks = []string{CheckPercent, CheckSchedule, CheckOutput, CheckPath, CheckOverlap, CheckSameMinute, CheckRoot}

// IsCheck reports whether id names a check.
func IsCheck(id string) bool { return slices.Contains(Checks, id) }

// Severities, from the least to the most serious.
const (
	SeverityInfo    = "info"
	SeverityWarning = "warning"
	SeverityError   = "error"
)

// Fix kinds: what Finding.Fix holds.
const (
	// FixLine: the crontab line as it could be written.
	FixLine = "line"
	// FixCommand: the command only (a fully tracked line keeps its
	// wrapper around it).
	FixCommand = "command"
	// FixEnv: a line to add at the top of the crontab.
	FixEnv = "env"
	// FixSchedule: the schedule only (a fully tracked line).
	FixSchedule = "schedule"
)

// Finding is a problem found in a job. Code says which form of the check
// it is; Params fills its explanation.
type Finding struct {
	Check    string         `json:"check"`
	Severity string         `json:"severity"`
	Code     string         `json:"code"`
	Params   map[string]any `json:"params"`
	Fix      string         `json:"fix,omitempty"`
	FixKind  string         `json:"fix_kind,omitempty"`
}

// Job is what the checks know of a job.
type Job struct {
	ID       int64
	Type     string
	Source   string
	User     string
	Schedule string
	// Command is the command as it runs (inside the wrapper when
	// FullTracking).
	Command      string
	FullTracking bool
	// Env is the environment of the crontab line; nil when unknown (the
	// PATH check is skipped).
	Env *protocol.CronEnv
	// Location is the time zone of the schedule (nil: UTC).
	Location *time.Location
	// Median is the usual run duration, 0 when unknown.
	Median time.Duration
}

// Checked reports whether a job type is checked at all: crontab lines,
// and anacron entries for what applies to them. systemd timers are not:
// their output goes to the journal, a service never starts twice, and
// their PATH and user are set by the unit.
func Checked(typ string) bool { return typ == protocol.JobCron || typ == protocol.JobAnacron }

// Check runs the checks of one job, now being the start of the period
// looked at. skipped lists the checks that could not run for lack of
// information (the PATH check, with an agent older than 0.9.0).
func Check(j Job, now time.Time) (out []Finding, skipped []string) {
	if !Checked(j.Type) {
		return nil, nil
	}
	cron := j.Type == protocol.JobCron
	simples := parseCommand(j.Command)
	if cron {
		if f := checkPercent(j); f != nil {
			out = append(out, *f)
		}
		out = append(out, checkSchedule(j, now)...)
	}
	if f := checkOutput(j, simples); f != nil {
		out = append(out, *f)
	}
	if cron {
		if j.Env == nil {
			skipped = append(skipped, CheckPath)
		} else if f := checkPath(j, simples); f != nil {
			out = append(out, *f)
		}
		if f := checkOverlap(j, simples, now); f != nil {
			out = append(out, *f)
		}
	}
	if f := checkRoot(j, simples); f != nil {
		out = append(out, *f)
	}
	return out, skipped
}

// systemCrontab reports whether a source carries a user field.
func systemCrontab(source string) bool {
	return source == "/etc/crontab" || strings.HasPrefix(source, "/etc/cron.d/")
}

// fix returns the crontab line of a job with another schedule, user or
// command, or the command alone when the line is fully tracked (its
// wrapper is not in Command). user "" keeps the job's.
func fix(j Job, schedule, user, command string, commandChanged bool) (string, string) {
	if j.FullTracking || j.Type != protocol.JobCron {
		if commandChanged {
			return command, FixCommand
		}
		return "", ""
	}
	if user == "" {
		user = j.User
	}
	if systemCrontab(j.Source) {
		return schedule + " " + user + " " + command, FixLine
	}
	return schedule + " " + command, FixLine
}

// --- 1. % in the command --------------------------------------------------

// checkPercent: cron cuts the command at its first % not preceded by a
// backslash, turns the others into new lines and feeds them to the
// command as its input. Quotes change nothing to it.
func checkPercent(j Job) *Finding {
	head, tail := discovery.CommandHead(j.Command)
	if tail == "" {
		return nil
	}
	var b strings.Builder
	for i := 0; i < len(j.Command); i++ {
		c := j.Command[i]
		if c == '\\' && i+1 < len(j.Command) {
			b.WriteByte(c)
			b.WriteByte(j.Command[i+1])
			i++
			continue
		}
		if c == '%' {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	f := &Finding{Check: CheckPercent, Severity: SeverityError, Code: "percent",
		Params: map[string]any{"runs": strings.TrimSpace(head), "input": tail[1:]}}
	f.Fix, f.FixKind = fix(j, j.Schedule, "", b.String(), true)
	return f
}

// --- 2. output thrown away ------------------------------------------------

// exempt are the commands whose error output is often thrown away on
// purpose: tests and lookups whose answer is their exit status.
var exempt = map[string]bool{
	"test": true, "[": true, "[[": true, "command": true, "which": true, "type": true, "hash": true, "pgrep": true,
	"pidof": true, "pkill": true, "kill": true, "killall": true, "mountpoint": true, "id": true, "getent": true, "true": true,
}

// checkOutput: a command whose error output goes to /dev/null fails
// without a word. Not a problem when the line is fully tracked: Croncrow
// records its exit status.
func checkOutput(j Job, simples []simple) *Finding {
	if j.FullTracking {
		return nil
	}
	for _, s := range simples {
		progs := s.programs()
		prog := ""
		if len(progs) > 0 {
			prog = progs[len(progs)-1]
		}
		if exempt[path.Base(prog)] {
			continue
		}
		discarded, nulls := s.stderrDiscarded()
		if !discarded {
			continue
		}
		bashism := false
		for _, r := range s.redirects {
			if r.fd == bothFDs {
				bashism = true
			}
		}
		if bashism && j.Env != nil && strings.HasSuffix(j.Env.Shell, "bash") {
			bashism = false
		}
		log := logFile(j, prog)
		cmd := j.Command
		for i := len(nulls) - 1; i >= 0; i-- {
			r := nulls[i]
			repl := ">>" + log
			switch {
			case r.fd == bothFDs || r.op == ">&":
				repl += " 2>&1"
			case r.fd != 1:
				repl = fmt.Sprint(r.fd) + repl
			}
			cmd = cmd[:r.start] + repl + cmd[r.end:]
		}
		f := &Finding{Check: CheckOutput, Severity: SeverityWarning, Code: "devnull",
			Params: map[string]any{"program": prog, "log": log, "bashism": bashism, "trackable": j.Type == protocol.JobCron}}
		if len(nulls) > 0 {
			f.Fix, f.FixKind = fix(j, j.Schedule, "", cmd, true)
		}
		return f
	}
	return nil
}

// logFile is a log file for the output of a job: in /var/log for root,
// in the user's home for the others.
func logFile(j Job, prog string) string {
	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return -1
	}, strings.TrimSuffix(path.Base(prog), path.Ext(prog)))
	if len(name) > 40 {
		name = name[:40]
	}
	if name == "" {
		name = fmt.Sprintf("job-%d", j.ID)
	}
	if j.User == "" || j.User == "root" {
		return "/var/log/cron-" + name + ".log"
	}
	return "$HOME/cron-" + name + ".log"
}

// --- 3. programs out of cron's PATH ---------------------------------------

// DefaultPath is the PATH cron gives a crontab that sets none.
const DefaultPath = "/usr/bin:/bin"

// SuggestedPath is the PATH suggested for a crontab.
const SuggestedPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// outOfPath are programs usually installed out of /usr/bin and /bin, and
// where they usually are. Only well-known names: a program missing from
// the list is never reported.
var outOfPath = func() map[string]string {
	m := map[string]string{}
	for _, name := range strings.Fields(`service iptables ip6tables iptables-save iptables-restore nft ufw logrotate
		ntpdate reboot shutdown poweroff halt useradd userdel usermod groupadd chpasswd nginx apache2ctl apachectl
		a2ensite a2dissite fail2ban-client cryptsetup fsck fstrim sysctl modprobe smartctl hdparm zfs zpool ifconfig
		route ifup ifdown tcpdump ldconfig update-grub dpkg-reconfigure runuser chroot postfix postqueue postsuper
		postmap sendmail exim rndc ethtool mdadm lvcreate lvremove lvs vgs pvs blkid swapon swapoff e2fsck tune2fs
		parted visudo logwatch needrestart aa-status`) {
		m[name] = "/usr/sbin"
	}
	for _, name := range strings.Fields(`node npm npx yarn pnpm composer wp drush pm2 deno bun cargo go aws gcloud
		kubectl helm terraform docker-compose`) {
		m[name] = "/usr/local/bin"
	}
	return m
}()

// checkPath: a crontab that sets no PATH runs its commands with
// /usr/bin:/bin, where some programs are not.
func checkPath(j Job, simples []simple) *Finding {
	if j.Env.Path != "" {
		return nil
	}
	var names, dirs []string
	for _, s := range simples {
		for _, p := range s.programs() {
			dir, ok := outOfPath[p]
			if !ok || slices.Contains(names, p) {
				continue
			}
			names = append(names, p)
			if !slices.Contains(dirs, dir) {
				dirs = append(dirs, dir)
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	return &Finding{Check: CheckPath, Severity: SeverityWarning, Code: "path",
		Params: map[string]any{"programs": names, "dirs": dirs, "path": DefaultPath},
		Fix:    "PATH=" + SuggestedPath, FixKind: FixEnv}
}

// --- 4. overlapping runs --------------------------------------------------

// locks are the programs that keep a second run from starting.
var locks = map[string]bool{"flock": true, "lockrun": true, "run-one": true, "lckdo": true, "setlock": true, "solo": true}

// checkOverlap: a run usually lasts longer than the interval between two
// starts (cronexpr's overlap hint), and nothing in the command keeps two
// runs from going at once.
func checkOverlap(j Job, simples []simple, now time.Time) *Finding {
	if j.Median <= 0 {
		return nil
	}
	for _, s := range simples {
		for _, w := range s.words {
			if locks[path.Base(w)] {
				return nil
			}
		}
	}
	for _, w := range cronexpr.Lint(j.Schedule, cronexpr.LintOptions{Location: j.Location, Now: now, Median: j.Median}) {
		if w.Code != cronexpr.WarnOverlap {
			continue
		}
		lock := fmt.Sprintf("/tmp/croncrow-job-%d.lock", j.ID)
		f := &Finding{Check: CheckOverlap, Severity: SeverityWarning, Code: "overlap", Params: w.Params}
		f.Params["lock"] = lock
		f.Fix, f.FixKind = fix(j, j.Schedule, "", "flock -n "+lock+" "+j.Command, true)
		return f
	}
	return nil
}

// --- 5. root jobs that need not be ----------------------------------------

// privileged are programs that usually need root.
var privileged = map[string]bool{
	"systemctl": true, "apt": true, "apt-get": true, "dnf": true, "yum": true, "zypper": true, "docker": true,
	"podman": true, "chown": true, "chgrp": true, "mount": true, "umount": true, "journalctl": true, "certbot": true,
	"crontab": true, "passwd": true, "setfacl": true, "su": true, "sudo": true, "runuser": true,
}

// neutralPaths are the paths any user reads or writes.
var neutralPaths = []string{"/usr/bin/", "/bin/", "/tmp/", "/var/tmp/", "/dev/null", "/dev/stdout", "/dev/stderr"}

// switchedUser returns the user a simple command switches to (sudo -u
// bob, su - bob -c, runuser -u bob), or "".
func switchedUser(s simple) string {
	if len(s.words) < 2 {
		return ""
	}
	w := s.words
	switch path.Base(w[0]) {
	case "sudo", "runuser":
		for i := 1; i < len(w); i++ {
			switch {
			case (w[i] == "-u" || w[i] == "-l") && i+1 < len(w):
				return w[i+1]
			case strings.HasPrefix(w[i], "--user="):
				return strings.TrimPrefix(w[i], "--user=")
			case len(w[i]) > 2 && strings.HasPrefix(w[i], "-u"):
				return w[i][2:]
			case !strings.HasPrefix(w[i], "-"):
				return ""
			}
		}
	case "su":
		for i := 1; i < len(w); i++ {
			switch {
			case w[i] == "-s" || w[i] == "-g" || w[i] == "--shell":
				i++
			case w[i] == "-" || strings.HasPrefix(w[i], "-"):
			default:
				return w[i]
			}
		}
	}
	return ""
}

// areaUser returns the user a path belongs to (/home/bob/… → bob,
// /var/www/… → www-data), "" for a neutral path and "-" for any other.
func areaUser(p string) string {
	for _, n := range neutralPaths {
		if strings.HasPrefix(p, n) || p == strings.TrimSuffix(n, "/") {
			return ""
		}
	}
	if rest, ok := strings.CutPrefix(p, "/home/"); ok {
		if u, _, _ := strings.Cut(rest, "/"); u != "" {
			return u
		}
	}
	if strings.HasPrefix(p, "/var/www/") || strings.HasPrefix(p, "/srv/www/") || p == "/var/www" {
		return "www-data"
	}
	return "-"
}

// checkRoot: a root job whose command only works in one user's area (or
// switches to that user itself) could be that user's job. A cautious
// guess from the command's text, only ever a suggestion.
func checkRoot(j Job, simples []simple) *Finding {
	if j.User != "root" || len(simples) == 0 {
		return nil
	}
	user, code := "", ""
	agree := func(u string) bool {
		if u == "" || u == "root" || u == "-" || (user != "" && u != user) {
			return false
		}
		user = u
		return true
	}
	for _, s := range simples {
		if u := switchedUser(s); u != "" {
			if !agree(u) {
				return nil
			}
			code = "switches_user"
			continue
		}
		for _, p := range s.programs() {
			if privileged[path.Base(p)] || outOfPath[path.Base(p)] == "/usr/sbin" {
				return nil
			}
		}
		paths := append([]string{}, s.words...)
		for _, r := range s.redirects {
			paths = append(paths, r.target)
		}
		for _, p := range paths {
			if !strings.HasPrefix(p, "/") {
				continue
			}
			u := areaUser(p)
			if u == "" {
				continue
			}
			if !agree(u) {
				return nil
			}
			if code == "" {
				code = "home"
				if u == "www-data" {
					code = "www"
				}
			}
		}
	}
	if user == "" {
		return nil
	}
	f := &Finding{Check: CheckRoot, Severity: SeverityInfo, Code: code,
		Params: map[string]any{"user": user, "system": systemCrontab(j.Source), "anacron": j.Type == protocol.JobAnacron}}
	f.Fix, f.FixKind = fix(j, j.Schedule, user, j.Command, false)
	return f
}

// --- 6. schedules that never run ------------------------------------------

// checkSchedule: a schedule that does not parse, or whose days never (or
// seldom) exist in its months; cronexpr.Lint's date hints.
func checkSchedule(j Job, now time.Time) []Finding {
	if _, err := cronexpr.Parse(j.Schedule); err != nil {
		return []Finding{{Check: CheckSchedule, Severity: SeverityError, Code: "invalid", Params: map[string]any{"schedule": j.Schedule}}}
	}
	for _, w := range cronexpr.Lint(j.Schedule, cronexpr.LintOptions{Location: j.Location, Now: now}) {
		f := Finding{Check: CheckSchedule, Code: w.Code, Params: w.Params}
		switch w.Code {
		case cronexpr.WarnDateNever:
			f.Severity = SeverityError
		case cronexpr.WarnDateLeapYear:
			f.Severity = SeverityWarning
		case cronexpr.WarnDateSkipsMonths:
			f.Severity = SeverityInfo
			// The 31st meant as the last day of the month.
			if fields := strings.Fields(j.Schedule); len(fields) == 5 && fields[2] == "31" && fields[3] == "*" {
				fields[2] = "28-31"
				f.Fix, f.FixKind = fix(j, strings.Join(fields, " "), "", `[ "$(date -d tomorrow +\%d)" = 01 ] && `+j.Command, true)
			}
		default:
			continue
		}
		if f.Params == nil {
			f.Params = map[string]any{}
		}
		return []Finding{f}
	}
	return nil
}

// --- 7. many jobs in the same minute --------------------------------------

// SameMinuteMin is how many jobs of a host starting in the same minute
// make a finding.
const SameMinuteMin = 5

// macroFields spells out the macros, for a fix that changes the minute.
var macroFields = map[string]string{
	"@hourly": "0 * * * *", "@daily": "0 0 * * *", "@midnight": "0 0 * * *", "@weekly": "0 0 * * 0",
	"@monthly": "0 0 1 * *", "@yearly": "0 0 1 1 *", "@annually": "0 0 1 1 *",
}

// SameMinute is the finding of a job that starts at the same minute as
// count-1 other jobs of its host, at (the first such start). The fix
// moves it to another minute, when its minute is a single one.
func SameMinute(j Job, count int, at time.Time) Finding {
	loc := j.Location
	if loc == nil {
		loc = time.UTC
	}
	f := Finding{Check: CheckSameMinute, Severity: SeverityInfo, Code: "same_minute",
		Params: map[string]any{"count": count, "at": at.UTC().Format(time.RFC3339), "time": at.In(loc).Format("15:04")}}
	sched := j.Schedule
	if m, ok := macroFields[strings.ToLower(sched)]; ok {
		sched = m
	}
	fields := strings.Fields(sched)
	if len(fields) != 5 || !allDigits(fields[0]) {
		return f
	}
	minute := spreadMinute(j.ID)
	f.Params["minute"] = minute
	fields[0] = fmt.Sprint(minute)
	f.Fix, f.FixKind = fix(j, strings.Join(fields, " "), "", j.Command, false)
	if f.FixKind == "" {
		// Fully tracked: the schedule is what changes.
		f.Fix, f.FixKind = strings.Join(fields, " "), FixSchedule
	}
	return f
}

// spreadMinute picks a minute for a job, away from the round ones every
// crontab uses, the same for the same job.
func spreadMinute(id int64) int {
	var free []int
	for m := 1; m < 60; m++ {
		if m%5 != 0 {
			free = append(free, m)
		}
	}
	if id < 0 {
		id = -id
	}
	return free[id%int64(len(free))]
}
