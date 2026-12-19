package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

func TestCheckHolidayEntry(t *testing.T) {
	for _, ok := range []HolidayEntry{
		{Kind: HolidayKindHoliday, Start: "2026-12-25"},
		{Kind: HolidayKindHoliday, Start: "2026-12-24", End: "2026-12-26"},
		{Kind: HolidayKindHoliday, Start: "2028-01-01", End: "2028-12-31"},
		{Kind: HolidayKindFreeze, Start: "2026-12-20T18:00", End: "2027-01-04T08:00"},
	} {
		if err := CheckHolidayEntry(&ok); err != nil {
			t.Errorf("%+v: %v", ok, err)
		}
	}
	for _, bad := range []HolidayEntry{
		{Kind: "vacation", Start: "2026-12-25"},
		{Kind: HolidayKindHoliday, Start: "25/12/2026"},
		{Kind: HolidayKindHoliday, Start: "2026-02-30"},
		{Kind: HolidayKindHoliday, Start: "2026-12-26", End: "2026-12-25"},
		{Kind: HolidayKindHoliday, Start: "2026-01-01", End: "2027-06-01"},
		{Kind: HolidayKindHoliday, Start: "1969-12-31"},
		{Kind: HolidayKindHoliday, Start: "2026-12-25T10:00"},
		{Kind: HolidayKindFreeze, Start: "2026-12-20", End: "2026-12-21"},
		{Kind: HolidayKindFreeze, Start: "2026-12-20T18:00", End: "2026-12-20T18:00"},
		{Kind: HolidayKindFreeze, Start: "2026-12-20T18:00"},
		{Kind: HolidayKindFreeze, Start: "2299-12-20T18:00", End: "2299-12-21T18:00"},
	} {
		if err := CheckHolidayEntry(&bad); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestHolidayEntryCovers(t *testing.T) {
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	h := HolidayEntry{Kind: HolidayKindHoliday, Start: "2026-07-16", End: "2026-07-17"}
	for at, want := range map[string]bool{
		"2026-07-15T14:59:59Z": false, "2026-07-15T15:00:00Z": true, "2026-07-17T14:59:00Z": true, "2026-07-17T15:00:00Z": false,
	} {
		ts, _ := time.Parse(time.RFC3339, at)
		if h.Covers(ts, tokyo) != want {
			t.Errorf("holiday at %s: %v", at, !want)
		}
	}
	start, end := h.Span(tokyo)
	if !start.Equal(time.Date(2026, 7, 15, 15, 0, 0, 0, time.UTC)) || !end.Equal(time.Date(2026, 7, 17, 15, 0, 0, 0, time.UTC)) {
		t.Fatalf("span %v %v", start, end)
	}
	f := HolidayEntry{Kind: HolidayKindFreeze, Start: "2026-12-20T18:00", End: "2026-12-21T08:00"}
	for at, want := range map[string]bool{"2026-12-20T08:59:00Z": false, "2026-12-20T09:00:00Z": true, "2026-12-20T22:59:00Z": true, "2026-12-20T23:00:00Z": false} {
		ts, _ := time.Parse(time.RFC3339, at)
		if f.Covers(ts, tokyo) != want {
			t.Errorf("freeze at %s: %v", at, !want)
		}
	}
}

func TestHolidayCalendarsStore(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	if err := s.SyncInventory(ctx, h.ID, []protocol.Job{
		{Key: "a", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/a"},
		{Key: "b", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/b"},
		{Key: "c", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/c"},
	}); err != nil {
		t.Fatal(err)
	}
	a, _ := s.JobByKey(ctx, h.ID, "a")
	b, _ := s.JobByKey(ctx, h.ID, "b")
	c, _ := s.JobByKey(ctx, h.ID, "c")
	other, err := s.CreateTeam(ctx, "Data")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetJobTags(ctx, b.ID, []string{"reports"}); err != nil {
		t.Fatal(err)
	}
	id, err := s.CreateHolidayCalendar(ctx, HolidayCalendarInput{TeamID: DefaultTeamID, Name: "France", Timezone: "Europe/Paris", Tags: []string{"reports", "web"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AttachHolidayJob(ctx, id, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddHolidayEntry(ctx, id, HolidayEntry{Kind: HolidayKindHoliday, Label: "Christmas", Start: "2026-12-25", End: "2026-12-25"}); err != nil {
		t.Fatal(err)
	}
	otherCal, err := s.CreateHolidayCalendar(ctx, HolidayCalendarInput{TeamID: other.ID, Name: "Data", Timezone: "UTC", Tags: []string{"reports"}})
	if err != nil {
		t.Fatal(err)
	}

	// Covered: a (attached), b (its tag); c only once its host carries
	// the tag "web". The other team's calendar on "reports" covers none.
	for _, j := range []*Job{a, b} {
		list, err := s.HolidayCalendarsForJob(ctx, j, AllTeams())
		if err != nil || len(list) != 1 || list[0].ID != id {
			t.Fatalf("calendars of %s = %+v %v", j.Key, list, err)
		}
	}
	if list, _ := s.HolidayCalendarsForJob(ctx, c, AllTeams()); len(list) != 0 {
		t.Fatalf("calendars of c = %+v", list)
	}
	if err := s.SetHostTags(ctx, h.ID, []string{"web"}); err != nil {
		t.Fatal(err)
	}
	c, _ = s.JobByKey(ctx, h.ID, "c")
	idx, err := s.HolidayCoverage(ctx, AllTeams(), time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC))
	if err != nil || len(idx.Calendars) != 2 {
		t.Fatalf("coverage %+v %v", idx, err)
	}
	if cals := idx.For(c); len(cals) != 1 || cals[0].ID != id || len(cals[0].Entries) != 1 {
		t.Fatalf("calendars of c = %+v", cals)
	}
	// 23:30 UTC on December 24 is Christmas in Paris.
	if label, ok := HolidayAt(idx.For(a), time.Date(2026, 12, 24, 23, 30, 0, 0, time.UTC)); !ok || label != "Christmas" {
		t.Fatalf("holiday %q %v", label, ok)
	}
	if _, ok := HolidayAt(idx.For(a), time.Date(2026, 12, 24, 22, 30, 0, 0, time.UTC)); ok {
		t.Fatal("22:30 UTC on December 24 is a holiday")
	}
	// A scope sees its teams' calendars only.
	if idx, _ := s.HolidayCoverage(ctx, OnlyTeams(other.ID), time.Now(), time.Now()); len(idx.Calendars) != 1 || idx.Calendars[0].ID != otherCal {
		t.Fatalf("scoped coverage %+v", idx.Calendars)
	}
	list, err := s.HolidayCalendars(ctx, OnlyTeams(DefaultTeamID))
	if err != nil || len(list) != 1 || list[0].Holidays != 1 || len(list[0].Jobs) != 1 || list[0].Jobs[0].ID != a.ID ||
		strings.Join(list[0].Tags, ",") != "reports,web" {
		t.Fatalf("calendars = %+v %v", list, err)
	}

	// Imports leave out what the calendar has, and replace earlier
	// imports when asked.
	imported := []HolidayEntry{{Label: "Christmas", Start: "2026-12-25", End: "2026-12-25"}, {Label: "New Year", Start: "2027-01-01", End: "2027-01-01"}}
	if n, err := s.ImportHolidays(ctx, id, imported, false); err != nil || n != 1 {
		t.Fatalf("import %d %v", n, err)
	}
	if n, err := s.ImportHolidays(ctx, id, imported[1:], true); err != nil || n != 1 {
		t.Fatalf("replace %d %v", n, err)
	}
	cal, err := s.HolidayCalendarByID(ctx, id)
	if err != nil || len(cal.Entries) != 2 || cal.Entries[0].Source != HolidaySourceManual || cal.Entries[1].Source != HolidaySourceICal {
		t.Fatalf("entries %+v %v", cal.Entries, err)
	}
	many := make([]HolidayEntry, MaxHolidayEntries)
	for i := range many {
		d := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i).Format(HolidayDateLayout)
		many[i] = HolidayEntry{Label: "x", Start: d, End: d}
	}
	if _, err := s.ImportHolidays(ctx, id, many, false); !errors.Is(err, ErrTooMany) {
		t.Fatalf("import past the limit: %v", err)
	}
	if cal, _ := s.HolidayCalendarByID(ctx, id); len(cal.Entries) != 2 {
		t.Fatalf("a refused import changed the calendar: %d entries", len(cal.Entries))
	}

	// Moving the calendar to another team detaches its jobs.
	if err := s.UpdateHolidayCalendar(ctx, id, HolidayCalendarInput{TeamID: other.ID, Name: "France", Timezone: "Europe/Paris"}); err != nil {
		t.Fatal(err)
	}
	if cal, _ := s.HolidayCalendarByID(ctx, id); len(cal.Jobs) != 0 || len(cal.Tags) != 0 || cal.TeamID != other.ID {
		t.Fatalf("moved %+v", cal)
	}
	if err := s.DetachHolidayJob(ctx, id, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("detach %v", err)
	}
	if err := s.DeleteHolidayCalendar(ctx, id); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM holiday_entries`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("entries left %d %v", n, err)
	}
}

func TestSkipHolidaysSetting(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	if err := s.SyncInventory(ctx, h.ID, []protocol.Job{{Key: "a", Type: protocol.JobCron, Source: "/etc/crontab", Line: 1, Schedule: "0 3 * * *", Command: "/a"}}); err != nil {
		t.Fatal(err)
	}
	a, _ := s.JobByKey(ctx, h.ID, "a")
	if a.SkipHolidays {
		t.Fatal("skip_holidays on by default")
	}
	if err := s.SetJobSkipHolidays(ctx, a.ID, true); err != nil {
		t.Fatal(err)
	}
	if a, _ = s.JobByID(ctx, a.ID); !a.SkipHolidays {
		t.Fatal("skip_holidays not stored")
	}
}

// TestHolidayAttachmentsStayInTeam checks a job moved out of a calendar's
// team (on its own, or with its host) is detached: the calendar's team no
// longer sees it, and the calendar no longer covers it (no holiday, no
// freeze flag).
func TestHolidayAttachmentsStayInTeam(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	if err := s.SyncInventory(ctx, h.ID, []protocol.Job{
		{Key: "a", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/a"},
		{Key: "b", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/b"},
	}); err != nil {
		t.Fatal(err)
	}
	a, _ := s.JobByKey(ctx, h.ID, "a")
	b, _ := s.JobByKey(ctx, h.ID, "b")
	other, err := s.CreateTeam(ctx, "Data")
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.CreateHolidayCalendar(ctx, HolidayCalendarInput{TeamID: DefaultTeamID, Name: "France", Timezone: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Minute)
	for _, e := range []HolidayEntry{
		{Kind: HolidayKindHoliday, Label: "Today", Start: now.Format(HolidayDateLayout), End: now.Format(HolidayDateLayout)},
		{Kind: HolidayKindFreeze, Label: "Freeze", Start: now.Add(-time.Hour).Format(FreezeLayout), End: now.Add(time.Hour).Format(FreezeLayout)},
	} {
		if _, err := s.AddHolidayEntry(ctx, id, e); err != nil {
			t.Fatal(err)
		}
	}
	for _, j := range []*Job{a, b} {
		if err := s.AttachHolidayJob(ctx, id, j.ID); err != nil {
			t.Fatal(err)
		}
	}
	covered := func(j *Job) bool {
		t.Helper()
		j, err := s.JobByID(ctx, j.ID)
		if err != nil {
			t.Fatal(err)
		}
		idx, err := s.HolidayCoverage(ctx, AllTeams(), now, now)
		if err != nil {
			t.Fatal(err)
		}
		_, holiday := HolidayAt(idx.For(j), now)
		frozen, err := s.FreezesAt(ctx, j.ID, now)
		if err != nil {
			t.Fatal(err)
		}
		return holiday || len(frozen) > 0
	}
	if !covered(a) || !covered(b) {
		t.Fatal("the attached jobs are not covered")
	}
	// The job moves to another team: detached, even if the row were back.
	if err := s.SetJobTeam(ctx, a.ID, &other.ID); err != nil {
		t.Fatal(err)
	}
	if covered(a) {
		t.Fatal("a job of another team is covered")
	}
	cal, _ := s.HolidayCalendarByID(ctx, id)
	if len(cal.Jobs) != 1 || cal.Jobs[0].ID != b.ID {
		t.Fatalf("attached jobs after the move %+v", cal.Jobs)
	}
	if _, err := s.DB.Exec(`INSERT INTO holiday_calendar_jobs (calendar_id, job_id) VALUES (?, ?)`, id, a.ID); err != nil {
		t.Fatal(err)
	}
	if cal, _ := s.HolidayCalendarByID(ctx, id); len(cal.Jobs) != 1 || covered(a) {
		t.Fatalf("a stale attachment shows %+v", cal.Jobs)
	}
	up, err := s.ApplyRunEvent(ctx, h.ID, a.ID, protocol.RunEvent{RunID: "r", Source: protocol.SourceWrapper, StartedAt: now}, RunOptions{MaxOutput: 10, Now: now})
	if err != nil || up.Run.InFreeze {
		t.Fatalf("run of the moved job %+v %v", up, err)
	}
	// The host moves: its jobs that follow it leave the calendar too.
	if err := s.SetHostTeam(ctx, h.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	if covered(b) {
		t.Fatal("a job of a moved host is covered")
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM holiday_calendar_jobs WHERE job_id = ?`, b.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("attachments left %d %v", n, err)
	}
}
