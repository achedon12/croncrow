// Package cronexpr parses classic 5-field cron expressions (Vixie cron,
// cronie, busybox flavours) and computes their next activation times. It
// also reads the go-cron syntax of Kubernetes CronJobs and Ofelia (an
// optional seconds field and "@every <duration>") with ParseExtended.
package cronexpr

import (
	"errors"
	"fmt"
	"math/bits"
	"strconv"
	"strings"
	"time"
)

// Schedule is a parsed cron expression.
type Schedule struct {
	expr    string
	second  uint64 // bits 0-59 (only bit 0 without a seconds field)
	minute  uint64 // bits 0-59
	hour    uint64 // bits 0-23
	dom     uint64 // bits 1-31
	month   uint64 // bits 1-12
	dow     uint64 // bits 0-6 (0 = Sunday)
	domStar bool
	dowStar bool
	reboot  bool
	every   time.Duration // @every: a fixed interval, not a calendar
	// What the expression is made of, for explaining it.
	macro   string   // the @-macro, lowercase, "" for fields
	zone    string   // the CRON_TZ= or TZ= prefix of the go-cron syntax
	seconds bool     // a leading seconds field
	fields  []string // the fields as written (a macro's, for one)
}

// ErrReboot is returned by Next for @reboot schedules, which have no
// calendar activation.
var ErrReboot = errors.New("cronexpr: @reboot has no calendar time")

var macros = map[string]string{
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
	"@monthly":  "0 0 1 * *",
	"@weekly":   "0 0 * * 0",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@hourly":   "0 * * * *",
}

var monthNames = map[string]int{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

var dayNames = map[string]int{
	"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6,
}

// IsMacro reports whether s is a known @-macro (including @reboot).
func IsMacro(s string) bool {
	s = strings.ToLower(s)
	_, ok := macros[s]
	return ok || s == "@reboot"
}

// Parse parses a 5-field expression or an @-macro.
func Parse(expr string) (*Schedule, error) {
	return parse(expr, false)
}

// ParseExtended parses the go-cron syntax that Kubernetes CronJobs and
// Ofelia use: everything Parse accepts, plus an optional leading seconds
// field (6 fields), "?" for an unrestricted day of month or week,
// "@every <duration>" (at least one second, rounded down to the second)
// and a leading "CRON_TZ=<zone>" or "TZ=<zone>", which is skipped (the
// caller handles the zone). A 5-field expression means exactly what it
// means for Parse.
func ParseExtended(expr string) (*Schedule, error) {
	return parse(expr, true)
}

func parse(expr string, extended bool) (*Schedule, error) {
	expr = strings.TrimSpace(expr)
	s := &Schedule{expr: expr, second: 1}
	// at is where expr starts in the expression as given (after a zone
	// prefix), for the positions of errors.
	at := 0
	if extended {
		if f := strings.Fields(expr); len(f) > 0 && (strings.HasPrefix(f[0], "CRON_TZ=") || strings.HasPrefix(f[0], "TZ=")) {
			s.zone = f[0][strings.IndexByte(f[0], '=')+1:]
			rest := strings.TrimSpace(strings.TrimPrefix(expr, f[0]))
			at = len(expr) - len(rest)
			expr = rest
		}
	}
	lower := strings.ToLower(expr)
	if lower == "@reboot" {
		s.reboot = true
		return s, nil
	}
	if rest, ok := strings.CutPrefix(lower, "@every "); ok && extended {
		d, err := time.ParseDuration(strings.TrimSpace(rest))
		if err != nil || d <= 0 {
			return nil, &ParseError{Code: ErrDuration, Position: at, Length: len(expr), Text: expr,
				msg: fmt.Sprintf("cronexpr: bad duration in %q", expr)}
		}
		s.every = max(d.Truncate(time.Second), time.Second)
		return s, nil
	}
	if m, ok := macros[lower]; ok {
		s.macro = lower
		expr = m
	} else if strings.HasPrefix(expr, "@") {
		return nil, &ParseError{Code: ErrMacro, Position: at, Length: len(expr), Text: expr,
			msg: fmt.Sprintf("cronexpr: unknown macro %q", expr)}
	}
	fields, starts := splitFields(expr)
	if s.macro != "" {
		// The fields of a macro are not in the expression as written.
		starts = make([]int, len(fields))
	} else {
		for i := range starts {
			starts[i] += at
		}
	}
	names := fieldNames[1:]
	if extended && len(fields) == 6 {
		s.seconds = true
		names = fieldNames
	}
	if len(fields) != len(names) {
		e := &ParseError{Code: ErrFields, Position: at, Length: len(expr), Text: expr, Got: len(fields)}
		if extended {
			e.msg = fmt.Sprintf("cronexpr: expected 5 or 6 fields, got %d in %q", len(fields), expr)
		} else {
			e.msg = fmt.Sprintf("cronexpr: expected 5 fields, got %d in %q", len(fields), expr)
		}
		return nil, e
	}
	s.fields = fields
	day := len(fields) - 3 // index of the day of month
	targets := []*uint64{&s.minute, &s.hour, &s.dom, &s.month, &s.dow}
	stars := []*bool{nil, nil, &s.domStar, nil, &s.dowStar}
	if s.seconds {
		targets = append([]*uint64{&s.second}, targets...)
		stars = append([]*bool{nil}, stars...)
	}
	for i, f := range fields {
		info := fieldNames[len(fieldNames)-len(fields)+i]
		if extended && f == "?" && (i == day || i == day+2) {
			// go-cron: "?" is "*" in the day fields.
			f = "*"
		}
		var names map[string]int
		switch info.name {
		case "month":
			names = monthNames
		case "day_of_week":
			names = dayNames
		}
		bits, star, err := parseField(f, info.lo, info.hi, names)
		if err != nil {
			err.Field = info.name
			err.Position += starts[i]
			err.msg = fmt.Sprintf("cronexpr: %s: %s", info.label, err.msg)
			return nil, err
		}
		*targets[i] = bits
		if stars[i] != nil {
			*stars[i] = star
		}
	}
	// 7 is Sunday too.
	if s.dow&(1<<7) != 0 {
		s.dow = (s.dow | 1) &^ (1 << 7)
	}
	return s, nil
}

// fieldNames describes the fields of an expression in order, the optional
// seconds first: the name of the API (lint warnings, explanations), the
// one of error messages and the range (7 is a Sunday too).
var fieldNames = []struct {
	name, label string
	lo, hi      int
}{
	{"second", "second", 0, 59}, {"minute", "minute", 0, 59}, {"hour", "hour", 0, 23},
	{"day_of_month", "day of month", 1, 31}, {"month", "month", 1, 12}, {"day_of_week", "day of week", 0, 7},
}

// splitFields splits s on white space like strings.Fields, with the byte
// offset of each field.
func splitFields(s string) ([]string, []int) {
	var fields []string
	var starts []int
	start := -1
	for i, r := range s {
		space := r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f'
		switch {
		case !space && start < 0:
			start = i
		case space && start >= 0:
			fields, starts = append(fields, s[start:i]), append(starts, start)
			start = -1
		}
	}
	if start >= 0 {
		fields, starts = append(fields, s[start:]), append(starts, start)
	}
	return fields, starts
}

// MustParse is Parse that panics on error, for tests and constants.
func MustParse(expr string) *Schedule {
	s, err := Parse(expr)
	if err != nil {
		panic(err)
	}
	return s
}

// String returns the original expression.
func (s *Schedule) String() string { return s.expr }

// IsReboot reports whether the schedule is @reboot.
func (s *Schedule) IsReboot() bool { return s.reboot }

// Canonical returns a form of the schedule that is the same for every
// expression with the same activations: "@daily" and "0 0 * * *", "mon"
// and "1", "*/15" and "0,15,30,45", whatever the spacing. The time zone
// prefix of the go-cron syntax is not part of it.
func (s *Schedule) Canonical() string {
	switch {
	case s.reboot:
		return "@reboot"
	case s.every > 0:
		return "@every " + s.every.String()
	}
	// The stars matter: two restricted day fields match either day.
	return fmt.Sprintf("%x %x %x %x %x %x %d", s.second, s.minute, s.hour, s.dom, s.month, s.dow, b2i(s.domStar)<<1|b2i(s.dowStar))
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Every returns the interval of an "@every" schedule, 0 for the others.
// Such a schedule has no calendar: its activations depend on when the
// scheduler started, so callers anchor them on a known run.
func (s *Schedule) Every() time.Duration { return s.every }

func parseField(f string, lo, hi int, names map[string]int) (uint64, bool, *ParseError) {
	var bits uint64
	star := false
	at := 0
	for _, part := range strings.Split(f, ",") {
		fail := func(code, format string, args ...any) (uint64, bool, *ParseError) {
			return 0, false, &ParseError{Code: code, Position: at, Length: len(part), Text: part, Min: lo, Max: hi, msg: fmt.Sprintf(format, args...)}
		}
		if part == "" {
			return fail(ErrEmptyItem, "empty list item in %q", f)
		}
		step := 1
		rng := part
		if i := strings.IndexByte(part, '/'); i >= 0 {
			rng = part[:i]
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n <= 0 {
				return fail(ErrStep, "bad step in %q", part)
			}
			step = n
		}
		var from, to int
		switch {
		case rng == "*":
			from, to = lo, hi
			if step == 1 {
				star = true
			}
			if hi == 7 { // day of week: * means 0-6
				to = 6
			}
		case strings.Contains(rng, "-"):
			a, b, _ := strings.Cut(rng, "-")
			var ok bool
			if from, ok = value(a, names); !ok {
				return fail(ErrValue, "bad value %q", a)
			}
			if to, ok = value(b, names); !ok {
				return fail(ErrValue, "bad value %q", b)
			}
		default:
			v, ok := value(rng, names)
			if !ok {
				return fail(ErrValue, "bad value %q", rng)
			}
			from = v
			to = v
			if strings.Contains(part, "/") {
				to = hi
			}
		}
		if from < lo || to > hi || from > to {
			return fail(ErrRange, "value out of range in %q (%d-%d)", part, lo, hi)
		}
		for v := from; v <= to; v += step {
			bits |= 1 << uint(v)
		}
		at += len(part) + 1
	}
	return bits, star, nil
}

func value(s string, names map[string]int) (int, bool) {
	if names != nil {
		if v, ok := names[strings.ToLower(s)]; ok {
			return v, true
		}
	}
	v, err := strconv.Atoi(s)
	return v, err == nil
}

func (s *Schedule) dayMatches(t time.Time) bool {
	return s.matchDay(t.Day(), t.Weekday())
}

func (s *Schedule) matchDay(day int, wd time.Weekday) bool {
	domOK := s.dom&(1<<uint(day)) != 0
	dowOK := s.dow&(1<<uint(wd)) != 0
	// Vixie cron: when both fields are restricted, either may match.
	if !s.domStar && !s.dowStar {
		return domOK || dowOK
	}
	return domOK && dowOK
}

// Next returns the first activation strictly after t, in t's location.
// It returns the zero time for @reboot or when nothing matches within
// five years (e.g. "0 0 30 2 *"). For "@every", it is t plus the
// interval, on a whole second.
func (s *Schedule) Next(t time.Time) time.Time {
	if s.reboot {
		return time.Time{}
	}
	if s.every > 0 {
		return t.Truncate(time.Second).Add(s.every)
	}
	loc := t.Location()
	t = t.Truncate(time.Second).Add(time.Second)
	limit := t.AddDate(5, 0, 0)
	for t.Before(limit) {
		if s.month&(1<<uint(t.Month())) == 0 {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, loc)
			continue
		}
		if !s.dayMatches(t) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc)
			continue
		}
		if s.hour&(1<<uint(t.Hour())) == 0 {
			next := time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, loc)
			if !next.After(t) { // DST fall-back repeats an hour
				next = t.Add(time.Hour).Truncate(time.Hour)
			}
			t = next
			continue
		}
		if s.minute&(1<<uint(t.Minute())) == 0 {
			t = t.Truncate(time.Minute).Add(time.Minute)
			continue
		}
		// The first allowed second from this one on, else the next minute.
		left := s.second >> uint(t.Second()) << uint(t.Second())
		if left == 0 {
			t = t.Truncate(time.Minute).Add(time.Minute)
			continue
		}
		return t.Truncate(time.Minute).Add(time.Duration(bits.TrailingZeros64(left)) * time.Second)
	}
	return time.Time{}
}

// NextN returns up to n activations after t.
func (s *Schedule) NextN(t time.Time, n int) []time.Time {
	out := make([]time.Time, 0, n)
	for len(out) < n {
		t = s.Next(t)
		if t.IsZero() {
			break
		}
		out = append(out, t)
	}
	return out
}

// Between returns the activations in (from, to], capped at max entries.
func (s *Schedule) Between(from, to time.Time, max int) []time.Time {
	var out []time.Time
	t := from
	for len(out) < max {
		t = s.Next(t)
		if t.IsZero() || t.After(to) {
			break
		}
		out = append(out, t)
	}
	return out
}
