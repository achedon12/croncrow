package launchd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Event kinds read from launchd's messages in the unified log.
const (
	EventSpawn = "spawn" // launchd started a job's process
	EventExit  = "exit"  // the process ended
)

// Event is a job's process starting or ending, from a message launchd
// (pid 1) wrote to the unified log.
type Event struct {
	Time time.Time
	Kind string
	// Service is the job in its domain: "system/<label>",
	// "gui/<uid>/<label>" or "user/<uid>/<label>".
	Service string
	PID     int
	// For EventExit: the exit status, or the signal that ended the
	// process, and how long it ran when launchd says so.
	ExitCode *int
	Signal   string
	RanFor   time.Duration
}

// Domain returns the domain of the event's service ("system", "gui/501")
// and the job's label.
func (e Event) Domain() (domain, label string) {
	parts := strings.SplitN(e.Service, "/", 3)
	switch {
	case len(parts) == 2 && parts[0] == "system":
		return "system", parts[1]
	case len(parts) == 3 && (parts[0] == "gui" || parts[0] == "user"):
		return parts[0] + "/" + parts[1], parts[2]
	}
	return "", ""
}

// UID returns the uid of a gui/<uid> or user/<uid> domain.
func (e Event) UID() (uint32, bool) {
	d, _ := e.Domain()
	_, s, ok := strings.Cut(d, "/")
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 32)
	return uint32(n), err == nil
}

// logLine is the part of a `log show --style ndjson` record read.
type logLine struct {
	Timestamp        string `json:"timestamp"`
	ProcessID        int    `json:"processID"`
	ProcessImagePath string `json:"processImagePath"`
	EventMessage     string `json:"eventMessage"`
}

// timestampLayout is the format of the ndjson records' timestamps.
const timestampLayout = "2006-01-02 15:04:05.999999-0700"

var (
	// "[system/com.example.backup [4321]:] exited due to exit(1), ran for 52ms"
	// or the same without the brackets, as newer releases write it.
	serviceRe = regexp.MustCompile(`^\[?((?:system|gui/\d+|user/\d+)/[^\s\[\]]+)(?: \[(\d+)\])?:\]?\s+(.*)$`)
	spawnRe   = regexp.MustCompile(`(?i)\bspawned\b.*?\[(\d+)\]`)
	exitRe    = regexp.MustCompile(`exited due to exit\((-?\d+)\)`)
	signalRe  = regexp.MustCompile(`exited due to (SIG[A-Z0-9]+)`)
	codeRe    = regexp.MustCompile(`exited with (?:abnormal )?(?:exit )?code:? (-?\d+)`)
	ranForRe  = regexp.MustCompile(`ran for (\d+)ms`)
)

// ParseLog reads `log show --style ndjson` output and calls fn for every
// launchd message about a job starting or ending, in order. Only records
// of pid 1 are read: the unified log records the sending process itself,
// so another process cannot write a message that passes for launchd's.
// fn returns false to stop.
func ParseLog(r io.Reader, fn func(Event) bool) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 || line[0] != '{' || !bytes.Contains(line, []byte("exited")) && !bytes.Contains(line, []byte("spawned")) {
			continue
		}
		var l logLine
		if json.Unmarshal(line, &l) != nil {
			continue
		}
		ev, ok := parseRecord(l)
		if ok && !fn(ev) {
			return nil
		}
	}
	return sc.Err()
}

func parseRecord(l logLine) (Event, bool) {
	if l.ProcessID != 1 || (l.ProcessImagePath != "" && l.ProcessImagePath != "/sbin/launchd") {
		return Event{}, false
	}
	t, err := time.Parse(timestampLayout, l.Timestamp)
	if err != nil {
		return Event{}, false
	}
	m := serviceRe.FindStringSubmatch(strings.TrimSpace(l.EventMessage))
	if m == nil {
		return Event{}, false
	}
	ev := Event{Time: t, Service: m[1]}
	if m[2] != "" {
		ev.PID, _ = strconv.Atoi(m[2])
	}
	msg := m[3]
	switch {
	case strings.HasPrefix(msg, "exited "):
		ev.Kind = EventExit
		if c := exitRe.FindStringSubmatch(msg); c != nil {
			n, _ := strconv.Atoi(c[1])
			ev.ExitCode = &n
		} else if c := signalRe.FindStringSubmatch(msg); c != nil {
			ev.Signal = c[1]
			n := 128 + signalNumber(c[1])
			ev.ExitCode = &n
		} else if c := codeRe.FindStringSubmatch(msg); c != nil {
			n, _ := strconv.Atoi(c[1])
			ev.ExitCode = &n
		}
		if c := ranForRe.FindStringSubmatch(msg); c != nil {
			ms, _ := strconv.ParseInt(c[1], 10, 64)
			ev.RanFor = time.Duration(ms) * time.Millisecond
		}
	case spawnRe.MatchString(msg):
		ev.Kind = EventSpawn
		c := spawnRe.FindStringSubmatch(msg)
		ev.PID, _ = strconv.Atoi(c[1])
	default:
		return Event{}, false
	}
	if ev.PID <= 0 {
		return Event{}, false
	}
	if _, label := ev.Domain(); label == "" {
		return Event{}, false
	}
	return ev, true
}

// signalNumber is the number of a signal on macOS (1 when unknown, so
// that the run still counts as failed).
func signalNumber(name string) int {
	switch name {
	case "SIGHUP":
		return 1
	case "SIGINT":
		return 2
	case "SIGQUIT":
		return 3
	case "SIGILL":
		return 4
	case "SIGTRAP":
		return 5
	case "SIGABRT":
		return 6
	case "SIGFPE":
		return 8
	case "SIGKILL":
		return 9
	case "SIGBUS":
		return 10
	case "SIGSEGV":
		return 11
	case "SIGPIPE":
		return 13
	case "SIGALRM":
		return 14
	case "SIGTERM":
		return 15
	}
	return 1
}
