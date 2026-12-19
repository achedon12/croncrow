package monitor

import (
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

func TestMissedNomadRuns(t *testing.T) {
	e := setup(t)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{
		// Every hour at minute 0 in Kolkata (UTC+05:30), Nomad's 7-field
		// form: minute 30 in UTC.
		{Key: "hourly", Type: protocol.JobNomad, Source: "batch/sync", Schedule: "0 0 * * * * *", Timezone: "Asia/Kolkata"},
		// 6 fields are minute first and a year: not seconds first.
		{Key: "year", Type: protocol.JobNomad, Source: "batch/year", Schedule: "0 * * * * *", Timezone: "UTC"},
		{Key: "stopped", Type: protocol.JobNomad, Source: "batch/stopped", Schedule: "@hourly", Timezone: "UTC", Suspended: true},
		// What cannot be read exactly expects nothing.
		{Key: "some-years", Type: protocol.JobNomad, Source: "batch/years", Schedule: "0 * * * * 2026", Timezone: "UTC"},
		{Key: "several", Type: protocol.JobNomad, Source: "batch/several", Schedule: "0 * * * *; 30 * * * *", Timezone: "UTC"},
	})
	start := e.now.Add(-6 * time.Hour)
	e.exec(t, `UPDATE jobs SET first_seen_at = ?, checked_until = ?`, start.Unix(), start.Unix())
	e.exec(t, `UPDATE hosts SET last_seen_at = ?`, e.now.Unix())
	ran := func(key string, at time.Time) {
		t.Helper()
		j := e.job(t, key)
		code := 0
		end := at.Add(time.Second)
		if _, err := e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, protocol.RunEvent{RunID: key + at.String(), Source: protocol.SourceNomad,
			StartedAt: at, EndedAt: &end, ExitCode: &code}, store.RunOptions{MaxOutput: 1000}); err != nil {
			t.Fatal(err)
		}
	}
	firstHalf := start.Truncate(time.Hour).Add(30 * time.Minute)
	if !firstHalf.After(start) {
		firstHalf = firstHalf.Add(time.Hour)
	}
	ran("hourly", firstHalf.Add(time.Second))
	firstHour := start.Truncate(time.Hour).Add(time.Hour)
	for _, key := range []string{"year", "stopped", "some-years", "several"} {
		ran(key, firstHour.Add(time.Second))
	}

	e.m.CheckMissed(ctx)

	n, slots := countMissed(e.runs(t, e.job(t, "hourly")))
	if n != maxMissedPerSweep {
		t.Fatalf("hourly missed = %d", n)
	}
	for _, s := range slots {
		if s.UTC().Minute() != 30 || s.Second() != 0 {
			t.Errorf("slot %v is not in the job's zone", s)
		}
	}
	n, slots = countMissed(e.runs(t, e.job(t, "year")))
	if n != maxMissedPerSweep {
		t.Fatalf("6-field missed = %d", n)
	}
	for _, s := range slots {
		if s.UTC().Minute() != 0 || s.Second() != 0 {
			t.Errorf("6-field slot %v read as seconds first", s)
		}
	}
	for _, key := range []string{"stopped", "some-years", "several"} {
		if n, _ := countMissed(e.runs(t, e.job(t, key))); n != 0 {
			t.Errorf("%s has %d missed runs", key, n)
		}
	}
}
