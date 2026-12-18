// Package cronexpr parses classic 5-field cron expressions (Vixie cron,
// cronie, busybox flavours) and computes their next activation times.
package cronexpr

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Schedule is a parsed cron expression.
type Schedule struct {
	expr    string
	minute  uint64 // bits 0-59
	hour    uint64 // bits 0-23
	dom     uint64 // bits 1-31
	month   uint64 // bits 1-12
	dow     uint64 // bits 0-6 (0 = Sunday)
	domStar bool
	dowStar bool
	reboot  bool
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
	expr = strings.TrimSpace(expr)
	s := &Schedule{expr: expr}
	lower := strings.ToLower(expr)
	if lower == "@reboot" {
		s.reboot = true
		return s, nil
	}
	if m, ok := macros[lower]; ok {
		expr = m
	} else if strings.HasPrefix(expr, "@") {
		return nil, fmt.Errorf("cronexpr: unknown macro %q", expr)
	}
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cronexpr: expected 5 fields, got %d in %q", len(fields), expr)
	}
	var err error
	if s.minute, _, err = parseField(fields[0], 0, 59, nil); err != nil {
		return nil, fmt.Errorf("cronexpr: minute: %w", err)
	}
	if s.hour, _, err = parseField(fields[1], 0, 23, nil); err != nil {
		return nil, fmt.Errorf("cronexpr: hour: %w", err)
	}
	if s.dom, s.domStar, err = parseField(fields[2], 1, 31, nil); err != nil {
		return nil, fmt.Errorf("cronexpr: day of month: %w", err)
	}
	if s.month, _, err = parseField(fields[3], 1, 12, monthNames); err != nil {
		return nil, fmt.Errorf("cronexpr: month: %w", err)
	}
	if s.dow, s.dowStar, err = parseField(fields[4], 0, 7, dayNames); err != nil {
		return nil, fmt.Errorf("cronexpr: day of week: %w", err)
	}
	// 7 is Sunday too.
	if s.dow&(1<<7) != 0 {
		s.dow = (s.dow | 1) &^ (1 << 7)
	}
	return s, nil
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

func parseField(f string, lo, hi int, names map[string]int) (uint64, bool, error) {
	var bits uint64
	star := false
	for _, part := range strings.Split(f, ",") {
		if part == "" {
			return 0, false, fmt.Errorf("empty list item in %q", f)
		}
		step := 1
		rng := part
		if i := strings.IndexByte(part, '/'); i >= 0 {
			rng = part[:i]
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n <= 0 {
				return 0, false, fmt.Errorf("bad step in %q", part)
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
			var err error
			if from, err = value(a, names); err != nil {
				return 0, false, err
			}
			if to, err = value(b, names); err != nil {
				return 0, false, err
			}
		default:
			v, err := value(rng, names)
			if err != nil {
				return 0, false, err
			}
			from = v
			to = v
			if strings.Contains(part, "/") {
				to = hi
			}
		}
		if from < lo || to > hi || from > to {
			return 0, false, fmt.Errorf("value out of range in %q (%d-%d)", part, lo, hi)
		}
		for v := from; v <= to; v += step {
			bits |= 1 << uint(v)
		}
	}
	return bits, star, nil
}

func value(s string, names map[string]int) (int, error) {
	if names != nil {
		if v, ok := names[strings.ToLower(s)]; ok {
			return v, nil
		}
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("bad value %q", s)
	}
	return v, nil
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
// five years (e.g. "0 0 30 2 *").
func (s *Schedule) Next(t time.Time) time.Time {
	if s.reboot {
		return time.Time{}
	}
	loc := t.Location()
	t = t.Truncate(time.Minute).Add(time.Minute)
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
			t = t.Add(time.Minute)
			continue
		}
		return t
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
