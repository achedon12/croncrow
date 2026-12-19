package cronexpr

import (
	"math/bits"
	"time"
)

// Parse error codes (ParseError.Code). They are stable: the interface
// words them in each language.
const (
	// ErrFields: not 5 fields (or 6 with ParseExtended). Got is the count.
	ErrFields = "fields"
	// ErrMacro: an @-word that is not a known macro.
	ErrMacro = "macro"
	// ErrDuration: "@every" with a duration that does not parse or is not
	// positive.
	ErrDuration = "duration"
	// ErrEmptyItem: an empty item in a list ("1,,2").
	ErrEmptyItem = "empty_item"
	// ErrStep: a step that is not a positive number ("*/0").
	ErrStep = "step"
	// ErrValue: neither a number nor a name the field knows.
	ErrValue = "value"
	// ErrRange: a value outside the field's range (Min to Max), or a
	// range that ends before it starts.
	ErrRange = "range"
)

// ParseError is why an expression does not parse, and where.
type ParseError struct {
	Code string
	// Field is the field at fault ("minute", "day_of_week"…, as in lint
	// warnings), "" for the expression as a whole.
	Field string
	// Position and Length locate Text, the faulty part, in bytes in the
	// expression with its surrounding spaces trimmed.
	Position, Length int
	Text             string
	// Min and Max are the field's range.
	Min, Max int
	// Got is the number of fields, for ErrFields.
	Got int
	msg string
}

func (e *ParseError) Error() string { return e.msg }

// Macro returns the @-macro the expression is ("@daily"), lowercase, or
// "" ("@every" and "@reboot" are not macros of a calendar).
func (s *Schedule) Macro() string { return s.macro }

// Zone returns the zone of a "CRON_TZ=" or "TZ=" prefix (ParseExtended),
// or "".
func (s *Schedule) Zone() string { return s.zone }

// HasSeconds reports whether the expression has a seconds field.
func (s *Schedule) HasSeconds() bool { return s.seconds }

// Field is one field of a calendar schedule, explained.
type Field struct {
	// Name is "second", "minute", "hour", "day_of_month", "month" or
	// "day_of_week".
	Name string `json:"name"`
	// Text is the field as written (a macro's, for one).
	Text string `json:"text"`
	// Values lists the values that match, in order (0 = Sunday).
	Values []int `json:"values"`
	// All is true when every value of the field matches.
	All bool `json:"all"`
}

// Fields returns the fields of a calendar schedule (5, or 6 with seconds),
// nil for @reboot and "@every".
func (s *Schedule) Fields() []Field {
	if len(s.fields) == 0 {
		return nil
	}
	sets := []uint64{s.minute, s.hour, s.dom, s.month, s.dow}
	if s.seconds {
		sets = append([]uint64{s.second}, sets...)
	}
	out := make([]Field, len(s.fields))
	for i, text := range s.fields {
		info := fieldNames[len(fieldNames)-len(s.fields)+i]
		hi := info.hi
		if info.name == "day_of_week" { // 7 is folded into 0
			hi = 6
		}
		f := Field{Name: info.name, Text: text, Values: []int{}, All: true}
		for v := info.lo; v <= hi; v++ {
			if sets[i]&(1<<uint(v)) != 0 {
				f.Values = append(f.Values, v)
			} else {
				f.All = false
			}
		}
		out[i] = f
	}
	return out
}

// zoneChange is a change of UTC offset in a time zone.
type zoneChange struct {
	at            time.Time // the first instant with the new offset, to the minute
	before, after int       // offsets in seconds
}

// zoneChanges returns the changes of offset of loc in the days after
// from (from rounded down to the hour), in order.
func zoneChanges(loc *time.Location, from time.Time, days int) []zoneChange {
	var out []zoneChange
	t := from.Truncate(time.Hour)
	for day := 0; day < days; day++ {
		a, b := t.Add(time.Duration(day)*24*time.Hour), t.Add(time.Duration(day+1)*24*time.Hour)
		_, oa := a.In(loc).Zone()
		_, ob := b.In(loc).Zone()
		if oa == ob {
			continue
		}
		// The change happens in (a, b]: find its minute.
		for b.Sub(a) > time.Minute {
			mid := a.Add(b.Sub(a) / 2).Truncate(time.Minute)
			if _, om := mid.In(loc).Zone(); om == oa {
				a = mid
			} else {
				b = mid
			}
		}
		out = append(out, zoneChange{at: b, before: oa, after: ob})
	}
	return out
}

// DSTChange is a change of a time zone's offset (to or from daylight-saving
// time) and what it does to a schedule's runs, as Next computes them.
type DSTChange struct {
	// At is the instant of the change.
	At time.Time
	// OffsetBefore and OffsetAfter are the UTC offsets, in seconds. The
	// clocks go forward when OffsetAfter is larger: a stretch of
	// wall-clock time is skipped. Else a stretch happens twice.
	OffsetBefore, OffsetAfter int
	// Skipped lists the wall-clock times ("15:04", "15:04:05" with a
	// seconds field) the schedule names in the skipped stretch: no run
	// happens at them that day. SkippedCount counts them all.
	Skipped      []string
	SkippedCount int
	// Twice lists the wall-clock times of the repeated stretch at which
	// the schedule runs twice, once at each offset. TwiceCount counts
	// them all.
	Twice      []string
	TwiceCount int
	// Once lists the runs of the repeated stretch that happen only once,
	// at one of the two offsets. OnceCount counts them all.
	Once      []time.Time
	OnceCount int
}

// Forward reports whether the clocks go forward (a skipped stretch).
func (c DSTChange) Forward() bool { return c.OffsetAfter > c.OffsetBefore }

// dstListMax caps the lists of a DSTChange; the counts are complete.
const dstListMax = 10

// dstChangesMax caps the changes DSTChanges looks at: zones change twice
// a year at most, but a few have had more.
const dstChangesMax = 4

// DSTChanges returns the offset changes of loc in the days after from
// that touch the schedule's runs: runs skipped, run twice, or run once in
// a repeated stretch. None for @reboot and "@every" (a fixed interval).
// The work is bounded: a few changes, a few hours of runs around each.
func (s *Schedule) DSTChanges(loc *time.Location, from time.Time, days int) []DSTChange {
	if s.reboot || s.every > 0 {
		return nil
	}
	changes := zoneChanges(loc, from, days)
	if len(changes) > dstChangesMax {
		changes = changes[:dstChangesMax]
	}
	var out []DSTChange
	for _, zc := range changes {
		c := DSTChange{At: zc.at, OffsetBefore: zc.before, OffsetAfter: zc.after}
		if c.Forward() {
			s.skippedRuns(&c)
		} else {
			s.repeatedRuns(&c, loc)
		}
		if c.SkippedCount+c.TwiceCount+c.OnceCount > 0 {
			out = append(out, c)
		}
	}
	return out
}

// wallFormat is how DSTChange writes a wall-clock time.
func (s *Schedule) wallFormat() string {
	if s.seconds {
		return "15:04:05"
	}
	return "15:04"
}

// skippedRuns fills the times the schedule names in the stretch the clocks
// skip: they do not exist that day.
func (s *Schedule) skippedRuns(c *DSTChange) {
	// Wall-clock fields, read without a zone: the stretch starts at the
	// change in the old offset.
	start := c.At.Add(time.Duration(c.OffsetBefore) * time.Second).UTC()
	perMinute := bits.OnesCount64(s.second)
	for m := 0; m < (c.OffsetAfter-c.OffsetBefore)/60; m++ {
		w := start.Add(time.Duration(m) * time.Minute)
		if !s.matchWall(w) {
			continue
		}
		for sec := 0; sec < 60 && len(c.Skipped) < dstListMax; sec++ {
			if s.second&(1<<uint(sec)) != 0 {
				c.Skipped = append(c.Skipped, w.Add(time.Duration(sec)*time.Second).Format(s.wallFormat()))
			}
		}
		c.SkippedCount += perMinute
	}
}

// repeatedRuns walks Next through the stretch the clocks repeat, from a
// while before it, and sorts its runs into those at a wall-clock time seen
// twice and those seen once.
func (s *Schedule) repeatedRuns(c *DSTChange, loc *time.Location) {
	length := time.Duration(c.OffsetBefore-c.OffsetAfter) * time.Second
	first, end := c.At.Add(-length), c.At.Add(length)
	seen := map[string][]time.Time{}
	var order []string
	// Every second for a few hours at most: a bounded walk.
	t := first.Add(-2 * time.Hour).In(loc)
	for range 6 * 3600 {
		t = s.Next(t)
		if t.IsZero() || !t.Before(end) {
			break
		}
		if t.Before(first) {
			continue
		}
		key := t.Format(s.wallFormat())
		if seen[key] == nil {
			order = append(order, key)
		}
		seen[key] = append(seen[key], t)
	}
	for _, key := range order {
		if runs := seen[key]; len(runs) > 1 {
			if len(c.Twice) < dstListMax {
				c.Twice = append(c.Twice, key)
			}
			c.TwiceCount++
		} else {
			if len(c.Once) < dstListMax {
				c.Once = append(c.Once, runs[0])
			}
			c.OnceCount++
		}
	}
}
