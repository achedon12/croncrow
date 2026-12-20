package ical

import (
	"bufio"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Calendar is an iCalendar file to write: a VCALENDAR of VEVENTs, every
// time in UTC (no VTIMEZONE needed).
type Calendar struct {
	// ProdID: who made the file ("-//Croncrow//…//EN").
	ProdID string
	// Name: the name calendar applications show (X-WR-CALNAME).
	Name string
	// Refresh: how often applications should fetch it again (0: not said).
	Refresh time.Duration
	// Stamp: when the file was made (DTSTAMP of every event).
	Stamp  time.Time
	Events []Event
}

// Event is a VEVENT.
type Event struct {
	// UID: stable from one file to the next for the same event.
	UID         string
	Summary     string
	Description string
	URL         string
	// AllDay: Start and End are dates (their UTC day), End excluded.
	// Otherwise times, written in UTC.
	AllDay bool
	Start  time.Time
	End    time.Time
}

// foldAt is the longest line, in octets without its CRLF (RFC 5545 3.1).
const foldAt = 75

// Write writes a calendar: CRLF line ends, lines folded at 75 octets
// (never inside a UTF-8 sequence), TEXT values escaped.
func Write(w io.Writer, c *Calendar) error {
	b := bufio.NewWriter(w)
	line := func(name, value string) {
		writeFolded(b, name+":"+value)
	}
	line("BEGIN", "VCALENDAR")
	line("VERSION", "2.0")
	line("PRODID", Escape(c.ProdID))
	line("CALSCALE", "GREGORIAN")
	line("METHOD", "PUBLISH")
	if c.Name != "" {
		line("X-WR-CALNAME", Escape(c.Name))
	}
	if c.Refresh > 0 {
		d := duration(c.Refresh)
		writeFolded(b, "REFRESH-INTERVAL;VALUE=DURATION:"+d)
		line("X-PUBLISHED-TTL", d)
	}
	stamp := c.Stamp.UTC().Format("20060102T150405Z")
	for i := range c.Events {
		e := &c.Events[i]
		line("BEGIN", "VEVENT")
		line("UID", Escape(e.UID))
		line("DTSTAMP", stamp)
		if e.AllDay {
			writeFolded(b, "DTSTART;VALUE=DATE:"+e.Start.UTC().Format("20060102"))
			writeFolded(b, "DTEND;VALUE=DATE:"+e.End.UTC().Format("20060102"))
		} else {
			line("DTSTART", e.Start.UTC().Format("20060102T150405Z"))
			line("DTEND", e.End.UTC().Format("20060102T150405Z"))
		}
		line("SUMMARY", Escape(e.Summary))
		if e.Description != "" {
			line("DESCRIPTION", Escape(e.Description))
		}
		if e.URL != "" {
			line("URL", uri(e.URL))
		}
		// The events say what is expected: they never make anyone busy.
		line("TRANSP", "TRANSPARENT")
		line("END", "VEVENT")
	}
	line("END", "VCALENDAR")
	return b.Flush()
}

// Escape makes a TEXT value: backslashes, semicolons, commas and line
// breaks escaped, other control characters dropped (RFC 5545 3.3.11).
func Escape(s string) string {
	s = strings.ToValidUTF8(s, "�")
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\', ';', ',':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			if i+1 < len(s) && s[i+1] == '\n' {
				continue
			}
			b.WriteString(`\n`)
		default:
			if c < 0x20 || c == 0x7f {
				continue
			}
			b.WriteByte(c)
		}
	}
	return b.String()
}

// uri keeps a URI value on one line, without control characters.
func uri(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == ' ' {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}

// writeFolded writes a content line, folded: the first 75 octets, then
// lines of a space and at most 74 more, each ending with CRLF. A failed
// write sticks to b and comes back from its Flush.
func writeFolded(b *bufio.Writer, s string) {
	limit := foldAt
	for len(s) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		_, _ = b.WriteString(s[:cut])
		_, _ = b.WriteString("\r\n ")
		s = s[cut:]
		limit = foldAt - 1
	}
	_, _ = b.WriteString(s)
	_, _ = b.WriteString("\r\n")
}

// duration writes a positive DURATION in hours, minutes and seconds
// (PT1H, PT30M).
func duration(d time.Duration) string {
	d = d.Round(time.Second)
	out := "PT"
	if h := d / time.Hour; h > 0 {
		out += strconv.Itoa(int(h)) + "H"
		d -= h * time.Hour
	}
	if m := d / time.Minute; m > 0 {
		out += strconv.Itoa(int(m)) + "M"
		d -= m * time.Minute
	}
	if d > 0 || out == "PT" {
		out += strconv.Itoa(int(d/time.Second)) + "S"
	}
	return out
}
