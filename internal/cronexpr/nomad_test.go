package cronexpr

import (
	"testing"
	"time"
)

func TestParseNomad(t *testing.T) {
	utc := time.UTC
	base := time.Date(2026, 12, 18, 10, 17, 30, 0, utc)
	cases := []struct {
		expr string
		want time.Time
	}{
		// 5 fields: a crontab line.
		{"30 2 * * *", time.Date(2026, 12, 19, 2, 30, 0, 0, utc)},
		{"*/15 * * * *", time.Date(2026, 12, 18, 10, 30, 0, 0, utc)},
		{"0 9 ? * mon-fri", time.Date(2026, 12, 21, 9, 0, 0, 0, utc)},
		// 6 fields: minute first, a year last.
		{"30 2 * * * *", time.Date(2026, 12, 19, 2, 30, 0, 0, utc)},
		// 7 fields: seconds first, a year last.
		{"15 30 2 * * * *", time.Date(2026, 12, 19, 2, 30, 15, 0, utc)},
		{"*/10 * * * * * ?", time.Date(2026, 12, 18, 10, 17, 40, 0, utc)},
		{"@daily", time.Date(2026, 12, 19, 0, 0, 0, 0, utc)},
		{"@hourly", time.Date(2026, 12, 18, 11, 0, 0, 0, utc)},
		{"@weekly", time.Date(2026, 12, 20, 0, 0, 0, 0, utc)},
	}
	for _, c := range cases {
		s, err := ParseNomad(c.expr)
		if err != nil {
			t.Fatalf("ParseNomad(%q): %v", c.expr, err)
		}
		if got := s.Next(base); !got.Equal(c.want) {
			t.Errorf("Next(%q) = %v, want %v", c.expr, got, c.want)
		}
		if s.String() != c.expr {
			t.Errorf("String() = %q, want %q", s.String(), c.expr)
		}
	}
}

func TestParseNomadRefuses(t *testing.T) {
	// What cannot be read exactly is refused, never read another way: a
	// 6-field spec is not seconds first, a year is not a day of the week.
	for _, expr := range []string{
		"0 3 * * * 2027", "0 3 * * * */2", "0 0 3 * * * 2027-2030",
		"0 0 L * *", "0 0 15W * *", "0 0 * * 1#2",
		"@reboot", "@every 1h", "CRON_TZ=UTC 0 3 * * *",
		"* * * *", "0 0 0 1 1 * * *", "",
	} {
		if _, err := ParseNomad(expr); err == nil {
			t.Errorf("ParseNomad(%q) succeeded, want an error", expr)
		}
	}
}

func TestParseNomadInZone(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip(err)
	}
	s, err := ParseNomad("0 30 2 * * * *")
	if err != nil {
		t.Fatal(err)
	}
	// 02:30 in Paris is 01:30 UTC in winter.
	got := s.Next(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC).In(paris))
	if want := time.Date(2026, 12, 19, 1, 30, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("Next = %v, want %v", got.UTC(), want)
	}
}
