// Package journal turns systemd journal entries and classic syslog lines
// into job run events: cron start lines (Debian cron, cronie, busybox),
// run-parts and anacron progress, and systemd unit lifecycles.
package journal

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Entry is the subset of a log record Croncrow needs.
type Entry struct {
	ID         string // journal cursor, or a hash of the syslog line
	Time       time.Time
	Identifier string // SYSLOG_IDENTIFIER / syslog tag (client supplied)
	PID        string // _PID for journal entries (trusted), syslog tag pid otherwise
	Message    string
	// Journal-only fields.
	Unit        string // UNIT / USER_UNIT: unit a PID 1 message is about
	SystemdUnit string // _SYSTEMD_UNIT: unit that produced the message
	MessageID   string
	ExitCode    string // EXIT_CODE, e.g. "exited", "killed"
	ExitStatus  string // EXIT_STATUS
	UnitResult  string // UNIT_RESULT
	JobResult   string // JOB_RESULT

	// Trusted is true for journal entries, whose underscore fields are
	// set by journald itself and cannot be forged by the logging process.
	// Plain syslog lines are never trusted: any local user can write one
	// with logger(1).
	Trusted   bool
	UID       string // _UID
	Comm      string // _COMM
	Transport string // _TRANSPORT
}

// Well-known systemd catalog message ids.
const (
	msgUnitStarting    = "7d4958e842da4a758f6c1cdc7b36dcc5"
	msgUnitStarted     = "39f53479d3a045ac8e11786248231fbf"
	msgUnitProcessExit = "98e322203f7a4ed290d09fe03c09fe15"
	msgUnitSuccess     = "7ad2d189f7e94e70a38c781354912448"
	msgUnitFailed      = "d9b373ed55a64feb8242e02dbe79a49c"
	msgUnitResult      = "be02cf6855d2428ba40df7e9d022f03d"
)

// ParseJournalJSON parses one line of `journalctl -o json`.
func ParseJournalJSON(line []byte) (Entry, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(line, &raw); err != nil {
		return Entry{}, err
	}
	get := func(k string) string { return fieldString(raw[k]) }
	e := Entry{
		ID:          get("__CURSOR"),
		Identifier:  get("SYSLOG_IDENTIFIER"),
		PID:         get("_PID"),
		Message:     get("MESSAGE"),
		Unit:        get("UNIT"),
		SystemdUnit: get("_SYSTEMD_UNIT"),
		MessageID:   get("MESSAGE_ID"),
		ExitCode:    get("EXIT_CODE"),
		ExitStatus:  get("EXIT_STATUS"),
		UnitResult:  get("UNIT_RESULT"),
		JobResult:   get("JOB_RESULT"),
		Trusted:     true,
		UID:         get("_UID"),
		Comm:        get("_COMM"),
		Transport:   get("_TRANSPORT"),
	}
	if e.Unit == "" {
		e.Unit = get("USER_UNIT")
	}
	us, err := strconv.ParseInt(get("__REALTIME_TIMESTAMP"), 10, 64)
	if err != nil {
		return Entry{}, fmt.Errorf("journal entry without timestamp")
	}
	e.Time = time.UnixMicro(us).UTC()
	return e, nil
}

// fieldString decodes a journal field: a string, an array of bytes (for
// non UTF-8 data), or null.
func fieldString(v json.RawMessage) string {
	if len(v) == 0 || string(v) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(v, &s); err == nil {
		return s
	}
	var b []byte
	var ints []int
	if err := json.Unmarshal(v, &ints); err == nil {
		b = make([]byte, len(ints))
		for i, n := range ints {
			b[i] = byte(n)
		}
		return string(b)
	}
	return ""
}

// ReadJournal parses a `journalctl -o json` stream, calling fn for each
// entry. Lines that fail to parse are skipped.
//
// fn returns false to stop reading.
func ReadJournal(r io.Reader, fn func(Entry) bool) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		e, err := ParseJournalJSON(line)
		if err != nil {
			continue
		}
		if !fn(e) {
			return nil
		}
	}
	return sc.Err()
}

var syslogRe = regexp.MustCompile(`^(?:([A-Z][a-z]{2}\s+\d{1,2} \d{2}:\d{2}:\d{2})|(\d{4}-\d{2}-\d{2}T\S+))\s+(\S+)\s+([^\s\[:]+)(?:\[(\d+)\])?:\s?(.*)$`)

// ParseSyslogLine parses a syslog line into an untrusted Entry. Syslog
// input cannot be authenticated: the tag and pid are chosen by whoever
// wrote the line, so runs read from syslog files are best effort and can be
// forged by local users. The journal is preferred whenever it exists.
//
// ParseSyslogLine parses a traditional (RFC 3164) or high precision
// (RFC 3339) syslog line. Traditional timestamps have no year: the one
// that puts the line closest before now is chosen.
func ParseSyslogLine(line string, now time.Time, loc *time.Location) (Entry, bool) {
	m := syslogRe.FindStringSubmatch(line)
	if m == nil {
		return Entry{}, false
	}
	var t time.Time
	if m[1] != "" {
		parsed, err := time.ParseInLocation("Jan _2 15:04:05", strings.Join(strings.Fields(m[1]), " "), loc)
		if err != nil {
			parsed, err = time.ParseInLocation("Jan 2 15:04:05", strings.Join(strings.Fields(m[1]), " "), loc)
			if err != nil {
				return Entry{}, false
			}
		}
		t = time.Date(now.Year(), parsed.Month(), parsed.Day(), parsed.Hour(), parsed.Minute(), parsed.Second(), 0, loc)
		if t.After(now.Add(24 * time.Hour)) {
			t = t.AddDate(-1, 0, 0)
		}
	} else {
		parsed, err := time.Parse(time.RFC3339Nano, m[2])
		if err != nil {
			return Entry{}, false
		}
		t = parsed
	}
	return Entry{
		ID:         lineID(line),
		Time:       t.UTC(),
		Identifier: m[4],
		PID:        m[5],
		Message:    m[6],
	}, true
}

func lineID(line string) string {
	// FNV-1a 64: stable, cheap, good enough to tell lines apart.
	var h uint64 = 14695981039346656037
	for i := 0; i < len(line); i++ {
		h ^= uint64(line[i])
		h *= 1099511628211
	}
	return "s" + strconv.FormatUint(h, 36)
}
