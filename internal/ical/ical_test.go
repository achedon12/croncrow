package ical

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func cal(events ...string) []byte {
	return []byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\n" + strings.Join(events, "") + "END:VCALENDAR\r\n")
}

func ev(lines ...string) string {
	return "BEGIN:VEVENT\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VEVENT\r\n"
}

func opts(loc string) Options {
	z, err := time.LoadLocation(loc)
	if err != nil {
		panic(err)
	}
	return Options{Location: z, FromYear: 2026, ToYear: 2028}
}

func day(s string) time.Time {
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return d
}

func dates(hs []Holiday) []string {
	var out []string
	for _, h := range hs {
		out = append(out, h.Start.Format("2006-01-02")+".."+h.End.Format("2006-01-02")+" "+h.Label)
	}
	return out
}

func parse(t *testing.T, data []byte, o Options) *Result {
	t.Helper()
	res, err := Parse(data, o)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestAllDayAndRanges(t *testing.T) {
	res := parse(t, cal(
		ev("UID:1", "DTSTART;VALUE=DATE:20261225", "DTEND;VALUE=DATE:20261226", "SUMMARY:Christmas Day"),
		// Three days, DTEND excluded.
		ev("UID:2", "DTSTART;VALUE=DATE:20261231", "DTEND;VALUE=DATE:20270103", "SUMMARY:Year-end break"),
		// No DTEND: one day. DURATION in days.
		ev("UID:3", "DTSTART:20270501", "SUMMARY:Labour Day"),
		ev("UID:4", "DTSTART;VALUE=DATE:20270714", "DURATION:P2D", "SUMMARY:Bastille"),
	), opts("Europe/Paris"))
	want := []string{"2026-12-25..2026-12-25 Christmas Day", "2026-12-31..2027-01-02 Year-end break",
		"2027-05-01..2027-05-01 Labour Day", "2027-07-14..2027-07-15 Bastille"}
	if got := dates(res.Holidays); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("holidays = %q", got)
	}
	if res.Events != 4 || res.Skipped != 0 {
		t.Fatalf("events %d skipped %d", res.Events, res.Skipped)
	}
}

func TestFoldingAndEscapes(t *testing.T) {
	data := []byte("BEGIN:VCALENDAR\nVERSION:2.0\nBEGIN:VEVENT\nDTSTART;VALUE=DATE:20261111\nSUMMARY:Armistice\n  Day\\, 1918\\; \\\n\tremembrance\nEND:VEVENT\nEND:VCALENDAR")
	res := parse(t, data, opts("UTC"))
	if len(res.Holidays) != 1 || res.Holidays[0].Label != "Armistice Day, 1918; remembrance" {
		t.Fatalf("holidays = %q", dates(res.Holidays))
	}
	// A BOM, CRLF and a colon inside a quoted parameter.
	data = []byte("\xef\xbb\xbfBEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nDTSTART;VALUE=DATE:20270101\r\nSUMMARY;ALTREP=\"http://x:1/a;b\":New Year\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	res = parse(t, data, opts("UTC"))
	if got := dates(res.Holidays); len(got) != 1 || got[0] != "2027-01-01..2027-01-01 New Year" {
		t.Fatalf("holidays = %q", got)
	}
}

func TestTimedEventsAndTZID(t *testing.T) {
	res := parse(t, cal(
		// 23:00 in New York on the 3rd is the 4th in Tokyo, until 13:00
		// there.
		ev("DTSTART;TZID=America/New_York:20270703T230000", "DTEND;TZID=America/New_York:20270703T235900", "SUMMARY:Late"),
		// UTC, over two Tokyo days.
		ev("DTSTART:20270801T100000Z", "DTEND:20270802T020000Z", "SUMMARY:Span"),
		// Floating: the calendar's zone. Ends at midnight: one day.
		ev("DTSTART:20270901T000000", "DTEND:20270902T000000", "SUMMARY:Floating"),
		// "/Europe/Paris" as some writers put it.
		ev("DTSTART;TZID=/Europe/Paris:20271001T120000", "DURATION:PT1H", "SUMMARY:Slash"),
	), opts("Asia/Tokyo"))
	want := []string{"2027-07-04..2027-07-04 Late", "2027-08-01..2027-08-02 Span", "2027-09-01..2027-09-01 Floating", "2027-10-01..2027-10-01 Slash"}
	if got := dates(res.Holidays); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("holidays = %q", got)
	}
}

func TestUnknownTimezoneSkipped(t *testing.T) {
	res := parse(t, cal(
		ev("DTSTART;TZID=W. Europe Standard Time:20270101T000000", "SUMMARY:Windows zone"),
		ev("DTSTART;TZID=../../etc/passwd:20270101T000000", "SUMMARY:Path"),
		ev("DTSTART;TZID=Local:20270101T000000", "SUMMARY:Local"),
		ev("DTSTART;VALUE=DATE:20270101", "SUMMARY:Kept"),
	), opts("UTC"))
	if len(res.Holidays) != 1 || res.Skipped != 3 || res.Reasons[SkipTimezone] != 3 {
		t.Fatalf("holidays %q, skipped %d %v", dates(res.Holidays), res.Skipped, res.Reasons)
	}
}

func TestYearlyRecurrence(t *testing.T) {
	o := opts("Europe/Paris")
	res := parse(t, cal(
		// From 2020: only 2026 to 2028 are kept.
		ev("DTSTART;VALUE=DATE:20200101", "RRULE:FREQ=YEARLY", "SUMMARY:New Year"),
		// Every other year, with an exception.
		ev("DTSTART;VALUE=DATE:20260714", "RRULE:FREQ=YEARLY;INTERVAL=2", "SUMMARY:Biennial"),
		ev("DTSTART;VALUE=DATE:20260501", "RRULE:FREQ=YEARLY;BYMONTH=5;BYMONTHDAY=1", "EXDATE;VALUE=DATE:20270501", "SUMMARY:May Day"),
		// The fourth Thursday of November, the last Monday of May.
		ev("DTSTART;VALUE=DATE:20261126", "RRULE:FREQ=YEARLY;BYMONTH=11;BYDAY=4TH", "SUMMARY:Thanksgiving"),
		ev("DTSTART;VALUE=DATE:20260525", "RRULE:FREQ=YEARLY;BYMONTH=5;BYDAY=-1MO", "SUMMARY:Memorial Day"),
		// COUNT and UNTIL.
		ev("DTSTART;VALUE=DATE:20250601", "RRULE:FREQ=YEARLY;COUNT=2", "SUMMARY:Twice"),
		ev("DTSTART;VALUE=DATE:20260602", "RRULE:FREQ=YEARLY;UNTIL=20271231", "SUMMARY:Until"),
		// February 29 only on leap years.
		ev("DTSTART;VALUE=DATE:20240229", "RRULE:FREQ=YEARLY", "SUMMARY:Leap"),
	), o)
	got := strings.Join(dates(res.Holidays), "|")
	for _, want := range []string{
		"2026-01-01..2026-01-01 New Year", "2027-01-01..2027-01-01 New Year", "2028-01-01..2028-01-01 New Year",
		"2026-07-14..2026-07-14 Biennial", "2028-07-14..2028-07-14 Biennial",
		"2026-05-01..2026-05-01 May Day", "2028-05-01..2028-05-01 May Day",
		"2026-11-26..2026-11-26 Thanksgiving", "2027-11-25..2027-11-25 Thanksgiving", "2028-11-23..2028-11-23 Thanksgiving",
		"2026-05-25..2026-05-25 Memorial Day", "2027-05-31..2027-05-31 Memorial Day", "2028-05-29..2028-05-29 Memorial Day",
		"2026-06-01..2026-06-01 Twice", "2026-06-02..2026-06-02 Until", "2027-06-02..2027-06-02 Until",
		"2028-02-29..2028-02-29 Leap",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	for _, unwanted := range []string{"2025-", "2027-07-14", "2027-05-01", "2027-06-01", "2028-06-0", "2027-02-2", "2027-03-01"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected %s in %s", unwanted, got)
		}
	}
	if len(res.Holidays) != 17 || res.Skipped != 0 {
		t.Fatalf("%d holidays, skipped %v", len(res.Holidays), res.Reasons)
	}
}

func TestTimedYearlyRecurrenceKeepsLocalTime(t *testing.T) {
	// 22:00 in Los Angeles is the next day in Paris, every year.
	res := parse(t, cal(ev("DTSTART;TZID=America/Los_Angeles:20261224T220000", "DTEND;TZID=America/Los_Angeles:20261224T230000",
		"RRULE:FREQ=YEARLY", "SUMMARY:Eve")), opts("Europe/Paris"))
	want := "2026-12-25..2026-12-25 Eve|2027-12-25..2027-12-25 Eve|2028-12-25..2028-12-25 Eve"
	if got := strings.Join(dates(res.Holidays), "|"); got != want {
		t.Fatalf("holidays = %s", got)
	}
}

func TestUnsupportedSkipped(t *testing.T) {
	res := parse(t, cal(
		ev("DTSTART;VALUE=DATE:20270101", "RRULE:FREQ=WEEKLY", "SUMMARY:Weekly"),
		ev("DTSTART;VALUE=DATE:20270101", "RRULE:FREQ=YEARLY;BYDAY=MO,TU;BYMONTH=1", "SUMMARY:Two days"),
		ev("DTSTART;VALUE=DATE:20270101", "RRULE:FREQ=YEARLY;BYYEARDAY=1", "SUMMARY:Year day"),
		ev("DTSTART;VALUE=DATE:20270101", "RRULE:FREQ=YEARLY;BYMONTH=2", "SUMMARY:Other month"),
		ev("DTSTART;VALUE=DATE:20270101", "RDATE;VALUE=DATE:20270105", "SUMMARY:RDATE"),
		ev("DTSTART;VALUE=DATE:20270101", "STATUS:CANCELLED", "SUMMARY:Cancelled"),
		ev("SUMMARY:No start"),
		ev("DTSTART;VALUE=DATE:2027011", "SUMMARY:Bad date"),
		ev("DTSTART:20270101T25000Z", "SUMMARY:Bad time"),
		ev("DTSTART;VALUE=DATE:20270101", "DTEND:20270102T000000Z", "SUMMARY:Mixed"),
		ev("DTSTART;VALUE=DATE:20270101", "DURATION:P1X", "SUMMARY:Bad duration"),
		ev("DTSTART;VALUE=DATE:20270101", "DTEND;VALUE=DATE:20290101", "SUMMARY:Two years"),
		ev("DTSTART;VALUE=DATE:20200101", "SUMMARY:Past"),
		ev("DTSTART;VALUE=DATE:20400101", "SUMMARY:Far"),
		ev("DTSTART;VALUE=DATE:20270101", "SUMMARY:Kept"),
		// A VALARM inside, and other components, are ignored.
		"BEGIN:VTIMEZONE\r\nTZID:Custom\r\nEND:VTIMEZONE\r\n",
		ev("DTSTART;VALUE=DATE:20270102", "SUMMARY:With alarm", "BEGIN:VALARM", "TRIGGER:-PT15M", "DTSTART:garbage", "END:VALARM"),
	), opts("UTC"))
	if got := dates(res.Holidays); len(got) != 2 || got[0] != "2027-01-01..2027-01-01 Kept" || got[1] != "2027-01-02..2027-01-02 With alarm" {
		t.Fatalf("holidays = %q", got)
	}
	want := map[string]int{SkipRecurrence: 5, SkipCancelled: 1, SkipInvalid: 5, SkipTooLong: 1, SkipOutOfRange: 2}
	if res.Events != 16 || res.Skipped != 14 || len(res.Reasons) != len(want) {
		t.Fatalf("events %d skipped %d %v", res.Events, res.Skipped, res.Reasons)
	}
	for k, n := range want {
		if res.Reasons[k] != n {
			t.Errorf("%s = %d, want %d (%v)", k, res.Reasons[k], n, res.Reasons)
		}
	}
}

func TestDuplicatesAndLabels(t *testing.T) {
	long := strings.Repeat("é", 300)
	res := parse(t, cal(
		ev("DTSTART;VALUE=DATE:20270101", "SUMMARY:Same"),
		ev("DTSTART;VALUE=DATE:20270101", "SUMMARY:Same"),
		ev("DTSTART;VALUE=DATE:20270102", "SUMMARY:\u202eevil\u0007 \\n  two"),
		ev("DTSTART;VALUE=DATE:20270103"),
		ev("DTSTART;VALUE=DATE:20270104", "SUMMARY:"+long),
	), opts("UTC"))
	got := dates(res.Holidays)
	if len(got) != 4 || got[1] != "2027-01-02..2027-01-02 evil two" || got[2] != "2027-01-03..2027-01-03 Holiday" {
		t.Fatalf("holidays = %q", got)
	}
	if n := len([]rune(res.Holidays[3].Label)); n != MaxLabelLen {
		t.Fatalf("label of %d characters", n)
	}
}

func TestLimits(t *testing.T) {
	o := opts("UTC")
	o.Limits = Limits{MaxBytes: 2000, MaxLine: 100, MaxEvents: 3, MaxHolidays: 4}
	if _, err := Parse(make([]byte, 2001), o); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("size: %v", err)
	}
	if _, err := Parse(cal(ev("DTSTART;VALUE=DATE:20270101", "SUMMARY:"+strings.Repeat("x", 100))), o); !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("line: %v", err)
	}
	// Folded lines may not grow past four times the limit either.
	folded := "SUMMARY:" + strings.Repeat("\r\n "+strings.Repeat("y", 90), 5)
	if _, err := Parse(cal(ev("DTSTART;VALUE=DATE:20270101", folded)), o); !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("folded: %v", err)
	}
	four := cal(ev("DTSTART:20270101"), ev("DTSTART:20270102"), ev("DTSTART:20270103"), ev("DTSTART:20270104"))
	if _, err := Parse(four, o); !errors.Is(err, ErrTooManyEvents) {
		t.Fatalf("events: %v", err)
	}
	// Past MaxHolidays, the rest is skipped.
	res := parse(t, cal(ev("DTSTART:20260101", "RRULE:FREQ=YEARLY"), ev("DTSTART:20260102", "RRULE:FREQ=YEARLY")), o)
	if len(res.Holidays) != 4 || res.Reasons[SkipLimit] != 1 {
		t.Fatalf("holidays %d %v", len(res.Holidays), res.Reasons)
	}
}

func TestMalformed(t *testing.T) {
	var malformed *MalformedError
	for name, data := range map[string]string{
		"empty":         "",
		"not calendar":  "BEGIN:VEVENT\r\nEND:VEVENT\r\n",
		"html":          "<html><body>hello</body></html>",
		"binary":        "\x00\x01\x02\x03",
		"no colon":      "BEGIN:VCALENDAR\r\nDTSTART\r\nEND:VCALENDAR\r\n",
		"unclosed":      "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nDTSTART:20270101\r\n",
		"crossed":       "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nEND:VCALENDAR\r\nEND:VEVENT\r\n",
		"stray end":     "BEGIN:VCALENDAR\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n",
		"empty begin":   "BEGIN:VCALENDAR\r\nBEGIN:\r\nEND:VCALENDAR\r\n",
		"after the end": "BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\nBEGIN:VEVENT\r\nEND:VEVENT\r\n",
		"deep":          "BEGIN:VCALENDAR\r\n" + strings.Repeat("BEGIN:X\r\n", 10) + strings.Repeat("END:X\r\n", 10) + "END:VCALENDAR\r\n",
		"no name":       "BEGIN:VCALENDAR\r\n:value\r\nEND:VCALENDAR\r\n",
	} {
		_, err := Parse([]byte(data), opts("UTC"))
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		if !errors.Is(err, ErrNotCalendar) && !errors.As(err, &malformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Invalid UTF-8 is replaced, not refused.
	res := parse(t, cal(ev("DTSTART;VALUE=DATE:20270101", "SUMMARY:caf\xe9")), opts("UTC"))
	if res.Holidays[0].Label != "caf�" {
		t.Fatalf("label = %q", res.Holidays[0].Label)
	}
}

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{"P1D": 24 * time.Hour, "P1W": 7 * 24 * time.Hour, "PT1H30M": 90 * time.Minute,
		"P1DT12H": 36 * time.Hour, "+PT10S": 10 * time.Second} {
		if d, ok := parseDuration(in); !ok || d != want {
			t.Errorf("%s = %v %v", in, d, ok)
		}
	}
	for _, in := range []string{"", "P", "-P1D", "P1", "PT", "P1H", "PT1D", "P9999999D", "P0D", "1D"} {
		if _, ok := parseDuration(in); ok {
			t.Errorf("%q parsed", in)
		}
	}
}

func TestOccurrence(t *testing.T) {
	wd := time.Monday
	r := rule{interval: 1, month: time.September, weekday: &wd, ordinal: 1}
	if d, ok := r.occurrence(2027, day("2026-09-07")); !ok || d.Format("2006-01-02") != "2027-09-06" {
		t.Fatalf("first Monday of September 2027 = %v", d)
	}
	r.ordinal = 5
	if _, ok := r.occurrence(2027, day("2026-09-07")); ok {
		t.Fatal("a fifth Monday of September 2027")
	}
}
