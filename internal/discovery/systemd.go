package discovery

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// ListedTimer is one row of `systemctl list-timers`.
type ListedTimer struct {
	Unit      string
	Activates string
	Next      *time.Time
	Last      *time.Time
}

type listTimersJSON struct {
	Next      *int64 `json:"next"`
	Last      *int64 `json:"last"`
	Unit      string `json:"unit"`
	Activates string `json:"activates"`
}

func usecTime(v *int64) *time.Time {
	if v == nil || *v <= 0 {
		return nil
	}
	t := time.UnixMicro(*v).UTC()
	return &t
}

// ParseListTimersJSON parses `systemctl list-timers --all --output=json`.
func ParseListTimersJSON(data []byte) ([]ListedTimer, error) {
	var rows []listTimersJSON
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	out := make([]ListedTimer, 0, len(rows))
	for _, r := range rows {
		if r.Unit == "" {
			continue
		}
		out = append(out, ListedTimer{Unit: r.Unit, Activates: r.Activates, Next: usecTime(r.Next), Last: usecTime(r.Last)})
	}
	return out, nil
}

// ParseListTimersText extracts timer and activated unit names from the
// table printed by older systemctl versions. Times are read later from
// `systemctl show`, which is easier to parse reliably.
func ParseListTimersText(data []byte) []ListedTimer {
	var out []ListedTimer
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		for i, f := range fields {
			if strings.HasSuffix(f, ".timer") {
				lt := ListedTimer{Unit: f}
				if i+1 < len(fields) {
					lt.Activates = fields[i+1]
				}
				out = append(out, lt)
				break
			}
		}
	}
	return out
}

// ParseShow parses `systemctl show` output for one or several units.
// Blocks are separated by blank lines. Repeated keys are joined with "\n".
func ParseShow(data []byte) []map[string]string {
	var out []map[string]string
	cur := map[string]string{}
	flush := func() {
		if len(cur) > 0 {
			out = append(out, cur)
		}
		cur = map[string]string{}
	}
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if prev, exists := cur[k]; exists && prev != "" {
			cur[k] = prev + "\n" + v
		} else {
			cur[k] = v
		}
	}
	flush()
	return out
}

// ParseSystemdTime parses timestamps as printed by systemctl show:
// "Fri 2026-12-19 00:00:00 CET", "@1734567890" (--timestamp=unix), or
// empty / "n/a" for none.
func ParseSystemdTime(s string, loc *time.Location) *time.Time {
	s = strings.TrimSpace(s)
	if s == "" || s == "n/a" || s == "0" {
		return nil
	}
	if strings.HasPrefix(s, "@") {
		secs, err := strconv.ParseInt(s[1:], 10, 64)
		if err != nil || secs <= 0 {
			return nil
		}
		t := time.Unix(secs, 0).UTC()
		return &t
	}
	if loc == nil {
		loc = time.Local
	}
	for _, layout := range []string{"Mon 2006-01-02 15:04:05 MST", "Mon 2006-01-02 15:04:05", "2006-01-02 15:04:05 MST"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			// Abbreviations unknown to loc parse with a zero offset; when
			// the abbreviation is UTC that is correct, otherwise assume the
			// host zone.
			if name, off := t.Zone(); off == 0 && name != "UTC" && name != "GMT" && strings.Contains(layout, "MST") {
				t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, loc)
			}
			u := t.UTC()
			return &u
		}
	}
	return nil
}

// TimerSchedule turns TimersCalendar / TimersMonotonic properties into a
// readable list such as "OnCalendar=daily; OnBootSec=15min".
func TimerSchedule(calendar, monotonic string) string {
	var parts []string
	for _, prop := range []string{calendar, monotonic} {
		for _, block := range strings.Split(prop, "\n") {
			block = strings.Trim(strings.TrimSpace(block), "{}")
			for _, item := range strings.Split(block, ";") {
				item = strings.TrimSpace(item)
				k, v, ok := strings.Cut(item, "=")
				if !ok || k == "next_elapse" || v == "" {
					continue
				}
				k = strings.Replace(k, "USec", "Sec", 1)
				parts = append(parts, k+"="+v)
			}
		}
	}
	return strings.Join(parts, "; ")
}

// ExecStartCommand extracts the argv of each ExecStart entry.
func ExecStartCommand(execStart string) string {
	var cmds []string
	for _, block := range strings.Split(execStart, "\n") {
		i := strings.Index(block, "argv[]=")
		if i < 0 {
			continue
		}
		rest := block[i+len("argv[]="):]
		if j := strings.Index(rest, " ;"); j >= 0 {
			rest = rest[:j]
		}
		if c := strings.TrimSpace(rest); c != "" {
			cmds = append(cmds, c)
		}
	}
	return strings.Join(cmds, "; ")
}

// TimerJobs lists systemd timers and the services they activate.
func (d *Discoverer) TimerJobs() ([]protocol.Job, error) {
	if d.Exec == nil {
		return nil, errors.New("no command runner")
	}
	var listed []ListedTimer
	if out, err := d.Exec.Output("systemctl", "list-timers", "--all", "--no-pager", "--output=json"); err == nil {
		if rows, perr := ParseListTimersJSON(out); perr == nil {
			listed = rows
		}
	}
	if listed == nil {
		out, err := d.Exec.Output("systemctl", "list-timers", "--all", "--no-pager", "--no-legend")
		if err != nil {
			return nil, fmt.Errorf("systemctl list-timers: %w", err)
		}
		listed = ParseListTimersText(out)
	}
	if len(listed) == 0 {
		return nil, nil
	}

	timerNames := make([]string, 0, len(listed))
	for _, l := range listed {
		timerNames = append(timerNames, l.Unit)
	}
	args := append([]string{"show", "--no-pager", "-p", "Id,Description,TimersCalendar,TimersMonotonic,NextElapseUSecRealtime,LastTriggerUSec,Unit,ActiveState"}, timerNames...)
	out, err := d.Exec.Output("systemctl", args...)
	if err != nil {
		return nil, fmt.Errorf("systemctl show timers: %w", err)
	}
	timerProps := ShowByID(out)

	var services []string
	for _, l := range listed {
		svc := l.Activates
		if p := timerProps[l.Unit]; p != nil && p["Unit"] != "" {
			svc = p["Unit"]
		}
		if svc != "" {
			services = append(services, svc)
		}
	}
	serviceProps := map[string]map[string]string{}
	if len(services) > 0 {
		args := append([]string{"show", "--no-pager", "-p", "Id,Description,ExecStart,User"}, services...)
		if out, err := d.Exec.Output("systemctl", args...); err == nil {
			serviceProps = ShowByID(out)
		}
	}

	return BuildTimerJobs(listed, timerProps, serviceProps, d.Location), nil
}

// ShowByID indexes `systemctl show` blocks by unit name.
func ShowByID(data []byte) map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, p := range ParseShow(data) {
		out[p["Id"]] = p
	}
	return out
}

// BuildTimerJobs makes the jobs of listed timers from the properties of
// the timers and of the services they activate (systemctl show, by unit
// name), timestamps read in loc.
func BuildTimerJobs(listed []ListedTimer, timerProps, serviceProps map[string]map[string]string, loc *time.Location) []protocol.Job {
	jobs := make([]protocol.Job, 0, len(listed))
	for _, l := range listed {
		tp := timerProps[l.Unit]
		svc := l.Activates
		if tp != nil && tp["Unit"] != "" {
			svc = tp["Unit"]
		}
		sp := serviceProps[svc]
		job := protocol.Job{
			Key:     JobKey("timer", l.Unit),
			Type:    protocol.JobTimer,
			Source:  l.Unit,
			Unit:    l.Unit,
			Service: svc,
			User:    "root",
		}
		if tp != nil {
			job.Schedule = TimerSchedule(tp["TimersCalendar"], tp["TimersMonotonic"])
			job.Description = tp["Description"]
			job.NextRunAt = ParseSystemdTime(tp["NextElapseUSecRealtime"], loc)
			job.LastRunAt = ParseSystemdTime(tp["LastTriggerUSec"], loc)
		}
		if l.Next != nil {
			job.NextRunAt = l.Next
		}
		if l.Last != nil {
			job.LastRunAt = l.Last
		}
		if sp != nil {
			job.Command = ExecStartCommand(sp["ExecStart"])
			if u := sp["User"]; u != "" {
				job.User = u
			}
			if job.Description == "" {
				job.Description = sp["Description"]
			}
		}
		jobs = append(jobs, job)
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].Unit < jobs[j].Unit })
	return jobs
}
