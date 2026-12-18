package monitor

import (
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

type observed struct{ runs []string }

func (o *observed) ObserveRun(_ *store.Job, r *store.Run) { o.runs = append(o.runs, r.Status) }

func TestTelemetrySeesFinishedAndMissedRuns(t *testing.T) {
	e := setup(t)
	o := &observed{}
	e.m.Telemetry = o
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "hourly", Type: protocol.JobCron, Schedule: "0 * * * *", Command: "/bin/true"}})
	j := e.job(t, "hourly")
	run := &store.Run{ID: 1, Status: store.StatusRunning, StartedAt: e.now}
	e.m.OnRun(ctx, j, &store.RunUpdate{Run: run, Created: true})
	if len(o.runs) != 0 {
		t.Fatalf("a running run was observed: %v", o.runs)
	}
	run.Status = store.StatusFailed
	e.m.OnRun(ctx, j, &store.RunUpdate{Run: run, Finished: true})
	e.m.recordMissed(ctx, j, e.now.Add(-time.Hour).Truncate(time.Hour))
	if len(o.runs) != 2 || o.runs[0] != store.StatusFailed || o.runs[1] != store.StatusMissed {
		t.Fatalf("observed = %v", o.runs)
	}
}
