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

func TestParseExtendedKeepsFiveFields(t *testing.T) {
	// A 5-field expression means the same for both parsers, whatever the
	// starting time (seconds included).
	exprs := []string{"* * * * *", "*/5 * * * *", "25 6 * * *", "0 9 * * mon-fri", "0 12 1 * 1", "@daily", "@hourly", "30 2 29 2 *"}
	base := time.Date(2026, 12, 18, 10, 17, 30, 500, time.UTC)
	for _, expr := range exprs {
		a, b := MustParse(expr), mustExtended(t, expr)
		for i, ta, tb := 0, base, base; i < 50; i++ {
			ta, tb = a.Next(ta), b.Next(tb)
			if !ta.Equal(tb) {
				t.Fatalf("%q: Parse gives %v, ParseExtended %v", expr, ta, tb)
			}
		}
	}
	// Parse itself still refuses the extensions.
	for _, expr := range []string{"0 * * * * *", "@every 1h", "0 0 ? * *", "CRON_TZ=UTC 0 * * * *"} {
		if _, err := Parse(expr); err == nil {
			t.Errorf("Parse(%q) succeeded, want error", expr)
		}
	}
}

func mustExtended(t *testing.T, expr string) *Schedule {
	t.Helper()
	s, err := ParseExtended(expr)
	if err != nil {
		t.Fatalf("ParseExtended(%q): %v", expr, err)
	}
	return s
}

func TestParseExtendedSeconds(t *testing.T) {
	utc := time.UTC
	base := time.Date(2026, 12, 18, 10, 17, 30, 0, utc)
	cases := []struct {
		expr string
		want time.Time
	}{
		{"*/10 * * * * *", time.Date(2026, 12, 18, 10, 17, 40, 0, utc)},
		{"0 * * * * *", time.Date(2026, 12, 18, 10, 18, 0, 0, utc)},
		{"45 17 10 * * *", time.Date(2026, 12, 18, 10, 17, 45, 0, utc)},
		{"15 17 10 * * *", time.Date(2026, 12, 19, 10, 17, 15, 0, utc)},
		{"0 0 1 * * *", time.Date(2026, 12, 19, 1, 0, 0, 0, utc)},
		{"0 30 2 * * ?", time.Date(2026, 12, 19, 2, 30, 0, 0, utc)},
		{"0 0 9 ? * mon", time.Date(2026, 12, 21, 9, 0, 0, 0, utc)},
		{"CRON_TZ=Europe/Paris 0 3 * * *", time.Date(2026, 12, 19, 3, 0, 0, 0, utc)},
		{"TZ=UTC @hourly", time.Date(2026, 12, 18, 11, 0, 0, 0, utc)},
	}
	for _, c := range cases {
		if got := mustExtended(t, c.expr).Next(base); !got.Equal(c.want) {
			t.Errorf("Next(%q) = %v, want %v", c.expr, got, c.want)
		}
	}
	got := mustExtended(t, "*/20 * * * * *").Between(base, base.Add(time.Minute), 100)
	if len(got) != 3 || got[0].Second() != 40 || got[2].Second() != 20 {
		t.Fatalf("Between = %v", got)
	}
}

func TestParseExtendedEvery(t *testing.T) {
	cases := map[string]time.Duration{
		"@every 1h":     time.Hour,
		"@every 1h30m":  90 * time.Minute,
		"@every 10s":    10 * time.Second,
		"@every 1500ms": time.Second,
		"@every 100ms":  time.Second,
		"@EVERY 5m":     5 * time.Minute,
		"@every   2m  ": 2 * time.Minute,
	}
	for expr, want := range cases {
		s := mustExtended(t, expr)
		if s.Every() != want {
			t.Errorf("%q: every %v, want %v", expr, s.Every(), want)
		}
		from := time.Date(2026, 12, 18, 10, 0, 0, 300, time.UTC)
		if got := s.Next(from); !got.Equal(from.Truncate(time.Second).Add(want)) {
			t.Errorf("%q: Next = %v", expr, got)
		}
	}
	if MustParse("@daily").Every() != 0 {
		t.Fatal("a calendar schedule has no interval")
	}
	for _, expr := range []string{"@every", "@every x", "@every -5m", "@every 0s", "* * * * * * *", "60 * * * * *", "@sometimes", "0 0 ? * * x"} {
		if _, err := ParseExtended(expr); err == nil {
			t.Errorf("ParseExtended(%q) succeeded, want error", expr)
		}
	}
}

func TestCanonical(t *testing.T) {
	same := [][]string{
		{"@daily", "0 0 * * *", "0  0 * *  *", "@midnight"},
		{"0 3 * * mon", "0 3 * * 1", "0 03 * * MON"},
		{"*/15 * * * *", "0,15,30,45 * * * *", "0-59/15 * * * *"},
		{"0 0 * * 0", "0 0 * * 7", "@weekly"},
	}
	for _, group := range same {
		want := MustParse(group[0]).Canonical()
		for _, expr := range group[1:] {
			if got := MustParse(expr).Canonical(); got != want {
				t.Errorf("%q: %s, want %s (as %q)", expr, got, want, group[0])
			}
		}
	}
	for _, pair := range [][2]string{{"0 3 * * *", "0 4 * * *"}, {"0 0 1 * 1", "0 0 1 * *"}, {"@reboot", "@daily"}} {
		if MustParse(pair[0]).Canonical() == MustParse(pair[1]).Canonical() {
			t.Errorf("%q and %q have the same canonical form", pair[0], pair[1])
		}
	}
	every, err := ParseExtended("@every 1h30m")
	if err != nil || every.Canonical() != "@every 1h30m0s" {
		t.Errorf("@every: %v %v", every, err)
	}
}
