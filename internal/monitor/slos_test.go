package monitor

import (
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// sloRuns records n scheduled runs of a job with a status, the first at
// at, one every step before it.
func (e *env) sloRuns(t *testing.T, j *store.Job, status string, n int, at time.Time, step time.Duration) {
	t.Helper()
	for i := 0; i < n; i++ {
		ts := at.Add(-time.Duration(i) * step).Unix()
		e.exec(t, `INSERT INTO runs (job_id, host_id, source, status, started_at) VALUES (?, ?, 'wrapper', ?, ?)`, j.ID, j.HostID, status, ts)
	}
}

func (e *env) slo(t *testing.T, in store.SLOInput) *store.SLO {
	t.Helper()
	id, err := e.s.CreateSLO(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	o, err := e.s.SLOByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestSLOBudgetAlertCrossings(t *testing.T) {
	e := setup(t)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "a", Type: "cron", Schedule: "0 * * * *", Command: "/backup"}})
	j := e.job(t, "a")
	obj, budget := 90.0, 50
	o := e.slo(t, store.SLOInput{Name: "Backups", Target: store.SLOTargetJob, JobID: j.ID, WindowDays: 7, SuccessObjective: &obj, AlertBudgetPercent: &budget})
	old := e.now.Add(-2 * 24 * time.Hour)
	e.sloRuns(t, j, store.StatusSuccess, 20, old, time.Minute)
	e.m.CheckSLOs(ctx)
	e.sloRuns(t, j, store.StatusFailed, 1, old, time.Minute) // 52 % left
	e.m.CheckSLOs(ctx)
	if k := e.hook.kinds(); len(k) != 0 {
		t.Fatalf("alerted above the threshold: %v", k)
	}
	e.sloRuns(t, j, store.StatusFailed, 1, old, time.Minute) // 9 % left: crosses
	e.m.CheckSLOs(ctx)
	e.m.CheckSLOs(ctx)
	if k := e.hook.kinds(); len(k) != 1 || k[0] != store.AlertSLO {
		t.Fatalf("notified %v", k)
	}
	m := e.hook.msgs[0]
	if m.Title != `Objective "Backups" has 9% of its error budget left` || m.URL != "https://cron.example.com/slos/"+itoa(o.ID) ||
		m.JobID != j.ID || m.Hostname != "db-1" {
		t.Fatalf("message = %+v", m)
	}
	if m.SLO == nil || m.SLO.Reason != SLOReasonBudget || m.SLO.Objective != "success" || m.SLO.Threshold != 50 ||
		m.SLO.RemainingPercent != 9.1 || m.SLO.Resolved || m.SLO.ID != o.ID || m.SLO.Target != store.SLOTargetJob {
		t.Fatalf("slo = %+v", m.SLO)
	}
	if got, _ := e.s.SLOByID(ctx, o.ID); !got.BudgetAlerting {
		t.Fatal("alert state not recorded")
	}
	// 50 % left: back above the threshold but not past the hysteresis.
	e.sloRuns(t, j, store.StatusSuccess, 18, old, time.Minute)
	e.m.CheckSLOs(ctx)
	if k := e.hook.kinds(); len(k) != 1 {
		t.Fatalf("notified %v", k)
	}
	// 56.5 % left: recovered.
	e.sloRuns(t, j, store.StatusSuccess, 6, old, time.Minute)
	e.m.CheckSLOs(ctx)
	if k := e.hook.kinds(); len(k) != 2 || e.hook.msgs[1].Title != `Objective "Backups": error budget back above 50%` || !e.hook.msgs[1].SLO.Resolved {
		t.Fatalf("notified %+v", e.hook.msgs)
	}
	alerts, _, _ := e.s.Alerts(ctx, 10, 0)
	if len(alerts) != 2 || alerts[0].ResolvedAt == nil || alerts[1].ResolvedAt == nil || alerts[1].SLOID == nil || *alerts[1].SLOID != o.ID {
		t.Fatalf("alerts = %+v", alerts)
	}
	// And alerts again.
	e.sloRuns(t, j, store.StatusFailed, 3, old, time.Minute)
	e.m.CheckSLOs(ctx)
	if k := e.hook.kinds(); len(k) != 3 {
		t.Fatalf("notified %v", k)
	}
}

func TestSLOBurnRateAlert(t *testing.T) {
	e := setup(t)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "a", Type: "cron", Schedule: "*/20 * * * *", Command: "/sync"}})
	j := e.job(t, "a")
	obj, factor := 99.0, 10.0
	e.slo(t, store.SLOInput{Name: "Sync", Target: store.SLOTargetJob, JobID: j.ID, WindowDays: 30, SuccessObjective: &obj, AlertBurnRate: &factor})
	e.sloRuns(t, j, store.StatusSuccess, 22, e.now.Add(-2*time.Hour), time.Hour)
	// One failure in the last hour: fast, but not over 24 hours (4.3×).
	e.sloRuns(t, j, store.StatusFailed, 1, e.now.Add(-30*time.Minute), time.Minute)
	e.m.CheckSLOs(ctx)
	if k := e.hook.kinds(); len(k) != 0 {
		t.Fatalf("alerted on the fast window alone: %v", k)
	}
	// Three: 100× over the hour, 12× over 24 hours.
	e.sloRuns(t, j, store.StatusFailed, 2, e.now.Add(-20*time.Minute), time.Minute)
	e.m.CheckSLOs(ctx)
	if k := e.hook.kinds(); len(k) != 1 || e.hook.msgs[0].SLO.Reason != SLOReasonBurnRate || e.hook.msgs[0].SLO.BurnRate24h != 12 ||
		e.hook.msgs[0].Title != `Objective "Sync" burns its error budget 100 times too fast` {
		t.Fatalf("notified %+v", e.hook.msgs)
	}
	// Two hours later the last hour is quiet, the last 24 hours are not.
	e.now = e.now.Add(2 * time.Hour)
	e.m.CheckSLOs(ctx)
	if k := e.hook.kinds(); len(k) != 1 {
		t.Fatalf("notified %v", k)
	}
	// A day later: recovered.
	e.now = e.now.Add(24 * time.Hour)
	e.m.CheckSLOs(ctx)
	if k := e.hook.kinds(); len(k) != 2 || !e.hook.msgs[1].SLO.Resolved || e.hook.msgs[1].Title != `Objective "Sync": burn rate back to normal` {
		t.Fatalf("notified %+v", e.hook.msgs)
	}
}

func TestSLOTeamAlertRouting(t *testing.T) {
	e := setup(t)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "a", Type: "cron", Schedule: "0 * * * *", Command: "/etl"}})
	j := e.job(t, "a")
	ops, err := e.s.CreateTeam(ctx, "Ops")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.SetJobTeam(ctx, j.ID, &ops.ID); err != nil {
		t.Fatal(err)
	}
	// A channel of the default team must not get the Ops team's alert.
	other := &hook{}
	srv := other.server(t)
	def := store.DefaultTeamID
	if err := e.s.SaveChannel(ctx, &store.Channel{Name: "default team", Type: notify.TypeWebhook, Config: map[string]string{"url": srv.URL},
		Events: []string{store.AlertSLO}, Enabled: true, TeamID: &def}); err != nil {
		t.Fatal(err)
	}
	obj, budget := 99.0, 10
	o := e.slo(t, store.SLOInput{Name: "Ops jobs", Target: store.SLOTargetTeam, TeamID: ops.ID, WindowDays: 7, SuccessObjective: &obj, AlertBudgetPercent: &budget})
	e.sloRuns(t, j, store.StatusFailed, 2, e.now.Add(-3*24*time.Hour), time.Minute)
	e.m.CheckSLOs(ctx)
	if k := e.hook.kinds(); len(k) != 1 || e.hook.msgs[0].SLO.Target != store.SLOTargetTeam || e.hook.msgs[0].JobID != 0 {
		t.Fatalf("every-team channel got %+v", e.hook.msgs)
	}
	if k := other.kinds(); len(k) != 0 {
		t.Fatalf("default team's channel got %v", k)
	}
	if l, _, _ := e.s.AlertsIn(ctx, store.OnlyTeams(ops.ID), 10, 0); len(l) != 1 || *l[0].SLOID != o.ID {
		t.Fatalf("ops alerts = %+v", l)
	}
	if l, _, _ := e.s.AlertsIn(ctx, store.OnlyTeams(def), 10, 0); len(l) != 0 {
		t.Fatalf("default team sees %+v", l)
	}
}

func TestSLOAlertOfASilencedJob(t *testing.T) {
	e := setup(t)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "a", Type: "cron", Schedule: "0 * * * *", Command: "/backup"}})
	j := e.job(t, "a")
	obj, budget := 99.0, 10
	e.slo(t, store.SLOInput{Name: "Backups", Target: store.SLOTargetJob, JobID: j.ID, WindowDays: 7, SuccessObjective: &obj, AlertBudgetPercent: &budget})
	e.exec(t, `INSERT INTO silences (job_id, starts_at, ends_at, reason, created_at) VALUES (?, 0, 9999999999, 'maintenance', 0)`, j.ID)
	e.sloRuns(t, j, store.StatusFailed, 2, e.now.Add(-3*24*time.Hour), time.Minute)
	e.m.CheckSLOs(ctx)
	if k := e.hook.kinds(); len(k) != 0 {
		t.Fatalf("notified during a silence: %v", k)
	}
	if alerts, _, _ := e.s.Alerts(ctx, 10, 0); len(alerts) != 1 || !alerts[0].Silenced {
		t.Fatalf("alerts = %+v", alerts)
	}
}
