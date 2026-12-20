// Package ical reads the public holidays of an iCalendar file (RFC 5545),
// and writes the calendar feeds of Croncrow (write.go). It reads the
// VEVENTs of a VCALENDAR, all-day or timed, with their SUMMARY, and
// their yearly recurrences, turned into ranges of whole days in a time
// zone. It reads what holiday calendars use and skips, with a count of
// why, the events it cannot place: other recurrences, unknown time zones,
// cancelled events.
//
// The input is bounded: its size, the length of its lines and the number
// of events. Nothing is fetched: the file is all there is.
package ical

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Limits of a file.
type Limits struct {
	// MaxBytes: the size of the file.
	MaxBytes int
	// MaxLine: the length of a line as written, and (four times it) of a
	// line once unfolded.
	MaxLine int
	// MaxEvents: the VEVENTs of the file.
	MaxEvents int
	// MaxHolidays: the holidays returned, recurrences expanded; the
	// others are skipped ("limit").
	MaxHolidays int
}

// DefaultLimits are the limits of an upload.
var DefaultLimits = Limits{MaxBytes: 1 << 20, MaxLine: 8 << 10, MaxEvents: 5000, MaxHolidays: 2000}

// Errors that stop the reading.
var (
	ErrTooLarge      = errors.New("the file is too large")
	ErrLineTooLong   = errors.New("a line of the file is too long")
	ErrTooManyEvents = errors.New("the file has too many events")
	ErrNotCalendar   = errors.New("not an iCalendar file: it must start with BEGIN:VCALENDAR")
)

// maxDepth is how deep components may nest.
const maxDepth = 8

// MalformedError is a file whose structure is broken (a component never
// ended, a line without a colon); Line is the line it was found on.
type MalformedError struct {
	Line   int
	Reason string
}

func (e *MalformedError) Error() string {
	return fmt.Sprintf("malformed iCalendar file, line %d: %s", e.Line, e.Reason)
}

// Reasons an event is skipped.
const (
	SkipRecurrence = "recurrence"   // a recurrence other than a yearly one, or RDATE
	SkipTimezone   = "timezone"     // a TZID that is not an IANA time zone
	SkipInvalid    = "invalid"      // no DTSTART, or a value that does not parse
	SkipCancelled  = "cancelled"    // STATUS:CANCELLED
	SkipTooLong    = "too_long"     // longer than MaxSpanDays
	SkipOutOfRange = "out_of_range" // outside the years kept
	SkipLimit      = "limit"        // past MaxHolidays
)

// MaxSpanDays is the longest holiday kept, in days.
const MaxSpanDays = 366

// MaxLabelLen is the longest label kept, in characters (longer ones are
// cut).
const MaxLabelLen = 200

// Options of a reading.
type Options struct {
	// Location is the calendar's time zone: the zone of floating times,
	// and the one whose days a timed event covers. UTC when nil.
	Location *time.Location
	// FromYear and ToYear bound the years kept: yearly recurrences are
	// expanded over them, and events wholly outside are skipped.
	FromYear, ToYear int
	Limits           Limits
}

// Holiday is a range of whole days, Start to End included (dates at
// midnight UTC).
type Holiday struct {
	Start time.Time
	End   time.Time
	Label string
}

// Result is what a file holds.
type Result struct {
	Holidays []Holiday
	// Events: the VEVENTs read; Skipped: those that gave nothing (or the
	// occurrences past the limit), by reason in Reasons.
	Events  int
	Skipped int
	Reasons map[string]int
}

func (r *Result) skip(reason string) {
	r.Skipped++
	r.Reasons[reason]++
}

// property is one content line: NAME;PARAM=VALUE:value.
type property struct {
	name   string
	params map[string]string
	value  string
}

// Parse reads a file.
func Parse(data []byte, opt Options) (*Result, error) {
	lim := opt.Limits
	if lim.MaxBytes <= 0 {
		lim = DefaultLimits
	}
	if opt.Location == nil {
		opt.Location = time.UTC
	}
	if len(data) > lim.MaxBytes {
		return nil, ErrTooLarge
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	lines, err := unfold(data, lim.MaxLine)
	if err != nil {
		return nil, err
	}
	res := &Result{Holidays: []Holiday{}, Reasons: map[string]int{}}
	var stack []string
	var event []property
	seen := map[Holiday]bool{}
	started := false
	for _, l := range lines {
		p, ok := parseLine(l.text)
		if !ok {
			return nil, &MalformedError{Line: l.number, Reason: "a line without a property name and a colon"}
		}
		if !started {
			if p.name != "BEGIN" || !strings.EqualFold(p.value, "VCALENDAR") {
				return nil, ErrNotCalendar
			}
			started = true
		}
		switch p.name {
		case "BEGIN":
			name := strings.ToUpper(strings.TrimSpace(p.value))
			if name == "" {
				return nil, &MalformedError{Line: l.number, Reason: "BEGIN without a component"}
			}
			if len(stack) >= maxDepth {
				return nil, &MalformedError{Line: l.number, Reason: "components nested too deep"}
			}
			if len(stack) == 0 && name != "VCALENDAR" {
				return nil, &MalformedError{Line: l.number, Reason: "content after END:VCALENDAR"}
			}
			stack = append(stack, name)
			if name == "VEVENT" && len(stack) == 2 {
				res.Events++
				if res.Events > lim.MaxEvents {
					return nil, ErrTooManyEvents
				}
				event = event[:0]
			}
		case "END":
			name := strings.ToUpper(strings.TrimSpace(p.value))
			if len(stack) == 0 || stack[len(stack)-1] != name {
				return nil, &MalformedError{Line: l.number, Reason: "END:" + name + " does not close the open component"}
			}
			if name == "VEVENT" && len(stack) == 2 {
				addEvent(res, event, opt, lim, seen)
			}
			stack = stack[:len(stack)-1]
		default:
			if len(stack) == 2 && stack[1] == "VEVENT" {
				event = append(event, p)
			}
		}
	}
	if !started {
		return nil, ErrNotCalendar
	}
	if len(stack) > 0 {
		return nil, &MalformedError{Line: lines[len(lines)-1].number, Reason: "BEGIN:" + stack[len(stack)-1] + " never ends"}
	}
	sort.SliceStable(res.Holidays, func(a, b int) bool {
		x, y := res.Holidays[a], res.Holidays[b]
		if !x.Start.Equal(y.Start) {
			return x.Start.Before(y.Start)
		}
		return x.Label < y.Label
	})
	return res, nil
}

type line struct {
	number int
	text   string
}

// unfold splits a file into its content lines, joining the folded ones
// (a line starting with a space or a tab continues the previous one).
func unfold(data []byte, maxLine int) ([]line, error) {
	if maxLine <= 0 {
		maxLine = DefaultLimits.MaxLine
	}
	var out []line
	for n, raw := range strings.Split(string(data), "\n") {
		raw = strings.TrimSuffix(raw, "\r")
		if len(raw) > maxLine {
			return nil, ErrLineTooLong
		}
		if raw == "" {
			continue
		}
		if (raw[0] == ' ' || raw[0] == '\t') && len(out) > 0 {
			last := &out[len(out)-1]
			if len(last.text)+len(raw)-1 > 4*maxLine {
				return nil, ErrLineTooLong
			}
			last.text += raw[1:]
			continue
		}
		out = append(out, line{number: n + 1, text: raw})
	}
	for i := range out {
		out[i].text = strings.ToValidUTF8(out[i].text, "�")
	}
	return out, nil
}

// parseLine splits a content line into its name, parameters and value.
// A colon inside a quoted parameter value is not the separator.
func parseLine(s string) (property, bool) {
	p := property{params: map[string]string{}}
	quoted := false
	colon := -1
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			quoted = !quoted
		case ':':
			if !quoted {
				colon = i
			}
		}
		if colon >= 0 {
			break
		}
	}
	if colon <= 0 {
		return p, false
	}
	head, value := s[:colon], s[colon+1:]
	parts := splitParams(head)
	p.name = strings.ToUpper(strings.TrimSpace(parts[0]))
	if p.name == "" {
		return p, false
	}
	for _, kv := range parts[1:] {
		k, v, _ := strings.Cut(kv, "=")
		p.params[strings.ToUpper(strings.TrimSpace(k))] = strings.Trim(v, `"`)
	}
	p.value = value
	return p, true
}

// splitParams splits NAME;A=B;C="D;E" on the semicolons outside quotes.
func splitParams(s string) []string {
	var out []string
	quoted, from := false, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			quoted = !quoted
		case ';':
			if !quoted {
				out = append(out, s[from:i])
				from = i + 1
			}
		}
	}
	return append(out, s[from:])
}

// value is a DTSTART, DTEND, EXDATE or UNTIL: a date, or a time.
type value struct {
	allDay bool
	date   time.Time // the date, midnight UTC (allDay)
	at     time.Time // the time (timed)
}

// parseValue reads a DATE or DATE-TIME value: UTC with a Z, in tzid, or
// floating (in loc).
func parseValue(v, valueType, tzid string, loc *time.Location) (value, string) {
	v = strings.TrimSpace(v)
	if strings.EqualFold(valueType, "DATE") || len(v) == 8 {
		d, err := time.Parse("20060102", v)
		if err != nil {
			return value{}, SkipInvalid
		}
		return value{allDay: true, date: d}, ""
	}
	if strings.HasSuffix(v, "Z") {
		t, err := time.Parse("20060102T150405Z", v)
		if err != nil {
			return value{}, SkipInvalid
		}
		return value{at: t}, ""
	}
	zone := loc
	if tzid != "" {
		z, ok := location(tzid)
		if !ok {
			return value{}, SkipTimezone
		}
		zone = z
	}
	t, err := time.ParseInLocation("20060102T150405", v, zone)
	if err != nil {
		return value{}, SkipInvalid
	}
	return value{at: t}, ""
}

// location loads an IANA time zone named by a TZID ("/Europe/Paris" from
// some writers too), refusing anything else.
func location(tzid string) (*time.Location, bool) {
	tzid = strings.TrimPrefix(strings.TrimSpace(tzid), "/")
	if tzid == "" || len(tzid) > 64 || strings.Contains(tzid, "..") {
		return nil, false
	}
	for _, c := range tzid {
		if !(c < utf8.RuneSelf && (unicode.IsLetter(c) || unicode.IsDigit(c) || strings.ContainsRune("/_+-", c))) {
			return nil, false
		}
	}
	if tzid == "Local" {
		return nil, false
	}
	z, err := time.LoadLocation(tzid)
	return z, err == nil
}

// parseDuration reads a positive DURATION (P1D, PT12H, P1W).
func parseDuration(s string) (time.Duration, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "+")
	if !strings.HasPrefix(s, "P") || len(s) < 3 {
		return 0, false
	}
	s = s[1:]
	var d time.Duration
	inTime := false
	num := ""
	for _, c := range s {
		switch {
		case c >= '0' && c <= '9':
			num += string(c)
			if len(num) > 6 {
				return 0, false
			}
		case c == 'T':
			if inTime || num != "" {
				return 0, false
			}
			inTime = true
		default:
			n, err := strconv.Atoi(num)
			if err != nil {
				return 0, false
			}
			num = ""
			unit := map[rune]time.Duration{'W': 7 * 24 * time.Hour, 'D': 24 * time.Hour}
			if inTime {
				unit = map[rune]time.Duration{'H': time.Hour, 'M': time.Minute, 'S': time.Second}
			}
			u, ok := unit[c]
			if !ok {
				return 0, false
			}
			d += time.Duration(n) * u
		}
	}
	return d, num == "" && d > 0
}

// unescape reads a TEXT value.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n', 'N':
				b.WriteByte(' ')
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// cleanLabel makes a SUMMARY a one-line label of at most MaxLabelLen
// characters, without control or bidirectional formatting characters.
func cleanLabel(s string) string {
	s = strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || c >= 0x202A && c <= 0x202E || c >= 0x2066 && c <= 0x2069 {
			return ' '
		}
		return c
	}, unescape(s))
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > MaxLabelLen {
		s = string([]rune(s)[:MaxLabelLen])
	}
	if s == "" {
		return "Holiday"
	}
	return s
}

// rule is a yearly RRULE.
type rule struct {
	interval int
	count    int        // 0: none
	until    *time.Time // the last date allowed (midnight UTC), nil: none
	month    time.Month // BYMONTH, 0: DTSTART's
	weekday  *time.Weekday
	ordinal  int // with weekday: the nth (negative: from the end) of the month
}

// parseRule reads an RRULE: FREQ=YEARLY with INTERVAL, COUNT, UNTIL, and
// either the start's month and day (BYMONTH, BYMONTHDAY may repeat them)
// or one weekday of a month (BYMONTH=11;BYDAY=4TH). Anything else is not
// supported.
func parseRule(s string, start time.Time, loc *time.Location) (*rule, bool) {
	r := &rule{interval: 1}
	var byMonthDay, byDay string
	for _, part := range strings.Split(s, ";") {
		k, v, _ := strings.Cut(part, "=")
		v = strings.TrimSpace(v)
		switch strings.ToUpper(strings.TrimSpace(k)) {
		case "FREQ":
			if !strings.EqualFold(v, "YEARLY") {
				return nil, false
			}
		case "INTERVAL":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 100 {
				return nil, false
			}
			r.interval = n
		case "COUNT":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 1000 {
				return nil, false
			}
			r.count = n
		case "UNTIL":
			u, reason := parseValue(v, "", "", loc)
			if reason != "" {
				return nil, false
			}
			d := u.date
			if !u.allDay {
				d = dateOf(u.at, loc)
			}
			r.until = &d
		case "BYMONTH":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 12 {
				return nil, false
			}
			r.month = time.Month(n)
		case "BYMONTHDAY":
			byMonthDay = v
		case "BYDAY":
			byDay = strings.ToUpper(v)
		case "WKST", "":
		default:
			return nil, false
		}
	}
	if !strings.Contains(strings.ToUpper(s), "FREQ=YEARLY") {
		return nil, false
	}
	switch {
	case byDay != "":
		if byMonthDay != "" || r.month == 0 {
			return nil, false
		}
		wd, n, ok := parseByDay(byDay)
		if !ok {
			return nil, false
		}
		r.weekday, r.ordinal = &wd, n
	case byMonthDay != "":
		n, err := strconv.Atoi(byMonthDay)
		if err != nil || n != start.Day() || r.month != 0 && r.month != start.Month() {
			return nil, false
		}
	default:
		if r.month != 0 && r.month != start.Month() {
			return nil, false
		}
	}
	return r, true
}

// parseByDay reads one BYDAY value with an ordinal: 4TH, -1MO, +2SU.
func parseByDay(s string) (time.Weekday, int, bool) {
	if len(s) < 3 || strings.Contains(s, ",") {
		return 0, 0, false
	}
	days := map[string]time.Weekday{"SU": time.Sunday, "MO": time.Monday, "TU": time.Tuesday, "WE": time.Wednesday,
		"TH": time.Thursday, "FR": time.Friday, "SA": time.Saturday}
	wd, ok := days[s[len(s)-2:]]
	if !ok {
		return 0, 0, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(s[:len(s)-2], "+"))
	if err != nil || n == 0 || n < -5 || n > 5 {
		return 0, 0, false
	}
	return wd, n, true
}

// occurrence is the date of a rule in a year (ok false when the year has
// none: February 29, a fifth weekday).
func (r *rule) occurrence(year int, start time.Time) (time.Time, bool) {
	if r.weekday == nil {
		d := time.Date(year, start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
		return d, d.Month() == start.Month()
	}
	first := time.Date(year, r.month, 1, 0, 0, 0, 0, time.UTC)
	if r.ordinal > 0 {
		d := first.AddDate(0, 0, (int(*r.weekday)-int(first.Weekday())+7)%7+7*(r.ordinal-1))
		return d, d.Month() == r.month
	}
	last := first.AddDate(0, 1, -1)
	d := last.AddDate(0, 0, -((int(last.Weekday())-int(*r.weekday)+7)%7 + 7*(-r.ordinal-1)))
	return d, d.Month() == r.month
}

// dateOf is the date of t in loc, at midnight UTC.
func dateOf(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// addEvent turns one VEVENT into holidays, or counts why it gives none.
func addEvent(res *Result, props []property, opt Options, lim Limits, seen map[Holiday]bool) {
	var dtstart, dtend, duration, summary, rrule *property
	var exdates []property
	for i := range props {
		p := &props[i]
		switch p.name {
		case "DTSTART":
			dtstart = p
		case "DTEND":
			dtend = p
		case "DURATION":
			duration = p
		case "SUMMARY":
			summary = p
		case "RRULE":
			if rrule != nil {
				res.skip(SkipRecurrence)
				return
			}
			rrule = p
		case "EXDATE":
			exdates = append(exdates, *p)
		case "RDATE":
			res.skip(SkipRecurrence)
			return
		case "STATUS":
			if strings.EqualFold(strings.TrimSpace(p.value), "CANCELLED") {
				res.skip(SkipCancelled)
				return
			}
		}
	}
	if dtstart == nil {
		res.skip(SkipInvalid)
		return
	}
	start, reason := parseValue(dtstart.value, dtstart.params["VALUE"], dtstart.params["TZID"], opt.Location)
	if reason != "" {
		res.skip(reason)
		return
	}
	// The event's span: in days for an all-day event, as a duration for
	// a timed one.
	days, span := 1, time.Duration(0)
	switch {
	case dtend != nil:
		end, reason := parseValue(dtend.value, dtend.params["VALUE"], dtend.params["TZID"], opt.Location)
		if reason != "" || end.allDay != start.allDay {
			res.skip(orInvalid(reason))
			return
		}
		if start.allDay {
			days = max(1, int(end.date.Sub(start.date).Hours()/24))
		} else if end.at.After(start.at) {
			span = end.at.Sub(start.at)
		}
	case duration != nil:
		d, ok := parseDuration(duration.value)
		if !ok {
			res.skip(SkipInvalid)
			return
		}
		if start.allDay {
			days = max(1, int(d/(24*time.Hour)))
		} else {
			span = d
		}
	}
	if days > MaxSpanDays || span > MaxSpanDays*24*time.Hour {
		res.skip(SkipTooLong)
		return
	}
	label := "Holiday"
	if summary != nil {
		label = cleanLabel(summary.value)
	}
	// The days an occurrence starting at s (a date, or a time) covers.
	place := func(day time.Time, at time.Time) Holiday {
		if start.allDay {
			return Holiday{Start: day, End: day.AddDate(0, 0, days-1), Label: label}
		}
		last := at
		if span > 0 {
			last = at.Add(span - time.Nanosecond)
		}
		return Holiday{Start: dateOf(at, opt.Location), End: dateOf(last, opt.Location), Label: label}
	}
	inRange := func(h Holiday) bool {
		return h.End.Year() >= opt.FromYear && h.Start.Year() <= opt.ToYear
	}
	add := func(h Holiday) bool {
		if seen[h] {
			return true
		}
		if len(res.Holidays) >= lim.MaxHolidays {
			res.skip(SkipLimit)
			return false
		}
		seen[h] = true
		res.Holidays = append(res.Holidays, h)
		return true
	}
	if rrule == nil {
		h := place(start.date, start.at)
		if !inRange(h) {
			res.skip(SkipOutOfRange)
			return
		}
		add(h)
		return
	}
	// A yearly recurrence: the occurrences in the years kept.
	first := start.date
	if !start.allDay {
		first = dateOf(start.at, start.at.Location())
	}
	r, ok := parseRule(rrule.value, first, opt.Location)
	if !ok {
		res.skip(SkipRecurrence)
		return
	}
	excluded := map[time.Time]bool{}
	for _, ex := range exdates {
		for _, v := range strings.Split(ex.value, ",") {
			e, reason := parseValue(v, ex.params["VALUE"], ex.params["TZID"], opt.Location)
			if reason != "" {
				continue
			}
			if e.allDay {
				excluded[e.date] = true
			} else {
				excluded[dateOf(e.at, start.at.Location())] = true
			}
		}
	}
	kept, produced := 0, 0
	for year := first.Year(); year <= opt.ToYear; year += r.interval {
		day, ok := r.occurrence(year, first)
		if !ok || day.Before(first) {
			continue
		}
		if r.until != nil && day.After(*r.until) {
			break
		}
		if r.count > 0 && produced >= r.count {
			break
		}
		produced++
		if excluded[day] {
			continue
		}
		var at time.Time
		if !start.allDay {
			c := start.at
			at = time.Date(day.Year(), day.Month(), day.Day(), c.Hour(), c.Minute(), c.Second(), 0, c.Location())
		}
		h := place(day, at)
		if !inRange(h) {
			continue
		}
		if !add(h) {
			return
		}
		kept++
	}
	if kept == 0 {
		res.skip(SkipOutOfRange)
	}
}

func orInvalid(reason string) string {
	if reason == "" {
		return SkipInvalid
	}
	return reason
}
