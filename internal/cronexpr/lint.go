package cronexpr

import (
	"encoding/json"
	"math/bits"
	"strconv"
	"strings"
	"time"
)

// Warning codes returned by Lint (docs/api.md lists them with their
// parameters). They are stable: the interface words them in each language.
const (
	// WarnReboot: @reboot runs when the machine starts; there is no
	// schedule to check and a run cannot be missed.
	WarnReboot = "reboot"
	// WarnDayOr: day of month and day of week are both restricted, and
	// cron runs the job when either matches. Params: day_of_month,
	// day_of_week (the fields as written).
	WarnDayOr = "dom_dow_or"
	// WarnStepTooLarge: a */step at least as large as its field's range
	// only ever matches the first value. Params: field, step, size, value.
	WarnStepTooLarge = "step_too_large"
	// WarnStepUneven: a */step that does not divide its field's range
	// restarts at each new hour, day, month… so the last interval of the
	// cycle is shorter. Params: field, step, size, last, gap.
	WarnStepUneven = "step_uneven"
	// WarnEveryMinute: every minute of fixed hours (`* 3 * * *` runs 60
	// times, not once). Params: hours, runs.
	WarnEveryMinute = "every_minute_in_hour"
	// WarnDateNever: the days and months never match (30 February).
	// Params: day_of_month, month.
	WarnDateNever = "date_never"
	// WarnDateLeapYear: only 29 February matches: once every four years.
	WarnDateLeapYear = "date_leap_year"
	// WarnDateSkipsMonths: the days do not exist in some of the months
	// (31 in a 30-day month). Params: months (numbers, 1 = January).
	WarnDateSkipsMonths = "date_skips_months"
	// WarnDSTSkipped and WarnDSTRepeated: a start falls in the hour that
	// the change to or from daylight-saving time skips or repeats in the
	// job's time zone. Params: time (HH:MM), date (YYYY-MM-DD, the next
	// such day), timezone.
	WarnDSTSkipped  = "dst_skipped"
	WarnDSTRepeated = "dst_repeated"
	// WarnOverlap: a run usually lasts longer than the interval between
	// two starts, so runs overlap. Params: median_seconds,
	// interval_seconds.
	WarnOverlap = "overlap"
)

// Warning is a possible mistake in a schedule. It never makes a schedule
// invalid: it is a hint.
type Warning struct {
	Code   string
	Params map[string]any
}

// MarshalJSON writes the code and the parameters in one flat object:
// {"code":"step_uneven","field":"minute",…}.
func (w Warning) MarshalJSON() ([]byte, error) {
	m := make(map[string]any, len(w.Params)+1)
	for k, v := range w.Params {
		m[k] = v
	}
	m["code"] = w.Code
	return json.Marshal(m)
}

// LintOptions is what Lint knows about the job besides its schedule.
type LintOptions struct {
	// Location is the time zone the schedule runs in (nil: UTC).
	Location *time.Location
	// Now is the start of the year searched for daylight-saving changes
	// and of the starts compared with Median (zero: the current time).
	Now time.Time
	// Median is the job's usual run duration; 0 when unknown, which
	// leaves out the overlap rule.
	Median time.Duration
}

// fieldInfo describes the five fields, in order.
var fieldInfo = []struct {
	name   string
	lo, hi int
}{
	{"minute", 0, 59}, {"hour", 0, 23}, {"day_of_month", 1, 31}, {"month", 1, 12}, {"day_of_week", 0, 6},
}

// daysIn is the number of days of each month (February in a common year).
var daysIn = [13]int{0, 31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}

// Lint returns the possible mistakes in a schedule, in a stable order. An
// expression that does not parse has none (it is reported elsewhere).
func Lint(expr string, o LintOptions) []Warning {
	s, err := Parse(expr)
	if err != nil {
		return nil
	}
	if s.reboot {
		return []Warning{{Code: WarnReboot}}
	}
	loc := o.Location
	if loc == nil {
		loc = time.UTC
	}
	now := o.Now
	if now.IsZero() {
		now = time.Now()
	}
	f := strings.Fields(expr)
	if m, ok := macros[strings.ToLower(strings.TrimSpace(expr))]; ok {
		f = strings.Fields(m)
	}
	var out []Warning
	if !s.domStar && !s.dowStar {
		out = append(out, Warning{Code: WarnDayOr, Params: map[string]any{"day_of_month": f[2], "day_of_week": f[4]}})
	}
	for i, fi := range fieldInfo {
		if w := lintStep(f[i], fi.name, fi.lo, fi.hi); w != nil {
			out = append(out, *w)
		}
	}
	if f[0] == "*" && !strings.ContainsAny(f[1], "*-/") {
		n := bits.OnesCount64(s.hour)
		out = append(out, Warning{Code: WarnEveryMinute, Params: map[string]any{"hours": n, "runs": 60 * n}})
	}
	if s.dowStar && !s.domStar {
		if w := s.lintDates(f[2], f[3]); w != nil {
			out = append(out, *w)
		}
	}
	if !strings.HasPrefix(f[1], "*") {
		out = append(out, s.lintDST(loc, now)...)
	}
	if o.Median > 0 {
		if w := s.lintOverlap(o.Median, now.In(loc)); w != nil {
			out = append(out, *w)
		}
	}
	return out
}

// lintStep checks the */step items of a field.
func lintStep(field, name string, lo, hi int) *Warning {
	size := hi - lo + 1
	for _, part := range strings.Split(field, ",") {
		rest, ok := strings.CutPrefix(part, "*/")
		if !ok {
			continue
		}
		step, err := strconv.Atoi(rest)
		if err != nil || step <= 1 {
			continue
		}
		if step >= size {
			return &Warning{Code: WarnStepTooLarge, Params: map[string]any{"field": name, "step": step, "size": size, "value": lo}}
		}
		if size%step != 0 {
			last := lo + (size-1)/step*step
			return &Warning{Code: WarnStepUneven, Params: map[string]any{"field": name, "step": step, "size": size, "last": last, "gap": size - (last - lo)}}
		}
	}
	return nil
}

// lintDates checks the days of the month against the months: some never
// have them.
func (s *Schedule) lintDates(domField, monthField string) *Warning {
	possible, leap := false, false
	var skipped []int
	for m := 1; m <= 12; m++ {
		if s.month&(1<<uint(m)) == 0 {
			continue
		}
		ok := false
		for d := 1; d <= daysIn[m]; d++ {
			if s.dom&(1<<uint(d)) != 0 {
				ok = true
				break
			}
		}
		if ok {
			possible = true
			continue
		}
		if m == 2 && s.dom&(1<<29) != 0 {
			leap = true
		}
		skipped = append(skipped, m)
	}
	switch {
	case !possible && leap:
		return &Warning{Code: WarnDateLeapYear}
	case !possible:
		return &Warning{Code: WarnDateNever, Params: map[string]any{"day_of_month": domField, "month": monthField}}
	case len(skipped) > 0:
		return &Warning{Code: WarnDateSkipsMonths, Params: map[string]any{"months": skipped}}
	}
	return nil
}

// lintDST looks for starts inside the next year's daylight-saving changes
// in loc: one warning for a skipped hour, one for a repeated one.
func (s *Schedule) lintDST(loc *time.Location, now time.Time) []Warning {
	var out []Warning
	seen := map[string]bool{}
	t := now.Truncate(time.Hour)
	for day := 0; day < 366 && len(seen) < 2; day++ {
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
		// Wall-clock window: from the change, in the old offset (a gap)
		// or the new one (a repeat), for the difference.
		code, start, length := WarnDSTSkipped, b.Add(time.Duration(oa)*time.Second), ob-oa
		if ob < oa {
			code, start, length = WarnDSTRepeated, b.Add(time.Duration(ob)*time.Second), oa-ob
		}
		if seen[code] {
			continue
		}
		start = start.UTC() // wall-clock fields, read without a zone
		for m := 0; m < length/60; m++ {
			w := start.Add(time.Duration(m) * time.Minute)
			if s.matchWall(w) {
				seen[code] = true
				out = append(out, Warning{Code: code, Params: map[string]any{
					"time": w.Format("15:04"), "date": w.Format("2006-01-02"), "timezone": loc.String(),
				}})
				break
			}
		}
	}
	return out
}

// matchWall reports whether the schedule matches the wall-clock fields of
// t, whatever its location.
func (s *Schedule) matchWall(t time.Time) bool {
	return s.month&(1<<uint(t.Month())) != 0 && s.matchDay(t.Day(), t.Weekday()) &&
		s.hour&(1<<uint(t.Hour())) != 0 && s.minute&(1<<uint(t.Minute())) != 0
}

// lintOverlap compares the usual run duration with the shortest interval
// between the next starts.
func (s *Schedule) lintOverlap(median time.Duration, now time.Time) *Warning {
	runs := s.NextN(now, 100)
	if len(runs) < 2 {
		return nil
	}
	gap := time.Duration(0)
	for i := 1; i < len(runs); i++ {
		if d := runs[i].Sub(runs[i-1]); gap == 0 || d < gap {
			gap = d
		}
	}
	if gap <= 0 || median <= gap {
		return nil
	}
	return &Warning{Code: WarnOverlap, Params: map[string]any{
		"median_seconds": int(median.Seconds()), "interval_seconds": int(gap.Seconds()),
	}}
}
