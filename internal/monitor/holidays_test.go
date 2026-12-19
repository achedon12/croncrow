package monitor

import (
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

func (e *env) holidayCalendar(t *testing.T, zone string, alert bool, tags []string, entries ...store.HolidayEntry) int64 {
	t.Helper()
	id, err := e.s.CreateHolidayCalendar(ctx, store.HolidayCalendarInput{TeamID: store.DefaultTeamID, Name: "Calendar " + zone, Timezone: zone,
		AlertFreeze: alert, Tags: tags})
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range entries {
		if err := store.CheckHolidayEntry(&en); err != nil {
			t.Fatal(err)
		}
		if _, err := e.s.AddHolidayEntry(ctx, id, en); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

// TestMissedRunsSkipHolidays checks a job that does not run on holidays
// gets no missed run, alert or objective event for the slots on a holiday
// of a calendar covering it, in the calendar's time zone (Tokyo, while
// the host is in UTC); other jobs still do.
func TestMissedRunsSkipHolidays(t *testing.T) {
	e := setup(t)
	// 21:00 UTC on July 15 is 06:00 on July 16 in Tokyo.
	e.now = time.Date(2026, 7, 15, 21, 0, 0, 0, time.UTC)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{
		{Key: "skip", Type: protocol.JobCron, Schedule: "0 * * * *", Command: "/report", FullTracking: true},
		{Key: "runs", Type: protocol.JobCron, Schedule: "0 * * * *", Command: "/sync", FullTracking: true},
		{Key: "alone", Type: protocol.JobCron, Schedule: "0 * * * *", Command: "/alone", FullTracking: true},
	})
	start := e.now.Add(-8 * time.Hour) // 13:00 UTC
	e.exec(t, `UPDATE jobs SET first_seen_at = ?, checked_until = ?`, start.Unix(), start.Unix())
	e.exec(t, `UPDATE hosts SET last_seen_at = ?`, e.now.Unix())
	skip, runs, alone := e.job(t, "skip"), e.job(t, "runs"), e.job(t, "alone")
	for _, j := range []*store.Job{skip, runs} {
		if err := e.s.SetJobTags(ctx, j.ID, []string{"reports"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, j := range []*store.Job{skip, alone} {
		if err := e.s.SetJobSkipHolidays(ctx, j.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	// July 16 in Tokyo: from 15:00 UTC on July 15.
	e.holidayCalendar(t, "Asia/Tokyo", false, []string{"reports"}, store.HolidayEntry{Kind: store.HolidayKindHoliday, Label: "Marine Day", Start: "2026-07-16"})
	obj := 99.0
	sloID, err := e.s.CreateSLO(ctx, store.SLOInput{Name: "Report", Target: store.SLOTargetJob, JobID: skip.ID, WindowDays: 7, PunctualityObjective: &obj})
	if err != nil {
		t.Fatal(err)
	}

	e.m.CheckMissed(ctx)
	// Slots 14:00 to 20:00 UTC: only 14:00 (23:00 in Tokyo, July 15) is
	// not on the holiday.
	if n, slots := countMissed(e.runs(t, e.job(t, "skip"))); n != 1 || !slots[0].Equal(start.Add(time.Hour)) {
		t.Fatalf("skip: %d missed %v", n, slots)
	}
	// Without skip_holidays, the holiday changes nothing; and a job no
	// calendar covers is expected every day.
	if n, _ := countMissed(e.runs(t, e.job(t, "runs"))); n != maxMissedPerSweep {
		t.Fatalf("runs: %d missed", n)
	}
	if n, _ := countMissed(e.runs(t, e.job(t, "alone"))); n != maxMissedPerSweep {
		t.Fatalf("alone: %d missed", n)
	}
	// The objective counts the one missed run only.
	o, err := e.s.SLOByID(ctx, sloID)
	if err != nil {
		t.Fatal(err)
	}
	list := []store.SLO{*o}
	if err := e.s.SLOReports(ctx, list, e.now); err != nil || list[0].Punctuality.Total != 1 {
		t.Fatalf("punctuality %+v %v", list[0].Punctuality, err)
	}
	// The next sweeps, still on the holiday, add nothing.
	e.now = e.now.Add(2 * time.Hour)
	e.exec(t, `UPDATE hosts SET last_seen_at = ?`, e.now.Unix())
	e.m.CheckMissed(ctx)
	if n, _ := countMissed(e.runs(t, e.job(t, "skip"))); n != 1 {
		t.Fatalf("skip after the next sweep: %d missed", n)
	}
}

// TestMissedTimerSkipsHolidays checks the systemd timer path too.
func TestMissedTimerSkipsHolidays(t *testing.T) {
	e := setup(t)
	expected := time.Date(2026, 12, 25, 3, 0, 0, 0, time.UTC)
	e.now = expected.Add(time.Hour)
	next := expected.Add(24 * time.Hour)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "t", Type: protocol.JobTimer, Unit: "backup.timer", NextRunAt: &next}})
	e.exec(t, `UPDATE jobs SET expected_at = ?, skip_holidays = 1`, expected.Unix())
	e.exec(t, `UPDATE hosts SET last_seen_at = ?`, e.now.Unix())
	j := e.job(t, "t")
	id := e.holidayCalendar(t, "Europe/Paris", false, nil, store.HolidayEntry{Kind: store.HolidayKindHoliday, Label: "Christmas", Start: "2026-12-25"})
	if err := e.s.AttachHolidayJob(ctx, id, j.ID); err != nil {
		t.Fatal(err)
	}
	e.m.CheckMissed(ctx)
	if r := e.runs(t, j); len(r) != 0 || len(e.hook.kinds()) != 0 {
		t.Fatalf("runs %+v, notified %v", r, e.hook.kinds())
	}
	if j = e.job(t, "t"); j.ExpectedAt == nil || !j.ExpectedAt.Equal(next) {
		t.Fatalf("expected at %v", j.ExpectedAt)
	}
}

// TestFreezeFlagAndAlert checks a run that starts during a freeze period
// of a calendar covering its job is flagged, and alerted when the
// calendar asks for it; runs outside, or of other jobs, are not.
func TestFreezeFlagAndAlert(t *testing.T) {
	e := setup(t)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{
		{Key: "deploy", Type: protocol.JobCron, Schedule: "0 * * * *", Command: "/deploy"},
		{Key: "quiet", Type: protocol.JobCron, Schedule: "0 * * * *", Command: "/quiet"},
		{Key: "other", Type: protocol.JobCron, Schedule: "0 * * * *", Command: "/other"},
	})
	deploy, quiet, other := e.job(t, "deploy"), e.job(t, "quiet"), e.job(t, "other")
	// A freeze from an hour ago to an hour from now, in New York time.
	ny, _ := time.LoadLocation("America/New_York")
	freeze := store.HolidayEntry{Kind: store.HolidayKindFreeze, Label: "Year-end freeze",
		Start: e.now.Add(-time.Hour).In(ny).Format(store.FreezeLayout), End: e.now.Add(time.Hour).In(ny).Format(store.FreezeLayout)}
	alerting := e.holidayCalendar(t, "America/New_York", true, nil, freeze)
	silent := e.holidayCalendar(t, "America/New_York", false, nil, freeze)
	if err := e.s.AttachHolidayJob(ctx, alerting, deploy.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.s.AttachHolidayJob(ctx, silent, quiet.ID); err != nil {
		t.Fatal(err)
	}
	run := func(j *store.Job, id string, at time.Time) *store.Run {
		t.Helper()
		up, err := e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, protocol.RunEvent{RunID: id, Source: protocol.SourceWrapper, StartedAt: at},
			store.RunOptions{MaxOutput: 100, Now: e.now})
		if err != nil {
			t.Fatal(err)
		}
		e.m.OnRun(ctx, j, up)
		return up.Run
	}
	if r := run(deploy, "d1", e.now); !r.InFreeze {
		t.Fatal("a run during the freeze is not flagged")
	}
	if k := e.hook.kinds(); len(k) != 1 || k[0] != store.AlertFreeze {
		t.Fatalf("notified %v", k)
	}
	if m := e.hook.msgs[0]; m.Title != "deploy ran during a freeze period on db-1" || m.JobID != deploy.ID {
		t.Fatalf("message %+v", m)
	}
	alerts, _, _ := e.s.Alerts(ctx, 10, 0)
	if len(alerts) != 1 || alerts[0].Type != store.AlertFreeze || alerts[0].ResolvedAt == nil || alerts[0].RunID == nil {
		t.Fatalf("alerts %+v", alerts)
	}
	// Its next event (the end of the run) alerts nothing more.
	code := 0
	end := e.now.Add(time.Second)
	up, err := e.s.ApplyRunEvent(ctx, e.host.ID, deploy.ID, protocol.RunEvent{RunID: "d1", Source: protocol.SourceWrapper, StartedAt: e.now, EndedAt: &end, ExitCode: &code},
		store.RunOptions{MaxOutput: 100, Now: e.now.Add(time.Second)})
	if err != nil || !up.Run.InFreeze {
		t.Fatalf("finished run %+v %v", up, err)
	}
	e.m.OnRun(ctx, deploy, up)
	// Before the freeze: not flagged.
	if r := run(deploy, "d0", e.now.Add(-2*time.Hour)); r.InFreeze {
		t.Fatal("a run before the freeze is flagged")
	}
	// A calendar without the alert flags the run only; a job no calendar
	// covers is not flagged.
	if r := run(quiet, "q1", e.now); !r.InFreeze {
		t.Fatal("the quiet job's run is not flagged")
	}
	if r := run(other, "o1", e.now); r.InFreeze {
		t.Fatal("a run of a job no calendar covers is flagged")
	}
	if k := e.hook.kinds(); len(k) != 1 {
		t.Fatalf("notified %v", k)
	}
	// A muted job is not notified, but the alert is recorded.
	e.exec(t, `UPDATE jobs SET muted = 1 WHERE id = ?`, deploy.ID)
	run(e.job(t, "deploy"), "d2", e.now.Add(time.Minute))
	if k := e.hook.kinds(); len(k) != 1 {
		t.Fatalf("notified %v", k)
	}
}
