package ical

import (
	"bytes"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestEscape(t *testing.T) {
	for in, want := range map[string]string{
		"plain":            "plain",
		`a,b;c\d`:          `a\,b\;c\\d`,
		"two\nlines":       `two\nlines`,
		"crlf\r\nend":      `crlf\nend`,
		"cr\rend":          `cr\nend`,
		"bell\x07\x7f tab": "bell tab",
		"bad \xff utf-8":   "bad � utf-8",
		"Fête, été":        `Fête\, été`,
	} {
		if got := Escape(in); got != want {
			t.Errorf("Escape(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{time.Hour: "PT1H", 90 * time.Minute: "PT1H30M", 45 * time.Second: "PT45S", 0: "PT0S"} {
		if got := duration(d); got != want {
			t.Errorf("duration(%v) = %s, want %s", d, got, want)
		}
	}
}

func sample() *Calendar {
	stamp := time.Date(2027, 3, 1, 8, 0, 0, 0, time.UTC)
	return &Calendar{
		ProdID: "-//Croncrow//Calendar feed//EN", Name: "Croncrow: on call, team; ops", Refresh: time.Hour, Stamp: stamp,
		Events: []Event{
			{UID: "holiday-1-2@example.com", Summary: `Easter Monday, \ "bank" holiday; closed`, AllDay: true,
				Start: time.Date(2027, 3, 29, 0, 0, 0, 0, time.UTC), End: time.Date(2027, 3, 30, 0, 0, 0, 0, time.UTC)},
			{UID: "run-7-1806566400@example.com", Summary: "Nightly backup (" + strings.Repeat("é", 60) + ")",
				Description: "Schedule: 0 3 * * *\nHost: db-1", URL: "https://croncrow.example.com/jobs/7",
				Start: time.Date(2027, 3, 31, 3, 0, 0, 0, time.FixedZone("CEST", 2*3600)), End: time.Date(2027, 3, 31, 3, 1, 0, 0, time.FixedZone("CEST", 2*3600))},
			{UID: "freeze-1-3@example.com", Summary: "Freeze: release", AllDay: false,
				Start: time.Date(2027, 4, 2, 18, 0, 0, 0, time.UTC), End: time.Date(2027, 4, 5, 8, 0, 0, 0, time.UTC)},
		},
	}
}

// TestWriteIsValidRFC5545 checks the layout: CRLF everywhere, no line
// longer than 75 octets, folds that never split a character, and the
// properties a calendar application needs.
func TestWriteIsValidRFC5545(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, sample()); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.HasPrefix(out, "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Croncrow//Calendar feed//EN\r\n") || !strings.HasSuffix(out, "END:VCALENDAR\r\n") {
		t.Fatalf("calendar:\n%s", out)
	}
	if strings.Count(out, "\n") != strings.Count(out, "\r\n") {
		t.Fatal("a line ends without CRLF")
	}
	folded := 0
	for _, l := range strings.Split(strings.TrimSuffix(out, "\r\n"), "\r\n") {
		if len(l) > 75 {
			t.Errorf("line of %d octets: %q", len(l), l)
		}
		if !utf8.ValidString(l) {
			t.Errorf("a fold splits a character: %q", l)
		}
		if strings.HasPrefix(l, " ") {
			folded++
		}
	}
	if folded == 0 {
		t.Fatal("the long summary was not folded")
	}
	for _, want := range []string{
		"X-WR-CALNAME:Croncrow: on call\\, team\\; ops\r\n",
		"REFRESH-INTERVAL;VALUE=DURATION:PT1H\r\n", "X-PUBLISHED-TTL:PT1H\r\n",
		"UID:holiday-1-2@example.com\r\n", "DTSTAMP:20270301T080000Z\r\n",
		"DTSTART;VALUE=DATE:20270329\r\nDTEND;VALUE=DATE:20270330\r\n",
		`SUMMARY:Easter Monday\, \\ "bank" holiday\; closed` + "\r\n",
		"DTSTART:20270331T010000Z\r\nDTEND:20270331T010100Z\r\n",
		`DESCRIPTION:Schedule: 0 3 * * *\nHost: db-1` + "\r\n",
		"URL:https://croncrow.example.com/jobs/7\r\n",
		"TRANSP:TRANSPARENT\r\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "BEGIN:VEVENT"); n != 3 {
		t.Fatalf("%d events", n)
	}
}

// TestWriteThenParse reads back what Write wrote with the importer:
// labels with escaped characters and folded lines, all-day and timed
// events.
func TestWriteThenParse(t *testing.T) {
	var buf bytes.Buffer
	c := sample()
	if err := Write(&buf, c); err != nil {
		t.Fatal(err)
	}
	res, err := Parse(buf.Bytes(), Options{FromYear: 2027, ToYear: 2027})
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 3 || res.Skipped != 0 || len(res.Holidays) != 3 {
		t.Fatalf("parsed %+v", res)
	}
	day := func(m time.Month, d int) time.Time { return time.Date(2027, m, d, 0, 0, 0, 0, time.UTC) }
	want := []Holiday{
		{Start: day(3, 29), End: day(3, 29), Label: c.Events[0].Summary},
		{Start: day(3, 31), End: day(3, 31), Label: c.Events[1].Summary},
		{Start: day(4, 2), End: day(4, 5), Label: "Freeze: release"},
	}
	for i, h := range res.Holidays {
		if !h.Start.Equal(want[i].Start) || !h.End.Equal(want[i].End) || h.Label != want[i].Label {
			t.Errorf("holiday %d = %+v, want %+v", i, h, want[i])
		}
	}
}

// TestWriteEmpty is a calendar without events: still a valid file.
func TestWriteEmpty(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, &Calendar{ProdID: "-//x//EN", Stamp: time.Unix(0, 0)}); err != nil {
		t.Fatal(err)
	}
	if res, err := Parse(buf.Bytes(), Options{FromYear: 2027, ToYear: 2027}); err != nil || res.Events != 0 {
		t.Fatalf("parsed %+v %v", res, err)
	}
	if strings.Contains(buf.String(), "X-WR-CALNAME") || strings.Contains(buf.String(), "REFRESH-INTERVAL") {
		t.Fatalf("empty properties written:\n%s", buf.String())
	}
}
