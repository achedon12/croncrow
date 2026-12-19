package monitor

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// anomalyEnv has a job with twelve runs of about two minutes behind it.
func anomalyEnv(t *testing.T) (*env, *store.Job, func(id string, took time.Duration) *store.Run) {
	t.Helper()
	e := setup(t)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "etl", Type: protocol.JobCron, Schedule: "0 * * * *", Command: "/usr/local/bin/etl.sh"}})
	j := e.job(t, "etl")
	n := 0
	run := func(id string, took time.Duration) *store.Run {
		t.Helper()
		n++
		start := e.now.Add(-time.Duration(48-n) * time.Hour)
		end, code := start.Add(took), 0
		up, err := e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, protocol.RunEvent{RunID: id, Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &code},
			store.RunOptions{MaxOutput: 10, Now: e.now})
		if err != nil {
			t.Fatal(err)
		}
		fresh, _ := e.s.JobByID(ctx, j.ID)
		e.m.OnRun(ctx, fresh, up)
		return up.Run
	}
	for i := 0; i < 12; i++ {
		run("u"+strconv.Itoa(i), 2*time.Minute+time.Duration(i%3)*time.Second)
	}
	return e, j, run
}

func TestDurationAnomaliesAreMarked(t *testing.T) {
	e, _, run := anomalyEnv(t)
	long := run("long", 10*time.Minute)
	if long.DurationAnomaly == nil || *long.DurationAnomaly != store.AnomalyLong || long.ExpectedDurationMs == nil {
		t.Fatalf("long run = %+v", long)
	}
	usual := run("usual", 2*time.Minute)
	if usual.DurationAnomaly != nil || usual.ExpectedDurationMs == nil {
		t.Fatalf("usual run = %+v", usual)
	}
	stored, err := e.s.RunByID(ctx, long.ID, false)
	if err != nil || stored.DurationAnomaly == nil || *stored.DurationAnomaly != store.AnomalyLong || *stored.ExpectedDurationMs != *long.ExpectedDurationMs {
		t.Fatalf("stored = %+v %v", stored, err)
	}
	// Off by default: marked, never alerted.
	if k := e.hook.kinds(); len(k) != 0 {
		t.Fatalf("notifications = %v", k)
	}
}

func TestDurationAnomalyAlerts(t *testing.T) {
	e, j, run := anomalyEnv(t)
	if err := e.s.SetJobAnomalyAlert(ctx, j.ID, store.AnomalyAlertLong); err != nil {
		t.Fatal(err)
	}
	run("short1", 10*time.Second)
	if k := e.hook.kinds(); len(k) != 0 {
		t.Fatalf("a short run alerted with long only: %v", k)
	}
	run("long1", 15*time.Minute)
	if k := e.hook.kinds(); len(k) != 1 || k[0] != store.AlertDurationAnomaly || !strings.Contains(e.hook.msgs[0].Title, "took much longer than usual") ||
		!strings.Contains(e.hook.msgs[0].Text, "its usual 2m1s") {
		t.Fatalf("notifications = %v %+v", k, e.hook.msgs)
	}
	if err := e.s.SetJobAnomalyAlert(ctx, j.ID, store.AnomalyAlertBoth); err != nil {
		t.Fatal(err)
	}
	run("short2", 8*time.Second)
	if k := e.hook.kinds(); len(k) != 2 || !strings.Contains(e.hook.msgs[1].Title, "ended much sooner than usual") {
		t.Fatalf("notifications = %v %+v", k, e.hook.msgs)
	}
	alerts, _, _ := e.s.Alerts(ctx, 10, 0)
	if len(alerts) != 2 || alerts[0].ResolvedAt == nil || alerts[0].Type != store.AlertDurationAnomaly {
		t.Fatalf("alerts = %+v", alerts)
	}
}

// A run alerted as too long or slow is not alerted again as an anomaly.
func TestDurationAnomalyAfterOtherDurationAlerts(t *testing.T) {
	e, j, run := anomalyEnv(t)
	_ = e.s.SetJobAnomalyAlert(ctx, j.ID, store.AnomalyAlertBoth)
	limit := 300
	_ = e.s.SetJobMaxRuntime(ctx, j.ID, &limit)
	run("over", 20*time.Minute)
	if k := e.hook.kinds(); len(k) != 1 || k[0] != store.AlertDuration {
		t.Fatalf("notifications = %v", k)
	}
	_ = e.s.SetJobMaxRuntime(ctx, j.ID, nil)
	if err := e.s.SetSetting(ctx, KeySlowFactor, "3"); err != nil {
		t.Fatal(err)
	}
	run("slow", 30*time.Minute)
	if k := e.hook.kinds(); len(k) != 2 || k[1] != store.AlertDuration {
		t.Fatalf("notifications = %v", k)
	}
	if _, total, _ := e.s.Alerts(ctx, 10, 0); total != 2 {
		t.Fatalf("alerts = %d", total)
	}
}

// Channels that take duration alerts get the anomalies too; a muted job
// records them without sending.
func TestDurationAnomalyChannelsAndMute(t *testing.T) {
	if !(&store.Channel{Events: []string{store.AlertDuration}}).Wants(store.AlertDurationAnomaly) ||
		!(&store.Channel{Events: []string{store.AlertDurationAnomaly}}).Wants(store.AlertDurationAnomaly) ||
		(&store.Channel{Events: []string{store.AlertFailure}}).Wants(store.AlertDurationAnomaly) {
		t.Fatal("channel events")
	}
	e, j, run := anomalyEnv(t)
	_ = e.s.SetJobAnomalyAlert(ctx, j.ID, store.AnomalyAlertLong)
	_ = e.s.SetJobMuted(ctx, j.ID, true)
	run("long", 15*time.Minute)
	if k := e.hook.kinds(); len(k) != 0 {
		t.Fatalf("muted job sent: %v", k)
	}
	if _, total, _ := e.s.Alerts(ctx, 10, 0); total != 1 {
		t.Fatalf("alerts = %d", total)
	}
}
