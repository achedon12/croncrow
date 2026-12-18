package cronexpr

import (
	"testing"
	"time"
)

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	return loc
}

func TestParseErrors(t *testing.T) {
	bad := []string{
		"", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *", "* * 0 * *",
		"* * * 13 *", "* * * * 8", "*/0 * * * *", "5-1 * * * *", "@sometimes",
		"a * * * *", "1,,2 * * * *",
	}
	for _, expr := range bad {
		if _, err := Parse(expr); err == nil {
			t.Errorf("Parse(%q) succeeded, want error", expr)
		}
	}
}

func TestNext(t *testing.T) {
	utc := time.UTC
	base := time.Date(2026, 12, 18, 10, 17, 30, 0, utc) // Friday
	cases := []struct {
		expr string
		want time.Time
	}{
		{"* * * * *", time.Date(2026, 12, 18, 10, 18, 0, 0, utc)},
		{"*/5 * * * *", time.Date(2026, 12, 18, 10, 20, 0, 0, utc)},
		{"17 * * * *", time.Date(2026, 12, 18, 11, 17, 0, 0, utc)},
		{"25 6 * * *", time.Date(2026, 12, 19, 6, 25, 0, 0, utc)},
		{"@daily", time.Date(2026, 12, 19, 0, 0, 0, 0, utc)},
		{"@midnight", time.Date(2026, 12, 19, 0, 0, 0, 0, utc)},
		{"@hourly", time.Date(2026, 12, 18, 11, 0, 0, 0, utc)},
		{"@weekly", time.Date(2026, 12, 20, 0, 0, 0, 0, utc)},
		{"@monthly", time.Date(2027, 1, 1, 0, 0, 0, 0, utc)},
		{"@yearly", time.Date(2027, 1, 1, 0, 0, 0, 0, utc)},
		{"0 9 * * mon-fri", time.Date(2026, 12, 21, 9, 0, 0, 0, utc)},
		{"0 9 * * 7", time.Date(2026, 12, 20, 9, 0, 0, 0, utc)},
		{"0 0 1 jan *", time.Date(2027, 1, 1, 0, 0, 0, 0, utc)},
		{"30 2 29 2 *", time.Date(2028, 2, 29, 2, 30, 0, 0, utc)},
		// Day of month OR day of week when both are restricted.
		{"0 12 1 * 1", time.Date(2026, 12, 21, 12, 0, 0, 0, utc)},
		{"0 0 1,15 * *", time.Date(2027, 1, 1, 0, 0, 0, 0, utc)},
		{"10-20/5 10 * * *", time.Date(2026, 12, 18, 10, 20, 0, 0, utc)},
		{"5/20 * * * *", time.Date(2026, 12, 18, 10, 25, 0, 0, utc)},
	}
	for _, c := range cases {
		s, err := Parse(c.expr)
		if err != nil {
			t.Fatalf("Parse(%q): %v", c.expr, err)
		}
		if got := s.Next(base); !got.Equal(c.want) {
			t.Errorf("Next(%q) = %v, want %v", c.expr, got, c.want)
		}
	}
}

func TestNextImpossible(t *testing.T) {
	s := MustParse("0 0 30 2 *")
	if got := s.Next(time.Now()); !got.IsZero() {
		t.Fatalf("expected zero time, got %v", got)
	}
}

func TestReboot(t *testing.T) {
	s := MustParse("@reboot")
	if !s.IsReboot() {
		t.Fatal("expected reboot")
	}
	if !s.Next(time.Now()).IsZero() {
		t.Fatal("reboot must have no next time")
	}
	if !IsMacro("@REBOOT") || !IsMacro("@daily") || IsMacro("@never") {
		t.Fatal("IsMacro mismatch")
	}
}

func TestNextInTimezone(t *testing.T) {
	paris := mustLoc(t, "Europe/Paris")
	s := MustParse("30 3 * * *")
	from := time.Date(2026, 12, 18, 12, 0, 0, 0, paris)
	got := s.Next(from)
	want := time.Date(2026, 12, 19, 2, 30, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("got %v want %v", got.UTC(), want)
	}
}

func TestNextAcrossDST(t *testing.T) {
	paris := mustLoc(t, "Europe/Paris")
	// Spring forward 2027-03-28: 02:00 jumps to 03:00. Hourly jobs keep running.
	s := MustParse("0 * * * *")
	from := time.Date(2027, 3, 28, 1, 30, 0, 0, paris)
	got := s.NextN(from, 3)
	if len(got) != 3 {
		t.Fatalf("got %d times", len(got))
	}
	for i := 1; i < len(got); i++ {
		if !got[i].After(got[i-1]) {
			t.Fatalf("times not increasing: %v", got)
		}
	}
	// Fall back 2027-10-31: must not loop forever.
	from = time.Date(2027, 10, 31, 1, 30, 0, 0, paris)
	if n := len(s.NextN(from, 5)); n != 5 {
		t.Fatalf("got %d", n)
	}
}

func TestBetween(t *testing.T) {
	s := MustParse("*/15 * * * *")
	from := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)
	got := s.Between(from, to, 100)
	if len(got) != 4 {
		t.Fatalf("got %d: %v", len(got), got)
	}
	if !got[3].Equal(to) {
		t.Fatalf("last = %v", got[3])
	}
	if n := len(s.Between(from, to, 2)); n != 2 {
		t.Fatalf("cap ignored: %d", n)
	}
}
