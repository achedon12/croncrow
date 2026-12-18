package ofelia

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Event is a job start or end read from one of Ofelia's log lines.
type Event struct {
	Time      time.Time
	Job       string // the job's name
	Execution string // the execution's id: one per run
	Start     bool   // a start, else an end
	Command   string // start only
	Duration  time.Duration
	Failed    bool
	Skipped   bool
	Error     string
	Output    string // stdout and stderr, when Ofelia logs them
}

// ExitCode returns the run's exit code: 0 when it succeeded, the code in
// Ofelia's error when there is one ("non-zero exit code: 2"), else 1 when
// it failed. ok is false for a skipped run (Ofelia did not run it).
func (e Event) ExitCode() (code int, ok bool) {
	switch {
	case e.Skipped:
		return 0, false
	case !e.Failed:
		return 0, true
	}
	if m := exitCodeRe.FindStringSubmatch(e.Error); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			return n, true
		}
	}
	return 1, true
}

var exitCodeRe = regexp.MustCompile(`exit code:? (-?\d+)`)

// Ofelia 0.3 logs `[Job "name" (id)] Started - command`, `StdOut: …`,
// `StdErr: …`, then `Finished in "1.5s", failed: false, skipped: false,
// error: none`.
var (
	v3Line     = regexp.MustCompile(`\[Job "((?:[^"\\]|\\.)*)" \(([^)\s]+)\)\] (.*)$`)
	v3Finished = regexp.MustCompile(`^Finished in "([^"]*)", failed: (true|false), skipped: (true|false), error: (.*)$`)
)

// ansi matches the colour codes of Ofelia 0.4's log lines.
var ansi = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// ParseLine reads one log line of Ofelia, without Docker's timestamp:
// the 0.3 format and the 0.4 one (`INF Job start job=name execution=id
// command=…`, `Job stop … duration=1.5s failed=false skipped=false`).
// Lines of a run's output (StdOut, StdErr in 0.3) come back as an Event
// with neither Start nor an end: only Output set. ok is false for any
// other line.
func ParseLine(line string) (ev Event, end, ok bool) {
	line = ansi.ReplaceAllString(strings.TrimRight(line, "\r\n"), "")
	if m := v3Line.FindStringSubmatch(line); m != nil {
		name, err := strconv.Unquote(`"` + m[1] + `"`)
		if err != nil {
			name = m[1]
		}
		ev = Event{Job: name, Execution: m[2]}
		msg := m[3]
		switch {
		case strings.HasPrefix(msg, "Started - "):
			ev.Start, ev.Command = true, strings.TrimPrefix(msg, "Started - ")
			return ev, false, true
		case strings.HasPrefix(msg, "StdOut: "), strings.HasPrefix(msg, "StdErr: "):
			ev.Output = msg[len("StdOut: "):]
			return ev, false, true
		}
		f := v3Finished.FindStringSubmatch(msg)
		if f == nil {
			return Event{}, false, false
		}
		ev.Duration, _ = time.ParseDuration(f[1])
		ev.Failed, ev.Skipped = f[2] == "true", f[3] == "true"
		if f[4] != "none" {
			ev.Error = f[4]
		}
		return ev, true, true
	}
	marker, start := " Job stop ", false
	i := strings.Index(line, " Job start ")
	if i >= 0 {
		marker, start = " Job start ", true
	} else if i = strings.Index(line, marker); i < 0 {
		return Event{}, false, false
	}
	attrs := parseAttrs(line[i+len(marker):])
	ev = Event{Job: attrs["job"], Execution: attrs["execution"], Start: start}
	if ev.Job == "" || ev.Execution == "" {
		return Event{}, false, false
	}
	if start {
		ev.Command = attrs["command"]
		return ev, false, true
	}
	ev.Duration, _ = time.ParseDuration(attrs["duration"])
	ev.Failed, ev.Skipped = attrs["failed"] == "true", attrs["skipped"] == "true"
	ev.Error = attrs["error"]
	out := attrs["stdout"]
	if e := attrs["stderr"]; e != "" {
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += e
	}
	ev.Output = out
	return ev, true, true
}

// parseAttrs reads slog's key=value pairs; values may be Go-quoted.
func parseAttrs(s string) map[string]string {
	out := map[string]string{}
	for {
		s = strings.TrimLeftFunc(s, unicode.IsSpace)
		eq := strings.IndexByte(s, '=')
		if eq <= 0 || strings.ContainsFunc(s[:eq], unicode.IsSpace) {
			return out
		}
		key := s[:eq]
		s = s[eq+1:]
		var val string
		if strings.HasPrefix(s, `"`) {
			end := 1
			for end < len(s) && s[end] != '"' {
				if s[end] == '\\' {
					end++
				}
				end++
			}
			if end >= len(s) {
				end = len(s) - 1
			}
			raw := s[:end+1]
			s = s[end+1:]
			if v, err := strconv.Unquote(raw); err == nil {
				val = v
			} else {
				val = strings.Trim(raw, `"`)
			}
		} else {
			end := strings.IndexFunc(s, unicode.IsSpace)
			if end < 0 {
				end = len(s)
			}
			val, s = s[:end], s[end:]
		}
		out[key] = val
	}
}
