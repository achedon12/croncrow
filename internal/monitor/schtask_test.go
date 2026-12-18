package monitor

import (
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

func TestMissedWindowsTaskRuns(t *testing.T) {
	e := setup(t)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{
		// Triggers synchronized across time zones at +01:00.
		{Key: "hourly", Type: protocol.JobSchTask, Source: `\Sync`, Schedule: "15 * * * *", Timezone: "Etc/GMT-1"},
		{Key: "disabled", Type: protocol.JobSchTask, Source: `\Paused`, Schedule: "15 * * * *", Suspended: true},
		{Key: "boot", Type: protocol.JobSchTask, Source: `\At boot`, Schedule: "At system startup"},
		{Key: "every", Type: protocol.JobSchTask, Source: `\Every 90 minutes`, Schedule: "@every 90m"},
	})
	start := e.now.Add(-6 * time.Hour)
	e.exec(t, `UPDATE jobs SET first_seen_at = ?, checked_until = ?`, start.Unix(), start.Unix())
	e.exec(t, `UPDATE hosts SET last_seen_at = ?`, e.now.Unix())
	ran := func(key string, at time.Time) {
		t.Helper()
		j := e.job(t, key)
		code := 0
		end := at.Add(time.Second)
		if _, err := e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, protocol.RunEvent{RunID: key + at.String(), Source: protocol.SourceTaskScheduler,
			StartedAt: at, EndedAt: &end, ExitCode: &code}, store.RunOptions{MaxOutput: 1000}); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"hourly", "disabled", "boot", "every"} {
		ran(key, start.Add(time.Minute))
	}

	e.m.CheckMissed(ctx)

	n, slots := countMissed(e.runs(t, e.job(t, "hourly")))
	if n != maxMissedPerSweep {
		t.Fatalf("hourly missed = %d", n)
	}
	for _, s := range slots {
		if s.UTC().Minute() != 15 {
			t.Errorf("slot %v", s)
		}
	}
	for _, key := range []string{"disabled", "boot"} {
		if n, _ := countMissed(e.runs(t, e.job(t, key))); n != 0 {
			t.Errorf("%s: %d missed runs", key, n)
		}
	}
	n, slots = countMissed(e.runs(t, e.job(t, "every")))
	if n != maxMissedPerSweep {
		t.Fatalf("@every missed = %d", n)
	}
	for _, s := range slots {
		if s.Sub(start.Add(time.Minute))%(90*time.Minute) != 0 {
			t.Errorf("@every slot %v not anchored on the last run", s)
		}
	}
}
