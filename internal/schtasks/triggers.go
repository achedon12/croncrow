package schtasks

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Triggers is a task's <Triggers> element.
type Triggers struct {
	Calendar     []CalendarTrigger `xml:"CalendarTrigger"`
	Time         []TimeTrigger     `xml:"TimeTrigger"`
	Boot         []TriggerBase     `xml:"BootTrigger"`
	Logon        []LogonTrigger    `xml:"LogonTrigger"`
	Idle         []TriggerBase     `xml:"IdleTrigger"`
	Event        []TriggerBase     `xml:"EventTrigger"`
	Registration []TriggerBase     `xml:"RegistrationTrigger"`
	Session      []TriggerBase     `xml:"SessionStateChangeTrigger"`
}

// TriggerBase holds what every trigger has.
type TriggerBase struct {
	Enabled       *bool  `xml:"Enabled"`
	StartBoundary string `xml:"StartBoundary"`
	EndBoundary   string `xml:"EndBoundary"`
	Repetition    *struct {
		Interval string `xml:"Interval"`
		Duration string `xml:"Duration"`
	} `xml:"Repetition"`
	RandomDelay string `xml:"RandomDelay"`
}

// TimeTrigger starts a task once, at StartBoundary (and repeats it when
// it has a repetition).
type TimeTrigger struct {
	TriggerBase
}

// LogonTrigger starts a task when a user (or any user) logs on.
type LogonTrigger struct {
	TriggerBase
	UserID string `xml:"UserId"`
}

// daysOfWeek is a <DaysOfWeek> element: one empty element per day.
type daysOfWeek struct {
	Sunday    *struct{} `xml:"Sunday"`
	Monday    *struct{} `xml:"Monday"`
	Tuesday   *struct{} `xml:"Tuesday"`
	Wednesday *struct{} `xml:"Wednesday"`
	Thursday  *struct{} `xml:"Thursday"`
	Friday    *struct{} `xml:"Friday"`
	Saturday  *struct{} `xml:"Saturday"`
}

// days returns the days set, 0 for Sunday.
func (d *daysOfWeek) days() []int {
	var out []int
	for i, set := range []*struct{}{d.Sunday, d.Monday, d.Tuesday, d.Wednesday, d.Thursday, d.Friday, d.Saturday} {
		if set != nil {
			out = append(out, i)
		}
	}
	return out
}

// months is a <Months> element: one empty element per month.
type months struct {
	January   *struct{} `xml:"January"`
	February  *struct{} `xml:"February"`
	March     *struct{} `xml:"March"`
	April     *struct{} `xml:"April"`
	May       *struct{} `xml:"May"`
	June      *struct{} `xml:"June"`
	July      *struct{} `xml:"July"`
	August    *struct{} `xml:"August"`
	September *struct{} `xml:"September"`
	October   *struct{} `xml:"October"`
	November  *struct{} `xml:"November"`
	December  *struct{} `xml:"December"`
}

// list returns the months set, 1 for January; every month when none is.
func (m *months) list() []int {
	var out []int
	for i, set := range []*struct{}{m.January, m.February, m.March, m.April, m.May, m.June, m.July, m.August,
		m.September, m.October, m.November, m.December} {
		if set != nil {
			out = append(out, i+1)
		}
	}
	if len(out) == 0 {
		for i := 1; i <= 12; i++ {
			out = append(out, i)
		}
	}
	return out
}

// CalendarTrigger starts a task on a calendar: every N days, on some days
// of every N weeks, on some days of some months, or on some weeks' days
// of some months.
type CalendarTrigger struct {
	TriggerBase
	ByDay *struct {
		DaysInterval int `xml:"DaysInterval"`
	} `xml:"ScheduleByDay"`
	ByWeek *struct {
		WeeksInterval int        `xml:"WeeksInterval"`
		DaysOfWeek    daysOfWeek `xml:"DaysOfWeek"`
	} `xml:"ScheduleByWeek"`
	ByMonth *struct {
		DaysOfMonth struct {
			Day []string `xml:"Day"`
		} `xml:"DaysOfMonth"`
		Months months `xml:"Months"`
	} `xml:"ScheduleByMonth"`
	ByMonthDayOfWeek *struct {
		Weeks struct {
			Week []string `xml:"Week"`
		} `xml:"Weeks"`
		DaysOfWeek daysOfWeek `xml:"DaysOfWeek"`
		Months     months     `xml:"Months"`
	} `xml:"ScheduleByMonthDayOfWeek"`
}

func (b *TriggerBase) enabled() bool { return b.Enabled == nil || *b.Enabled }

// expired reports whether the trigger's end boundary has passed.
func (b *TriggerBase) expired(now time.Time) bool {
	if b.EndBoundary == "" {
		return false
	}
	end, _, ok := parseBoundary(b.EndBoundary, now.Location())
	return ok && end.Before(now)
}

// boundaryLayout is a trigger time without a zone: the host's local time.
const boundaryLayout = "2006-01-02T15:04:05"

// parseBoundary reads a trigger time. Times without a zone are the host's
// local time; a time with "Z" or an offset (a trigger synchronized across
// time zones) keeps it, and zone is the IANA name of that fixed offset,
// "UTC" or "Etc/GMT-2" (ok is false for an offset that is not a whole
// number of hours, which no such zone expresses).
func parseBoundary(s string, local *time.Location) (t time.Time, zone string, ok bool) {
	s = strings.TrimSpace(s)
	if t, err := time.ParseInLocation(boundaryLayout, trimFraction(s), local); err == nil {
		return t, "", true
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, "", false
	}
	_, off := t.Zone()
	switch {
	case off == 0:
		return t, "UTC", true
	case off%3600 != 0:
		return t, "", false
	case off > 0:
		return t, "Etc/GMT-" + strconv.Itoa(off/3600), true
	default:
		return t, "Etc/GMT+" + strconv.Itoa(-off/3600), true
	}
}

// trimFraction drops fractional seconds from a time without a zone.
func trimFraction(s string) string {
	if i := strings.IndexByte(s, '.'); i > 0 && !strings.ContainsAny(s[i:], "Z+-") {
		return s[:i]
	}
	return s
}

var isoDuration = regexp.MustCompile(`^P(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)

// parseDuration reads an ISO 8601 duration of weeks, days, hours,
// minutes and seconds (years and months have no fixed length).
func parseDuration(s string) (time.Duration, bool) {
	s = strings.TrimSpace(s)
	m := isoDuration.FindStringSubmatch(s)
	if m == nil || s == "P" || strings.HasSuffix(s, "T") {
		return 0, false
	}
	var d time.Duration
	for i, unit := range []time.Duration{7 * 24 * time.Hour, 24 * time.Hour, time.Hour, time.Minute, time.Second} {
		if m[i+1] == "" {
			continue
		}
		n, err := strconv.Atoi(m[i+1])
		if err != nil || n > 100000 {
			return 0, false
		}
		d += time.Duration(n) * unit
	}
	return d, true
}

// humanDuration writes a duration in words: "15 minutes", "1 hour", "2 days".
func humanDuration(d time.Duration) string {
	unit, n := "minute", int(d/time.Minute)
	switch {
	case d >= 24*time.Hour && d%(24*time.Hour) == 0:
		unit, n = "day", int(d/(24*time.Hour))
	case d >= time.Hour && d%time.Hour == 0:
		unit, n = "hour", int(d/time.Hour)
	case d < time.Minute:
		unit, n = "second", int(d/time.Second)
	}
	if n == 1 {
		return "1 " + unit
	}
	return strconv.Itoa(n) + " " + unit + "s"
}

// daySpec is the day of month, month and day of week fields of a cron
// expression.
type daySpec struct{ dom, month, dow string }

var everyDay = daySpec{"*", "*", "*"}

// plan is what one enabled trigger expects: a description, and when the
// server can follow it exactly, the days and the minutes of those days it
// starts at, in zone ("" for the host's). every is set for a trigger
// repeated indefinitely: its interval, the schedule when its starts are
// not the same minutes of every hour.
type plan struct {
	desc  string
	exact bool
	days  daySpec
	times map[int]bool
	every time.Duration
	zone  string
}

const minutesPerDay = 24 * 60

var dayNames = []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
var monthNames = []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
var weekNames = map[string]string{"1": "first", "2": "second", "3": "third", "4": "fourth", "last": "last"}

func names(values []int, table []string, offset int) string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = table[v-offset]
	}
	return strings.Join(out, ", ")
}

// calendarPlan builds the plan of a calendar or time trigger.
func calendarPlan(b TriggerBase, c *CalendarTrigger, now time.Time) plan {
	start, zone, zoneOK := parseBoundary(b.StartBoundary, now.Location())
	at := start.Format("15:04")
	p := plan{zone: zone}
	exact := zoneOK && !start.IsZero()
	var days *daySpec
	switch {
	case c == nil:
		p.desc = "once at " + start.Format("2006-01-02 15:04")
	case c.ByDay != nil:
		n := max(c.ByDay.DaysInterval, 1)
		if n == 1 {
			p.desc = "every day at " + at
			days = &everyDay
		} else {
			p.desc = fmt.Sprintf("every %d days at %s", n, at)
		}
	case c.ByWeek != nil:
		n := max(c.ByWeek.WeeksInterval, 1)
		dows := c.ByWeek.DaysOfWeek.days()
		if n == 1 {
			p.desc = "every week on " + names(dows, dayNames, 0) + " at " + at
			days = &daySpec{"*", "*", cronList(dows, 0, 6)}
		} else {
			p.desc = fmt.Sprintf("every %d weeks on %s at %s", n, names(dows, dayNames, 0), at)
		}
		if len(dows) == 0 {
			exact = false
		}
	case c.ByMonth != nil:
		var doms []int
		var words []string
		last := false
		for _, d := range c.ByMonth.DaysOfMonth.Day {
			d = strings.TrimSpace(d)
			if strings.EqualFold(d, "last") {
				last = true
				words = append(words, "last")
				continue
			}
			if n, err := strconv.Atoi(d); err == nil && n >= 1 && n <= 31 {
				doms = append(doms, n)
				words = append(words, d)
			}
		}
		ms := c.ByMonth.Months.list()
		p.desc = "on day " + strings.Join(words, ", ") + " of " + monthsText(ms) + " at " + at
		if !last && len(doms) > 0 {
			days = &daySpec{cronList(doms, 1, 31), cronList(ms, 1, 12), "*"}
		}
	case c.ByMonthDayOfWeek != nil:
		var weeks []string
		for _, w := range c.ByMonthDayOfWeek.Weeks.Week {
			if name, ok := weekNames[strings.ToLower(strings.TrimSpace(w))]; ok {
				weeks = append(weeks, name)
			}
		}
		p.desc = "on the " + strings.Join(weeks, ", ") + " " + names(c.ByMonthDayOfWeek.DaysOfWeek.days(), dayNames, 0) +
			" of " + monthsText(c.ByMonthDayOfWeek.Months.list()) + " at " + at
	default:
		p.desc = "on a calendar"
		exact = false
	}

	// Repetition: every interval, for a duration or indefinitely.
	var interval, duration time.Duration
	if r := b.Repetition; r != nil && strings.TrimSpace(r.Interval) != "" {
		var ok1, ok2 bool
		interval, ok1 = parseDuration(r.Interval)
		duration, ok2 = time.Duration(0), true
		if strings.TrimSpace(r.Duration) != "" {
			duration, ok2 = parseDuration(r.Duration)
		}
		if !ok1 || !ok2 || interval < time.Minute || interval%time.Minute != 0 {
			exact = false
			p.desc += ", repeated"
		} else if duration == 0 {
			p.desc += ", then every " + humanDuration(interval) + " indefinitely"
		} else {
			p.desc += ", then every " + humanDuration(interval) + " for " + humanDuration(duration)
		}
	}
	if d, ok := parseDuration(b.RandomDelay); ok && d > 0 {
		p.desc += ", with a random delay of up to " + humanDuration(d)
		exact = false
	}
	if start.After(now) {
		p.desc += ", starting " + start.Format("2006-01-02")
		exact = false
	}
	if !exact {
		return p
	}
	first := start.Hour()*60 + start.Minute()
	step := int(interval / time.Minute)
	if step > 0 && duration == 0 {
		// Repeated indefinitely: from the first start on, every interval,
		// whatever the days of the trigger.
		p.exact, p.every = true, interval
		if minutesPerDay%step == 0 {
			p.days, p.times = everyDay, map[int]bool{}
			for m := first % step; m < minutesPerDay; m += step {
				p.times[m] = true
			}
		}
		return p
	}
	if days == nil || duration > 24*time.Hour {
		return p
	}
	p.times = map[int]bool{first % minutesPerDay: true}
	wrapped := false
	for k := 1; step > 0 && time.Duration(k*step)*time.Minute < duration; k++ {
		m := first + k*step
		wrapped = wrapped || m >= minutesPerDay
		p.times[m%minutesPerDay] = true
	}
	if wrapped && *days != everyDay {
		// Starts past midnight fall on the next day: not the same days.
		return p
	}
	p.exact, p.days = true, *days
	return p
}

func monthsText(ms []int) string {
	if len(ms) == 12 {
		return "every month"
	}
	return names(ms, monthNames, 1)
}

// otherPlan describes a trigger that does not follow a calendar: nothing
// is expected of it.
func otherPlan(desc string) plan { return plan{desc: desc} }

// Schedule returns the task's schedule for the server and its zone. When
// every enabled trigger follows a calendar the server can compute (and
// they share their days and zone), it is a cron expression, or
// "@every <interval>" for a single trigger repeated indefinitely at an
// interval that does not divide a day; the zone is set when the triggers'
// times carry one. Otherwise it is a description of the triggers in
// words, on which the server expects no run.
func (t *Task) Schedule(now time.Time) (schedule, zone string) {
	var plans []plan
	tr := t.Triggers
	for i := range tr.Calendar {
		c := &tr.Calendar[i]
		if c.enabled() && !c.expired(now) {
			plans = append(plans, calendarPlan(c.TriggerBase, c, now))
		}
	}
	for _, tt := range tr.Time {
		if tt.enabled() && !tt.expired(now) {
			plans = append(plans, calendarPlan(tt.TriggerBase, nil, now))
		}
	}
	for _, b := range tr.Boot {
		if b.enabled() && !b.expired(now) {
			plans = append(plans, otherPlan("at system startup"))
		}
	}
	for _, l := range tr.Logon {
		if l.enabled() && !l.expired(now) {
			desc := "at log on of any user"
			if u := strings.TrimSpace(l.UserID); u != "" {
				desc = "at log on of " + u
			}
			plans = append(plans, otherPlan(desc))
		}
	}
	for _, b := range tr.Idle {
		if b.enabled() && !b.expired(now) {
			plans = append(plans, otherPlan("when the computer is idle"))
		}
	}
	for _, b := range tr.Event {
		if b.enabled() && !b.expired(now) {
			plans = append(plans, otherPlan("on an event"))
		}
	}
	for _, b := range tr.Registration {
		if b.enabled() && !b.expired(now) {
			plans = append(plans, otherPlan("when the task is created or modified"))
		}
	}
	for _, b := range tr.Session {
		if b.enabled() && !b.expired(now) {
			plans = append(plans, otherPlan("on a session state change"))
		}
	}
	if len(plans) == 0 {
		return "On demand only", ""
	}
	if expr, zone, ok := combine(plans); ok {
		return expr, zone
	}
	descs := make([]string, len(plans))
	for i, p := range plans {
		descs[i] = p.desc
	}
	s := strings.Join(descs, "; ")
	return strings.ToUpper(s[:1]) + s[1:], ""
}

// combine merges exact plans into one cron expression: same days, same
// zone, and start times that are every listed minute of every listed
// hour.
func combine(plans []plan) (string, string, bool) {
	for _, p := range plans {
		if !p.exact {
			return "", "", false
		}
	}
	if expr, ok := gridCron(plans); ok {
		return expr, plans[0].zone, true
	}
	if len(plans) == 1 && plans[0].every > 0 {
		d := plans[0].every
		if d%time.Hour == 0 {
			return fmt.Sprintf("@every %dh", d/time.Hour), plans[0].zone, true
		}
		return fmt.Sprintf("@every %dm", d/time.Minute), plans[0].zone, true
	}
	return "", "", false
}

// gridCron writes the plans' starts as one cron expression, when they
// share their days and zone and start at the same minutes of every hour
// they start in.
func gridCron(plans []plan) (string, bool) {
	times := map[int]bool{}
	for _, p := range plans {
		if p.times == nil || p.days != plans[0].days || p.zone != plans[0].zone {
			return "", false
		}
		for m := range p.times {
			times[m] = true
		}
	}
	byHour := map[int][]int{}
	for m := range times {
		byHour[m/60] = append(byHour[m/60], m%60)
	}
	var hours []int
	var minutes []int
	for h, ms := range byHour {
		sort.Ints(ms)
		hours = append(hours, h)
		if minutes == nil {
			minutes = ms
		} else if !equalInts(minutes, ms) {
			return "", false
		}
	}
	sort.Ints(hours)
	d := plans[0].days
	return strings.Join([]string{cronList(minutes, 0, 59), cronList(hours, 0, 23), d.dom, d.month, d.dow}, " "), true
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// cronList writes a sorted set of values as a cron field: "*" for the
// whole range, for three minutes or hours or more "a/step" (or "*/step")
// for every step from a to the end, else a list with runs of three or
// more as ranges.
func cronList(values []int, lo, hi int) string {
	sort.Ints(values)
	if len(values) == hi-lo+1 {
		return "*"
	}
	if len(values) >= 3 && lo == 0 && hi >= 23 {
		step := values[1] - values[0]
		ok := step > 1 && values[0]-lo < step && values[len(values)-1]+step > hi
		for i := 2; ok && i < len(values); i++ {
			ok = values[i]-values[i-1] == step
		}
		if ok {
			if values[0] == lo {
				return "*/" + strconv.Itoa(step)
			}
			return strconv.Itoa(values[0]) + "/" + strconv.Itoa(step)
		}
	}
	var parts []string
	for i := 0; i < len(values); {
		j := i
		for j+1 < len(values) && values[j+1] == values[j]+1 {
			j++
		}
		if j-i >= 2 {
			parts = append(parts, strconv.Itoa(values[i])+"-"+strconv.Itoa(values[j]))
		} else {
			for k := i; k <= j; k++ {
				parts = append(parts, strconv.Itoa(values[k]))
			}
		}
		i = j + 1
	}
	return strings.Join(parts, ",")
}
