// Package launchd reports the scheduled jobs of macOS's launchd: the
// property lists in /Library/LaunchDaemons, /Library/LaunchAgents and each
// user's ~/Library/LaunchAgents that start a program on a calendar
// (StartCalendarInterval) or at an interval (StartInterval), with their
// runs from the unified log and their output from the files the job
// writes (StandardOutPath, StandardErrorPath). It only reads: nothing is
// loaded, started or changed.
package launchd

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/plist"
)

// CalendarEntry is one dictionary of StartCalendarInterval: a field left
// out matches every value, like "*" in a crontab.
type CalendarEntry struct {
	Minute, Hour, Day, Weekday, Month *int
}

// Def is a launchd job definition, the keys Croncrow reads.
type Def struct {
	Label         string
	Program       string
	Arguments     []string
	StartInterval int64
	Calendar      []CalendarEntry
	UserName      string
	Disabled      bool
	StdoutPath    string
	StderrPath    string
}

// ErrNoLabel is returned for a property list without a Label.
var ErrNoLabel = errors.New("launchd: no Label")

// ParseDef decodes a job's property list (XML or binary).
func ParseDef(data []byte) (Def, error) {
	v, err := plist.Decode(data)
	if err != nil {
		return Def{}, err
	}
	m, ok := plist.Dict(v)
	if !ok {
		return Def{}, fmt.Errorf("launchd: the property list is not a dictionary")
	}
	d := Def{
		Label:      plist.String(m, "Label"),
		Program:    plist.String(m, "Program"),
		UserName:   plist.String(m, "UserName"),
		Disabled:   plist.Bool(m, "Disabled"),
		StdoutPath: plist.String(m, "StandardOutPath"),
		StderrPath: plist.String(m, "StandardErrorPath"),
	}
	if d.Label == "" {
		return Def{}, ErrNoLabel
	}
	d.Arguments, _ = plist.Strings(m, "ProgramArguments")
	if n, ok := plist.Int(m, "StartInterval"); ok && n > 0 {
		d.StartInterval = n
	}
	switch c := m["StartCalendarInterval"].(type) {
	case map[string]any:
		d.Calendar = []CalendarEntry{calendarEntry(c)}
	case []any:
		for _, e := range c {
			if em, ok := e.(map[string]any); ok {
				d.Calendar = append(d.Calendar, calendarEntry(em))
			}
		}
	}
	return d, nil
}

func calendarEntry(m map[string]any) CalendarEntry {
	get := func(k string) *int {
		n, ok := plist.Int(m, k)
		if !ok || n < -1 || n > 1<<20 {
			return nil
		}
		v := int(n)
		return &v
	}
	return CalendarEntry{Minute: get("Minute"), Hour: get("Hour"), Day: get("Day"), Weekday: get("Weekday"), Month: get("Month")}
}

// Scheduled reports whether the job starts on a calendar or an interval.
func (d Def) Scheduled() bool { return d.Schedule() != "" }

// Command is the command line the job runs, each argument quoted for a
// shell when needed. ProgramArguments[0] is only the process name when
// Program is set.
func (d Def) Command() string {
	args := d.Arguments
	if d.Program != "" {
		if len(args) > 0 {
			args = args[1:]
		}
		args = append([]string{d.Program}, args...)
	}
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = shellWord(a)
	}
	return strings.Join(quoted, " ")
}

func shellWord(s string) string {
	if s == "" {
		return "''"
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:,+@%", r)) {
			return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
		}
	}
	return s
}

// Schedule is the job's schedule as Croncrow stores it: a cron expression
// when its calendar intervals make one exactly, "@every <interval>" for
// StartInterval, the cron expressions of each calendar dictionary joined
// by "; " otherwise (shown as they are; no run is then expected at a
// given time).
func (d Def) Schedule() string {
	var parts []string
	if c := calendarSchedule(d.Calendar); c != "" {
		parts = append(parts, c)
	}
	if d.StartInterval > 0 {
		parts = append(parts, "@every "+interval(time.Duration(d.StartInterval)*time.Second))
	}
	return strings.Join(parts, "; ")
}

// interval writes a duration the shortest way: 1h, 90m, 45s.
func interval(d time.Duration) string {
	switch {
	case d%time.Hour == 0:
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	case d%time.Minute == 0:
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	}
	return strconv.FormatInt(int64(d/time.Second), 10) + "s"
}

// field limits, in cron order: minute, hour, day of month, month, day of
// week.
var fieldRange = [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}

// fields returns an entry's values in cron order, -1 for a wildcard, and
// false when a value is out of range (launchd ignores such an entry).
func (e CalendarEntry) fields() ([5]int, bool) {
	out := [5]int{-1, -1, -1, -1, -1}
	for i, p := range []*int{e.Minute, e.Hour, e.Day, e.Month, e.Weekday} {
		if p == nil {
			continue
		}
		v := *p
		if v < fieldRange[i][0] || v > fieldRange[i][1] {
			return out, false
		}
		if i == 4 && v == 7 {
			v = 0 // Sunday is 0 or 7
		}
		out[i] = v
	}
	return out, true
}

func cronOf(f [5]int) string {
	s := make([]string, 5)
	for i, v := range f {
		if v < 0 {
			s[i] = "*"
		} else {
			s[i] = strconv.Itoa(v)
		}
	}
	return strings.Join(s, " ")
}

// calendarSchedule turns StartCalendarInterval dictionaries into one cron
// expression when they form a grid (every combination of the values of
// each field, with the same fields left out): {Hour 8, Weekday 1} and
// {Hour 8, Weekday 5} make "0 8 * * 1,5". Other sets are listed one cron
// expression each.
func calendarSchedule(entries []CalendarEntry) string {
	seen := map[[5]int]bool{}
	var list [][5]int
	for _, e := range entries {
		f, ok := e.fields()
		if !ok || seen[f] {
			continue
		}
		seen[f] = true
		list = append(list, f)
	}
	if len(list) == 0 {
		return "" // launchd ignores every entry: never started
	}
	if len(list) == 1 {
		return cronOf(list[0])
	}
	var values [5]map[int]bool
	for i := range values {
		values[i] = map[int]bool{}
	}
	for _, f := range list {
		for i, v := range f {
			values[i][v] = true
		}
	}
	product := 1
	grid := true
	for i := range values {
		if len(values[i]) > 1 && values[i][-1] {
			grid = false // a field both set and left out
		}
		product *= len(values[i])
	}
	if grid && product == len(list) {
		s := make([]string, 5)
		for i := range values {
			if values[i][-1] {
				s[i] = "*"
				continue
			}
			nums := make([]int, 0, len(values[i]))
			for v := range values[i] {
				nums = append(nums, v)
			}
			sort.Ints(nums)
			strs := make([]string, len(nums))
			for j, n := range nums {
				strs[j] = strconv.Itoa(n)
			}
			s[i] = strings.Join(strs, ",")
		}
		return strings.Join(s, " ")
	}
	out := make([]string, len(list))
	for i, f := range list {
		out[i] = cronOf(f)
	}
	return strings.Join(out, "; ")
}
