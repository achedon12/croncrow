// Package discovery finds the scheduled jobs that already exist on a host:
// crontabs, /etc/cron.d, anacron, run-parts folders and systemd timers.
// It only reads; nothing is modified.
package discovery

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"

	"github.com/achedon12/croncrow/internal/cronexpr"
)

// Entry is one job line of a crontab.
type Entry struct {
	Line     int    // 1-based line number
	Raw      string // the full line as written
	Schedule string // 5 fields joined by a space, or an @macro
	User     string // owner (system crontabs) or crontab owner
	Command  string // command as written (still wrapped when tracked)
	Timezone string // CRON_TZ in effect, if any
	Shell    string // SHELL in effect, if any (cron's default is /bin/sh)
	// Env holds the NAME=value assignments in effect for the line, in
	// order (at most MaxEnv of them).
	Env []string
	// Options are the FreeBSD cron options written before the command
	// (-n, -q, -s), in order.
	Options []string

	// Set when the command is wrapped by croncrow-agent run.
	Tracked    bool
	TrackedKey string
	Inner      string // the original command when tracked
}

// EffectiveCommand returns the command the job really runs.
func (e Entry) EffectiveCommand() string {
	if e.Tracked {
		return e.Inner
	}
	return e.Command
}

// MaxEnv bounds the environment assignments kept for a crontab line.
const MaxEnv = 64

var envLine = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$`)

// ParseOptions selects the dialect of a crontab.
type ParseOptions struct {
	// FreeBSD reads what FreeBSD's cron accepts beyond Vixie cron: the
	// options -n, -q and -s between the schedule (and user) and the
	// command, and the @every_minute macro.
	FreeBSD bool
}

// ParseCrontab parses crontab content. system is true for /etc/crontab
// and /etc/cron.d files, which carry a user field after the schedule.
// owner is used as the user for per-user crontabs.
func ParseCrontab(content string, system bool, owner string) []Entry {
	return ParseCrontabWith(content, system, owner, ParseOptions{})
}

// ParseCrontabWith is ParseCrontab for a given dialect.
func ParseCrontabWith(content string, system bool, owner string, opts ParseOptions) []Entry {
	var out []Entry
	tz, shell := "", ""
	var env []string
	sc := bufio.NewScanner(strings.NewReader(content))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	n := 0
	for sc.Scan() {
		n++
		raw := sc.Text()
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if m := envLine.FindStringSubmatch(line); m != nil {
			switch m[1] {
			case "CRON_TZ":
				tz = unquote(strings.TrimSpace(m[2]))
			case "SHELL":
				shell = unquote(strings.TrimSpace(m[2]))
			}
			if len(env) < MaxEnv {
				env = append(env, m[1]+"="+unquote(strings.TrimSpace(m[2])))
			}
			continue
		}
		e, ok := parseJobLine(line, system, opts)
		if !ok {
			continue
		}
		if !system {
			e.User = owner
		}
		e.Line = n
		e.Raw = raw
		e.Timezone = tz
		e.Shell = shell
		e.Env = env[:len(env):len(env)]
		if key, inner, ok := Unwrap(e.Command); ok {
			e.Tracked = true
			e.TrackedKey = key
			e.Inner = inner
		}
		out = append(out, e)
	}
	return out
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// splitFields returns the first n whitespace-separated fields and the rest
// of the line with its inner spacing preserved.
func splitFields(line string, n int) ([]string, string, bool) {
	fields := make([]string, 0, n)
	i := 0
	for len(fields) < n {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i >= len(line) {
			return nil, "", false
		}
		start := i
		for i < len(line) && line[i] != ' ' && line[i] != '\t' {
			i++
		}
		fields = append(fields, line[start:i])
	}
	rest := strings.TrimLeft(line[i:], " \t")
	return fields, rest, true
}

// freeBSDOptions are the options FreeBSD's cron reads before a command:
// no mail when the command succeeds, no log line, a single instance.
var freeBSDOptions = map[string]bool{"-n": true, "-q": true, "-s": true}

func parseJobLine(line string, system bool, opts ParseOptions) (Entry, bool) {
	var e Entry
	nSched := 5
	if strings.HasPrefix(line, "@") {
		nSched = 1
	}
	n := nSched
	if system {
		n++
	}
	fields, rest, ok := splitFields(line, n)
	if !ok || rest == "" {
		return e, false
	}
	e.Schedule = strings.Join(fields[:nSched], " ")
	if opts.FreeBSD && strings.EqualFold(e.Schedule, "@every_minute") {
		e.Schedule = "* * * * *"
	}
	if _, err := cronexpr.Parse(e.Schedule); err != nil {
		return e, false
	}
	if system {
		e.User = fields[nSched]
	}
	if opts.FreeBSD {
		// The options stay in the line, before the command: a wrapped
		// line keeps them.
		for {
			f, after, ok := splitFields(rest, 1)
			if !ok || !freeBSDOptions[f[0]] {
				break
			}
			e.Options = append(e.Options, f[0])
			rest = after
		}
		if rest == "" {
			return e, false
		}
	}
	e.Command = rest
	return e, true
}

// JobKey derives a stable key from a job definition. occurrence
// distinguishes identical lines in the same source.
func JobKey(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// CommandHead splits a cron command at its first unescaped '%': cron feeds
// what follows as standard input.
func CommandHead(cmd string) (head, tail string) {
	for i := 0; i < len(cmd); i++ {
		if cmd[i] == '\\' {
			i++
			continue
		}
		if cmd[i] == '%' {
			return cmd[:i], cmd[i:]
		}
	}
	return cmd, ""
}
