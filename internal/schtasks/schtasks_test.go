package schtasks

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/achedon12/croncrow/internal/cronexpr"
	"github.com/achedon12/croncrow/internal/protocol"
)

var testNow = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func taskByPath(t *testing.T, tasks []Task, path string) *Task {
	t.Helper()
	for i := range tasks {
		if tasks[i].Path == path {
			return &tasks[i]
		}
	}
	t.Fatalf("no task %s", path)
	return nil
}

func TestParseTasksUTF8(t *testing.T) {
	tasks, err := ParseTasks(readFixture(t, "tasks-utf8.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 5 {
		t.Fatalf("tasks = %d", len(tasks))
	}
	nightly := taskByPath(t, tasks, `\Backups\Nightly database`)
	if nightly.Name() != "Nightly database" || nightly.User() != "SYSTEM" || !nightly.Enabled() {
		t.Errorf("nightly = %q %q %v", nightly.Name(), nightly.User(), nightly.Enabled())
	}
	if got := nightly.Command(); got != `"C:\Program Files\PostgreSQL\17\bin\pg_dump.exe" --format=custom --file=D:\backups\shop.dump shop` {
		t.Errorf("command = %s", got)
	}
	weekly := taskByPath(t, tasks, `\Reports\Weekly sales`)
	if weekly.Enabled() || weekly.User() != `CONTOSO\reports` {
		t.Errorf("weekly = %v %q", weekly.Enabled(), weekly.User())
	}
	sync := taskByPath(t, tasks, `\Sync every 5 minutes`)
	if sync.Command() != `C:\tools\sync.cmd; C:\tools\notify.exe done` || sync.User() != "Users" {
		t.Errorf("sync = %q %q", sync.Command(), sync.User())
	}
	// No URI: the path comes from the comment before the task.
	boot := taskByPath(t, tasks, `\Agent at boot`)
	if boot.Command() != "COM handler {A6BA00FE-40E8-477C-B713-C64A14F18ADB}" || boot.User() != "NETWORK SERVICE" {
		t.Errorf("boot = %q %q", boot.Command(), boot.User())
	}
}

func TestParseTasksUTF16(t *testing.T) {
	raw := readFixture(t, "tasks-utf16.xml")
	if raw[0] != 0xFF || raw[1] != 0xFE {
		t.Fatal("the fixture must be UTF-16 with a byte order mark")
	}
	tasks, err := ParseTasks(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 2 {
		t.Fatalf("tasks = %d", len(tasks))
	}
	c := taskByPath(t, tasks, `\Comptabilité\Clôture mensuelle`)
	if c.Name() != "Clôture mensuelle" || c.User() != `CONTOSO\léa` || c.Command() != `C:\Compta\clôture.exe /mois` {
		t.Errorf("task = %q %q %q", c.Name(), c.User(), c.Command())
	}
	// The same document without a byte order mark, in both byte orders.
	text := string(ToUTF8(raw))
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		u := utf16.Encode([]rune(text))
		b := make([]byte, 2*len(u))
		for i, v := range u {
			order.PutUint16(b[2*i:], v)
		}
		again, err := ParseTasks(b)
		if err != nil || len(again) != 2 || again[0].Path != tasks[0].Path {
			t.Errorf("%v: %d tasks, %v", order, len(again), err)
		}
	}
}

func TestToUTF8(t *testing.T) {
	if got := string(ToUTF8([]byte("\xEF\xBB\xBF<a/>"))); got != "<a/>" {
		t.Errorf("BOM kept: %q", got)
	}
	if got := string(ToUTF8([]byte("caf\xe9"))); got != "caf\uFFFD" {
		t.Errorf("invalid byte: %q", got)
	}
}

func TestFixtureSchedules(t *testing.T) {
	tasks, err := ParseTasks(readFixture(t, "tasks-utf8.xml"))
	if err != nil {
		t.Fatal(err)
	}
	utf16Tasks, err := ParseTasks(readFixture(t, "tasks-utf16.xml"))
	if err != nil {
		t.Fatal(err)
	}
	tasks = append(tasks, utf16Tasks...)
	for _, c := range []struct {
		path, schedule, zone string
	}{
		{`\Backups\Nightly database`, "30 2 * * *", ""},
		// Two triggers on the same days merge into one expression.
		{`\Reports\Weekly sales`, "0 8,18 * * 1,5", ""},
		// Every 5 minutes from 09:02 UTC, indefinitely.
		{`\Sync every 5 minutes`, "2/5 * * * *", "UTC"},
		{`\Agent at boot`, `At system startup; at log on of CONTOSO\alice`, ""},
		{`\Microsoft\Windows\Defrag\ScheduledDefrag`, "On demand only", ""},
		// Synchronized across time zones at +01:00.
		{`\Comptabilité\Clôture mensuelle`, "15 4 1,15 1,4,7,10 *", "Etc/GMT-1"},
		{`\Patch Tuesday`, "On the second Tue of every month at 22:00", ""},
	} {
		task := taskByPath(t, tasks, c.path)
		schedule, zone := task.Schedule(testNow)
		if schedule != c.schedule || zone != c.zone {
			t.Errorf("%s: schedule %q zone %q, want %q %q", c.path, schedule, zone, c.schedule, c.zone)
		}
	}
}

func boolp(b bool) *bool { return &b }

func rep(interval, duration string) *struct {
	Interval string `xml:"Interval"`
	Duration string `xml:"Duration"`
} {
	return &struct {
		Interval string `xml:"Interval"`
		Duration string `xml:"Duration"`
	}{interval, duration}
}

func daily(start string, n int) CalendarTrigger {
	c := CalendarTrigger{TriggerBase: TriggerBase{StartBoundary: start}}
	c.ByDay = &struct {
		DaysInterval int `xml:"DaysInterval"`
	}{n}
	return c
}

func weekly(start string, days ...int) CalendarTrigger {
	c := CalendarTrigger{TriggerBase: TriggerBase{StartBoundary: start}}
	c.ByWeek = &struct {
		WeeksInterval int        `xml:"WeeksInterval"`
		DaysOfWeek    daysOfWeek `xml:"DaysOfWeek"`
	}{WeeksInterval: 1}
	set := []**struct{}{&c.ByWeek.DaysOfWeek.Sunday, &c.ByWeek.DaysOfWeek.Monday, &c.ByWeek.DaysOfWeek.Tuesday,
		&c.ByWeek.DaysOfWeek.Wednesday, &c.ByWeek.DaysOfWeek.Thursday, &c.ByWeek.DaysOfWeek.Friday, &c.ByWeek.DaysOfWeek.Saturday}
	for _, d := range days {
		*set[d] = &struct{}{}
	}
	return c
}

func TestTriggerToCron(t *testing.T) {
	withRep := func(c CalendarTrigger, interval, duration string) CalendarTrigger {
		c.Repetition = rep(interval, duration)
		return c
	}
	monthly := func(days ...string) CalendarTrigger {
		c := CalendarTrigger{TriggerBase: TriggerBase{StartBoundary: "2026-01-01T06:00:00"}}
		c.ByMonth = &struct {
			DaysOfMonth struct {
				Day []string `xml:"Day"`
			} `xml:"DaysOfMonth"`
			Months months `xml:"Months"`
		}{}
		c.ByMonth.DaysOfMonth.Day = days
		return c
	}
	disabled := daily("2026-01-01T05:00:00", 1)
	disabled.Enabled = boolp(false)
	expired := daily("2026-01-01T05:00:00", 1)
	expired.EndBoundary = "2026-06-01T00:00:00"
	delayed := daily("2026-01-01T05:00:00", 1)
	delayed.RandomDelay = "PT30M"
	for _, c := range []struct {
		name     string
		calendar []CalendarTrigger
		time     []TimeTrigger
		want     string
		zone     string
	}{
		{"every 2 days", []CalendarTrigger{daily("2026-01-01T03:00:00", 2)}, nil, "Every 2 days at 03:00", ""},
		{"office hours", []CalendarTrigger{withRep(daily("2026-01-01T09:00:00", 1), "PT15M", "PT8H")}, nil, "*/15 9-16 * * *", ""},
		{"hourly from 09:20", []CalendarTrigger{withRep(daily("2026-01-01T09:20:00", 1), "PT1H", "")}, nil, "20 * * * *", ""},
		{"every 7 minutes", []CalendarTrigger{withRep(daily("2026-01-01T00:00:00", 1), "PT7M", "")}, nil, "@every 7m", ""},
		{"every 90 minutes", nil, []TimeTrigger{{TriggerBase{StartBoundary: "2026-01-01T00:00:00", Repetition: rep("PT90M", "")}}}, "@every 90m", ""},
		{"across midnight every day", []CalendarTrigger{withRep(daily("2026-01-01T22:00:00", 1), "PT1H", "PT4H")}, nil, "0 0,1,22,23 * * *", ""},
		{"across midnight on some days", []CalendarTrigger{withRep(weekly("2026-01-01T22:00:00", 1), "PT1H", "PT4H")}, nil,
			"Every week on Mon at 22:00, then every 1 hour for 4 hours", ""},
		{"weekdays", []CalendarTrigger{weekly("2026-01-05T07:45:00", 1, 2, 3, 4, 5)}, nil, "45 7 * * 1-5", ""},
		{"different days", []CalendarTrigger{weekly("2026-01-05T07:00:00", 1), weekly("2026-01-05T08:00:00", 2)}, nil,
			"Every week on Mon at 07:00; every week on Tue at 08:00", ""},
		{"times that are not a grid", []CalendarTrigger{daily("2026-01-01T08:00:00", 1), daily("2026-01-01T12:30:00", 1)}, nil,
			"Every day at 08:00; every day at 12:30", ""},
		{"last day of the month", []CalendarTrigger{monthly("1", "Last")}, nil, "On day 1, last of every month at 06:00", ""},
		{"first of the month", []CalendarTrigger{monthly("1")}, nil, "0 6 1 * *", ""},
		{"once", nil, []TimeTrigger{{TriggerBase{StartBoundary: "2026-12-20T10:00:00"}}}, "Once at 2026-12-20 10:00, starting 2026-12-20", ""},
		{"disabled trigger", []CalendarTrigger{disabled, daily("2026-01-01T06:00:00", 1)}, nil, "0 6 * * *", ""},
		{"expired trigger", []CalendarTrigger{expired}, nil, "On demand only", ""},
		{"random delay", []CalendarTrigger{delayed}, nil, "Every day at 05:00, with a random delay of up to 30 minutes", ""},
		{"not started yet", []CalendarTrigger{daily("2027-02-01T05:00:00", 1)}, nil, "Every day at 05:00, starting 2027-02-01", ""},
		{"UTC", []CalendarTrigger{daily("2026-01-01T05:00:00Z", 1)}, nil, "0 5 * * *", "UTC"},
		{"negative offset", []CalendarTrigger{daily("2026-01-01T05:00:00-05:00", 1)}, nil, "0 5 * * *", "Etc/GMT+5"},
		{"half-hour offset", []CalendarTrigger{daily("2026-01-01T05:00:00+05:30", 1)}, nil, "Every day at 05:00", ""},
		{"fractional seconds", []CalendarTrigger{daily("2026-01-01T05:10:00.123", 1)}, nil, "10 5 * * *", ""},
	} {
		task := Task{Triggers: Triggers{Calendar: c.calendar, Time: c.time}}
		got, zone := task.Schedule(testNow)
		if got != c.want || zone != c.zone {
			t.Errorf("%s: %q %q, want %q %q", c.name, got, zone, c.want, c.zone)
			continue
		}
		if strings.ContainsAny(got[:1], "0123456789*@") {
			if _, err := cronexpr.ParseExtended(got); err != nil {
				t.Errorf("%s: %q does not parse: %v", c.name, got, err)
			}
		}
	}
}

func TestOfficeHoursRunTimes(t *testing.T) {
	// The expression gives the very starts the trigger makes.
	s := cronexpr.MustParse("*/15 9-16 * * *")
	day := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	got := s.Between(day, day.Add(24*time.Hour), 100)
	if len(got) != 32 || got[0].Format("15:04") != "09:00" || got[len(got)-1].Format("15:04") != "16:45" {
		t.Errorf("%d starts, %v .. %v", len(got), got[0], got[len(got)-1])
	}
}

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{"PT5M": 5 * time.Minute, "PT1H30M": 90 * time.Minute, "P1D": 24 * time.Hour,
		"P1W": 7 * 24 * time.Hour, "P1DT2H": 26 * time.Hour, "PT30S": 30 * time.Second} {
		if got, ok := parseDuration(in); !ok || got != want {
			t.Errorf("%s = %v %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "P", "PT", "P1M", "P1Y", "5M", "PT-5M"} {
		if _, ok := parseDuration(in); ok {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		pattern, path string
		want          bool
	}{
		{`\Microsoft\`, `\Microsoft\Windows\Defrag\ScheduledDefrag`, true},
		{`\microsoft\`, `\Microsoft\Windows\Defrag\ScheduledDefrag`, true},
		{`\Microsoft\`, `\MicrosoftEdgeUpdateTaskMachineUA`, false},
		{`\Microsoft*`, `\MicrosoftEdgeUpdateTaskMachineUA`, true},
		{`\Backups\Nightly database`, `\Backups\Nightly database`, true},
		{`\Backups\Nightly`, `\Backups\Nightly database`, false},
		{`*\Nightly*`, `\Backups\Nightly database`, true},
		{``, `\x`, false},
	} {
		if got := Match(c.pattern, c.path); got != c.want {
			t.Errorf("Match(%q, %q) = %v", c.pattern, c.path, got)
		}
	}
	s := &Source{Include: []string{`\Microsoft\Windows\Backup\`}, Exclude: DefaultExclude}
	if s.Wanted(`\Microsoft\Windows\Defrag\ScheduledDefrag`) || !s.Wanted(`\Microsoft\Windows\Backup\Full`) || !s.Wanted(`\Mine`) {
		t.Error("include and exclude")
	}
}

// fakeRunner answers the tools from fixtures and records the calls.
type fakeRunner struct {
	tasks  []byte
	events func(args []string) []byte
	gl     string
	calls  [][]string
	err    error
}

func (f *fakeRunner) Output(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	if f.err != nil {
		return nil, f.err
	}
	switch {
	case name == "schtasks":
		return f.tasks, nil
	case name == "wevtutil" && args[0] == "gl":
		return []byte(f.gl), nil
	case name == "wevtutil" && args[0] == "qe":
		return f.events(args), nil
	}
	return nil, errors.New("unexpected tool " + name)
}

func TestSourceJobs(t *testing.T) {
	r := &fakeRunner{tasks: readFixture(t, "tasks-utf8.xml")}
	s := &Source{Runner: r, Exclude: DefaultExclude, Now: func() time.Time { return testNow }, Location: time.UTC}
	jobs, err := s.Jobs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 4 {
		t.Fatalf("jobs = %d (Microsoft's tasks are left out)", len(jobs))
	}
	if got := r.calls[0]; strings.Join(got, " ") != "schtasks /query /xml ONE" {
		t.Errorf("call = %v", got)
	}
	var weekly protocol.Job
	for _, j := range jobs {
		if j.Source == `\Reports\Weekly sales` {
			weekly = j
		}
		if j.Type != protocol.JobSchTask || len(j.Key) != 16 || j.Trackable || j.FullTracking {
			t.Errorf("job = %+v", j)
		}
	}
	if weekly.Description != "Weekly sales" || !weekly.Suspended || weekly.User != `CONTOSO\reports` || weekly.Key != JobKey(`\REPORTS\Weekly Sales`) {
		t.Errorf("weekly = %+v", weekly)
	}
}

func TestSourceRuns(t *testing.T) {
	dir := t.TempDir()
	all := readFixture(t, "events.xml")
	var queries []string
	r := &fakeRunner{gl: "name: Microsoft-Windows-TaskScheduler/Operational\r\nenabled: true\r\n", events: func(args []string) []byte {
		queries = append(queries, args[2])
		if strings.Contains(args[2], "EventRecordID > 40250") {
			return nil
		}
		if strings.Contains(args[2], "EventRecordID > ") {
			t.Errorf("unexpected query %s", args[2])
		}
		return all
	}}
	newSource := func() *Source {
		return &Source{Runner: r, StateDir: dir, Exclude: DefaultExclude}
	}
	s := newSource()
	runs, commit, err := s.Runs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(queries[0], "timediff(@SystemTime) <= 86400000") {
		t.Errorf("first query = %s", queries[0])
	}
	for _, c := range r.calls {
		if c[0] == "wevtutil" && c[1] == "qe" && (c[4] != "/f:xml" || c[5] != "/rd:false" || c[6] != "/c:500") {
			t.Errorf("call = %v", c)
		}
	}
	nightly, sync, weekly := JobKey(`\Backups\Nightly database`), JobKey(`\Sync every 5 minutes`), JobKey(`\Reports\Weekly sales`)
	type want struct {
		id, key string
		ended   bool
		code    int
		output  string
	}
	wants := []want{
		{"schtask-5d1d3b45-0b4f-4e2c-9d4b-2f6a2c1e8a10", nightly, false, 0, ""},
		// The action's exit code (event 201) is the run's.
		{"schtask-5d1d3b45-0b4f-4e2c-9d4b-2f6a2c1e8a10", nightly, true, 2, ""},
		{"schtask-r40230", weekly, true, 2147943726, "could not start the task: result code 0x8007052E"},
		{"schtask-aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", sync, false, 0, ""},
		{"schtask-aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", sync, true, 2147942402, "an action of the task could not start: result code 0x80070002"},
		{"schtask-0f0f0f0f-1e1e-2d2d-3c3c-4b4b4b4b4b4b", nightly, false, 0, ""},
	}
	if len(runs) != len(wants) {
		t.Fatalf("runs = %d: %+v", len(runs), runs)
	}
	for i, w := range wants {
		ev := runs[i]
		if ev.RunID != w.id || ev.JobKey != w.key || ev.Source != protocol.SourceTaskScheduler || (ev.EndedAt != nil) != w.ended {
			t.Errorf("run %d = %+v", i, ev)
			continue
		}
		if w.ended && (ev.ExitCode == nil || *ev.ExitCode != w.code || !strings.Contains(ev.Output, w.output)) {
			t.Errorf("run %d: exit %v output %q", i, ev.ExitCode, ev.Output)
		}
	}
	if d := runs[1].EndedAt.Sub(runs[1].StartedAt); d < 11*time.Minute || d > 12*time.Minute {
		t.Errorf("duration = %v", d)
	}

	// Not committed (the server was not reached, the spool failed): read
	// again from the same place.
	again, _, err := s.Runs(context.Background())
	if err != nil || len(again) != len(wants) {
		t.Fatalf("again = %d %v", len(again), err)
	}
	if err := commit(); err != nil {
		t.Fatal(err)
	}

	// After a restart, the next read starts after the last record, and the
	// run still going is remembered.
	s = newSource()
	queries = nil
	runs, _, err = s.Runs(context.Background())
	if err != nil || len(runs) != 0 {
		t.Fatalf("runs after restart = %+v %v", runs, err)
	}
	if !strings.Contains(queries[0], "EventRecordID > 40250") {
		t.Errorf("query = %s", queries[0])
	}
	if _, ok := s.state.Running["0f0f0f0f-1e1e-2d2d-3c3c-4b4b4b4b4b4b"]; !ok {
		t.Error("running instance forgotten")
	}
}

func TestSourceRunsAfterLogCleared(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(`{"last_record":99999,"running":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	newest := []byte(`<Event><System><EventID>100</EventID><EventRecordID>12</EventRecordID><TimeCreated SystemTime='2026-12-18T10:00:00Z'/></System><EventData><Data Name='TaskName'>\x</Data><Data Name='InstanceId'>{0f0f0f0f-1e1e-2d2d-3c3c-4b4b4b4b4b4b}</Data></EventData></Event>`)
	r := &fakeRunner{events: func(args []string) []byte {
		if args[4] == "/rd:true" {
			return newest
		}
		return nil
	}}
	s := &Source{Runner: r, StateDir: dir}
	_, commit, err := s.Runs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_ = commit()
	if s.state.LastRecord != 0 {
		t.Errorf("last record = %d, want a fresh start", s.state.LastRecord)
	}
}

func TestSourceToolError(t *testing.T) {
	r := &fakeRunner{err: errors.New("access denied")}
	s := &Source{Runner: r, StateDir: t.TempDir()}
	if _, err := s.Jobs(context.Background()); err == nil {
		t.Error("jobs: no error")
	}
	if _, commit, err := s.Runs(context.Background()); err == nil || commit != nil {
		t.Error("runs: no error")
	}
}

func TestStateBounds(t *testing.T) {
	st := &state{Running: map[string]running{}}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < maxRunning+10; i++ {
		st.Running[strings.Repeat("0", 8)+"-"+time.Duration(i).String()] = running{Started: base.Add(time.Duration(i) * time.Second)}
	}
	for i := 0; i < maxEnded+5; i++ {
		st.Ended = append(st.Ended, "x")
	}
	st.trim()
	if len(st.Running) != maxRunning || len(st.Ended) != maxEnded {
		t.Fatalf("running %d ended %d", len(st.Running), len(st.Ended))
	}
	for _, r := range st.Running {
		if r.Started.Before(base.Add(10 * time.Second)) {
			t.Fatal("kept one of the oldest")
		}
	}
}

func TestCapped(t *testing.T) {
	c := &capped{max: 4}
	_, _ = c.Write([]byte("abc"))
	_, _ = c.Write([]byte("def"))
	if c.buf.String() != "abcd" || !c.over {
		t.Errorf("%q %v", c.buf.String(), c.over)
	}
}

func TestIANAZone(t *testing.T) {
	if IANAZone("Romance Standard Time") != "Europe/Paris" || IANAZone("UTC") != "Etc/UTC" || IANAZone("nope") != "" {
		t.Error("zones")
	}
	for win, iana := range windowsZones {
		if _, err := time.LoadLocation(iana); err != nil {
			t.Errorf("%s: %s: %v", win, iana, err)
		}
	}
}

func TestEventResultCodeBounds(t *testing.T) {
	ev := func(code string) string {
		return `<Event><System><EventID>201</EventID><TimeCreated SystemTime='2026-12-18T02:41:12Z'/><EventRecordID>7</EventRecordID></System>` +
			`<EventData><Data Name='TaskName'>\T</Data><Data Name='ResultCode'>` + code + `</Data></EventData></Event>`
	}
	for code, want := range map[string]int64{
		"0":           0,
		"2147943726":  2147943726,
		"0x8004131F":  0x8004131F,
		"-2147216609": 0x8004131F,
		"4294967296":  -1, // wider than 32 bits: dropped
		"-2147483649": -1,
	} {
		evs, err := ParseEvents([]byte(ev(code)))
		if err != nil || len(evs) != 1 {
			t.Fatalf("%s: %v %v", code, evs, err)
		}
		got := evs[0].ResultCode
		switch {
		case want < 0 && got != nil:
			t.Errorf("%s: got %d, want none", code, *got)
		case want >= 0 && (got == nil || int64(*got) != want):
			t.Errorf("%s: got %v, want %d", code, got, want)
		}
	}
}
