package cronexpr

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestParseErrorPositions(t *testing.T) {
	cases := []struct {
		expr     string
		extended bool
		want     ParseError
	}{
		{"0 61 * * *", false, ParseError{Code: ErrRange, Field: "hour", Position: 2, Length: 2, Text: "61", Min: 0, Max: 23}},
		{"  */5 1,,2 * * *", false, ParseError{Code: ErrEmptyItem, Field: "hour", Position: 6, Length: 0, Text: "", Min: 0, Max: 23}},
		{"0 0 1,40 * *", false, ParseError{Code: ErrRange, Field: "day_of_month", Position: 6, Length: 2, Text: "40", Min: 1, Max: 31}},
		{"*/0 * * * *", false, ParseError{Code: ErrStep, Field: "minute", Position: 0, Length: 3, Text: "*/0", Min: 0, Max: 59}},
		{"0 0 * * mon-xyz", false, ParseError{Code: ErrValue, Field: "day_of_week", Position: 8, Length: 7, Text: "mon-xyz", Min: 0, Max: 7}},
		{"0 0 * 13 *", false, ParseError{Code: ErrRange, Field: "month", Position: 6, Length: 2, Text: "13", Min: 1, Max: 12}},
		{"* * * *", false, ParseError{Code: ErrFields, Position: 0, Length: 7, Text: "* * * *", Got: 4}},
		{"0 * * * * *", false, ParseError{Code: ErrFields, Position: 0, Length: 11, Text: "0 * * * * *", Got: 6}},
		{"@sometimes", false, ParseError{Code: ErrMacro, Position: 0, Length: 10, Text: "@sometimes"}},
		{"@every 1h", false, ParseError{Code: ErrMacro, Position: 0, Length: 9, Text: "@every 1h"}},
		{"@every x", true, ParseError{Code: ErrDuration, Position: 0, Length: 8, Text: "@every x"}},
		{"CRON_TZ=UTC 0 x * * *", true, ParseError{Code: ErrValue, Field: "hour", Position: 14, Length: 1, Text: "x", Min: 0, Max: 23}},
		{"60 0 * * * *", true, ParseError{Code: ErrRange, Field: "second", Position: 0, Length: 2, Text: "60", Min: 0, Max: 59}},
		{"* * * * * * *", true, ParseError{Code: ErrFields, Position: 0, Length: 13, Text: "* * * * * * *", Got: 7}},
	}
	for _, c := range cases {
		var err error
		if c.extended {
			_, err = ParseExtended(c.expr)
		} else {
			_, err = Parse(c.expr)
		}
		var pe *ParseError
		if !errors.As(err, &pe) {
			t.Errorf("%q: error %v, want a ParseError", c.expr, err)
			continue
		}
		got := *pe
		got.msg = ""
		if got != c.want {
			t.Errorf("%q: %+v, want %+v", c.expr, got, c.want)
		}
	}
	// The messages stay the ones of the logs and of the existing callers.
	_, err := Parse("60 * * * *")
	if err == nil || err.Error() != `cronexpr: minute: value out of range in "60" (0-59)` {
		t.Fatalf("message = %v", err)
	}
}

func TestFields(t *testing.T) {
	s := MustParse("*/15 9-17 * * mon-fri")
	got := s.Fields()
	if len(got) != 5 || s.HasSeconds() || s.Macro() != "" {
		t.Fatalf("fields = %+v", got)
	}
	want := []Field{
		{Name: "minute", Text: "*/15", Values: []int{0, 15, 30, 45}},
		{Name: "hour", Text: "9-17", Values: []int{9, 10, 11, 12, 13, 14, 15, 16, 17}},
		{Name: "day_of_month", Text: "*", All: true},
		{Name: "month", Text: "*", All: true},
		{Name: "day_of_week", Text: "mon-fri", Values: []int{1, 2, 3, 4, 5}},
	}
	for i, w := range want {
		g := got[i]
		if g.Name != w.Name || g.Text != w.Text || g.All != w.All || (w.Values != nil && !slices.Equal(g.Values, w.Values)) {
			t.Errorf("field %d = %+v, want %+v", i, g, w)
		}
	}
	if n := len(got[2].Values); n != 31 {
		t.Errorf("day of month * has %d values", n)
	}

	daily := MustParse("@DAILY")
	if daily.Macro() != "@daily" || fmt.Sprint(fieldTexts(daily)) != "[0 0 * * *]" {
		t.Errorf("@daily: %q %v", daily.Macro(), fieldTexts(daily))
	}
	if f := MustParse("0 0 * * 7").Fields()[4]; !slices.Equal(f.Values, []int{0}) || f.All {
		t.Errorf("7 is Sunday: %+v", f)
	}
	if f := MustParse("0 0 * * 0-7").Fields()[4]; !f.All || len(f.Values) != 7 {
		t.Errorf("0-7 is the whole week: %+v", f)
	}

	ext := mustExtended(t, "CRON_TZ=Europe/Paris */10 0 * * * ?")
	fs := ext.Fields()
	if !ext.HasSeconds() || ext.Zone() != "Europe/Paris" || len(fs) != 6 || fs[0].Name != "second" ||
		!slices.Equal(fs[0].Values, []int{0, 10, 20, 30, 40, 50}) || fs[5].Text != "?" || !fs[5].All {
		t.Errorf("extended: zone %q, fields %+v", ext.Zone(), fs)
	}
	for _, expr := range []string{"@reboot", "@every 5m"} {
		if f := mustExtended(t, expr).Fields(); f != nil {
			t.Errorf("%s has fields %+v", expr, f)
		}
	}
}

func fieldTexts(s *Schedule) []string {
	var out []string
	for _, f := range s.Fields() {
		out = append(out, f.Text)
	}
	return out
}

func TestDSTChanges(t *testing.T) {
	paris, ny := mustLoc(t, "Europe/Paris"), mustLoc(t, "America/New_York")
	from := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

	// Paris: 02:00 → 03:00 on 28 March, 03:00 → 02:00 on 31 October.
	got := MustParse("30 2 * * *").DSTChanges(paris, from, 366)
	if len(got) != 2 {
		t.Fatalf("Paris 02:30: %+v", got)
	}
	spring, autumn := got[0], got[1]
	if !spring.Forward() || !spring.At.Equal(time.Date(2027, 3, 28, 1, 0, 0, 0, time.UTC)) ||
		spring.OffsetBefore != 3600 || spring.OffsetAfter != 7200 || fmt.Sprint(spring.Skipped) != "[02:30]" || spring.SkippedCount != 1 {
		t.Errorf("spring = %+v", spring)
	}
	// The repeated 02:30 runs once, at the second one (in winter time).
	if autumn.Forward() || autumn.TwiceCount != 0 || autumn.OnceCount != 1 ||
		!autumn.Once[0].Equal(time.Date(2027, 10, 31, 1, 30, 0, 0, time.UTC)) {
		t.Errorf("autumn = %+v", autumn)
	}

	// New York: 02:00 → 03:00 on 14 March, 02:00 → 01:00 on 7 November.
	got = MustParse("30 1 * * *").DSTChanges(ny, from, 366)
	if len(got) != 1 || got[0].Forward() || fmt.Sprint(got[0].Twice) != "[01:30]" || got[0].TwiceCount != 1 || got[0].OnceCount != 0 {
		t.Fatalf("New York 01:30: %+v", got)
	}
	got = MustParse("*/30 * * * *").DSTChanges(ny, from, 366)
	if len(got) != 2 || fmt.Sprint(got[0].Skipped) != "[02:00 02:30]" || fmt.Sprint(got[1].Twice) != "[01:00 01:30]" {
		t.Fatalf("New York */30: %+v", got)
	}
	got = MustParse("* * * * *").DSTChanges(ny, from, 366)
	if len(got) != 2 || got[0].SkippedCount != 60 || len(got[0].Skipped) != dstListMax || got[1].TwiceCount != 60 || len(got[1].Twice) != dstListMax {
		t.Fatalf("New York every minute: %+v", got)
	}

	// Seconds count one by one.
	got = mustExtended(t, "*/20 30 2 * * *").DSTChanges(paris, from, 366)
	if len(got) == 0 || fmt.Sprint(got[0].Skipped) != "[02:30:00 02:30:20 02:30:40]" || got[0].SkippedCount != 3 {
		t.Fatalf("seconds: %+v", got)
	}

	// Nothing to say: out of the changes, in UTC, without a calendar, or
	// past the window.
	for _, c := range []struct {
		expr string
		loc  *time.Location
		days int
	}{
		{"0 12 * * *", paris, 366}, {"30 2 * * *", time.UTC, 366}, {"@reboot", paris, 366},
		{"@every 30m", paris, 366}, {"30 2 * * *", paris, 30}, {"30 2 * 1-2 *", paris, 366},
	} {
		if got := mustExtended(t, c.expr).DSTChanges(c.loc, from, c.days); len(got) != 0 {
			t.Errorf("%s in %s: %+v", c.expr, c.loc, got)
		}
	}
}

// TestDSTChangesMatchNext checks the notes against the runs Next gives on
// the days of the changes: skipped times never run, the times said twice
// run twice, the others once.
func TestDSTChangesMatchNext(t *testing.T) {
	from := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, zone := range []string{"Europe/Paris", "America/New_York", "Australia/Lord_Howe"} {
		loc := mustLoc(t, zone)
		for _, expr := range []string{"30 2 * * *", "0 2 * * *", "30 1 * * *", "*/20 1-3 * * *", "*/7 * * * *", "0,45 0-4 * * *", "15 2 * * 0"} {
			s := MustParse(expr)
			for _, c := range s.DSTChanges(loc, from, 366) {
				counts := map[string]int{}
				for _, r := range s.Between(c.At.Add(-6*time.Hour).In(loc), c.At.Add(6*time.Hour), 1000) {
					counts[r.In(loc).Format("15:04")]++
				}
				for _, w := range c.Skipped {
					if counts[w] != 0 {
						t.Errorf("%s %q %v: %s said skipped, runs %d times", zone, expr, c.At, w, counts[w])
					}
				}
				for _, w := range c.Twice {
					if counts[w] != 2 {
						t.Errorf("%s %q %v: %s said twice, runs %d times", zone, expr, c.At, w, counts[w])
					}
				}
				for _, r := range c.Once {
					if w := r.In(loc).Format("15:04"); counts[w] != 1 {
						t.Errorf("%s %q %v: %s said once, runs %d times", zone, expr, c.At, w, counts[w])
					}
				}
			}
		}
	}
}
