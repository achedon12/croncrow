package store

import (
	"errors"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

func TestComputeSLOReport(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	for _, c := range []struct {
		name                       string
		objective                  float64
		window, fast, slow         SLOCounts
		sli                        *float64
		allowed, consumed, remains float64
		burn1h, burn24h            float64
		status                     string
	}{
		{name: "empty window", objective: 99, sli: nil, allowed: 0, consumed: 0, remains: 100, status: SLOHealthy},
		{name: "all good", objective: 99.5, window: SLOCounts{200, 200}, fast: SLOCounts{1, 1}, slow: SLOCounts{24, 24},
			sli: f(100), allowed: 1, consumed: 0, remains: 100, status: SLOHealthy},
		{name: "half the budget", objective: 99, window: SLOCounts{995, 1000}, slow: SLOCounts{23, 24},
			sli: f(99.5), allowed: 10, consumed: 50, remains: 50, burn24h: 4.17, status: SLOHealthy},
		{name: "at risk", objective: 99, window: SLOCounts{992, 1000}, fast: SLOCounts{0, 1}, slow: SLOCounts{22, 24},
			sli: f(99.2), allowed: 10, consumed: 80, remains: 20, burn1h: 100, burn24h: 8.33, status: SLOAtRisk},
		{name: "exhausted, capped at zero", objective: 99, window: SLOCounts{950, 1000},
			sli: f(95), allowed: 10, consumed: 500, remains: 0, status: SLOExhausted},
		{name: "100 percent objective, all good", objective: 100, window: SLOCounts{30, 30}, slow: SLOCounts{1, 1},
			sli: f(100), allowed: 0, consumed: 0, remains: 100, status: SLOHealthy},
		{name: "100 percent objective, one bad", objective: 100, window: SLOCounts{29, 30}, slow: SLOCounts{0, 1},
			sli: f(96.667), allowed: 0, consumed: SLOMaxRatio, remains: 0, burn24h: SLOMaxRatio, status: SLOExhausted},
		{name: "zero total in burn windows", objective: 90, window: SLOCounts{9, 10}, fast: SLOCounts{0, 0},
			sli: f(90), allowed: 1, consumed: 100, remains: 0, status: SLOExhausted},
	} {
		r := ComputeSLOReport(c.objective, c.window, c.fast, c.slow)
		if (r.SLI == nil) != (c.sli == nil) || r.SLI != nil && *r.SLI != *c.sli {
			t.Errorf("%s: sli = %v", c.name, r.SLI)
		}
		if r.AllowedFailures != c.allowed || r.ConsumedPercent != c.consumed || r.RemainingPercent != c.remains {
			t.Errorf("%s: budget = %v allowed, %v%% consumed, %v%% left", c.name, r.AllowedFailures, r.ConsumedPercent, r.RemainingPercent)
		}
		if r.BurnRate1h != c.burn1h || r.BurnRate24h != c.burn24h {
			t.Errorf("%s: burn rates = %v %v", c.name, r.BurnRate1h, r.BurnRate24h)
		}
		if r.Status != c.status || r.Bad != c.window.Total-c.window.Good {
			t.Errorf("%s: status = %s, bad = %d", c.name, r.Status, r.Bad)
		}
	}
}

func TestBurnRate(t *testing.T) {
	for _, c := range []struct {
		objective float64
		counts    SLOCounts
		want      float64
	}{
		{99, SLOCounts{0, 0}, 0},
		{99, SLOCounts{100, 100}, 0},
		{99, SLOCounts{99, 100}, 1},
		{99, SLOCounts{90, 100}, 10},
		{99.9, SLOCounts{0, 1}, SLOMaxRatio},
		{100, SLOCounts{0, 1}, SLOMaxRatio},
		{50, SLOCounts{0, 4}, 2},
	} {
		if got := BurnRate(c.objective, c.counts); got != c.want {
			t.Errorf("BurnRate(%v, %+v) = %v, want %v", c.objective, c.counts, got, c.want)
		}
	}
}

// sloRun records a run directly: status, start and whether it was manual.
func sloRun(t *testing.T, s *Store, job *Job, status string, at time.Time, manual bool) {
	t.Helper()
	if _, err := s.DB.Exec(`INSERT INTO runs (job_id, host_id, source, status, scheduled_at, started_at, manual) VALUES (?, ?, 'wrapper', ?, ?, ?, ?)`,
		job.ID, job.HostID, status, at.Unix(), at.Unix(), b2i(manual)); err != nil {
		t.Fatal(err)
	}
}

func TestSLOReportsAndTargets(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	if err := s.SyncInventory(ctx, h.ID, []protocol.Job{
		{Key: "a", Type: "cron", Schedule: "0 * * * *", Command: "/a"},
		{Key: "b", Type: "cron", Schedule: "0 * * * *", Command: "/b"},
		{Key: "c", Type: "cron", Schedule: "0 * * * *", Command: "/c"},
	}); err != nil {
		t.Fatal(err)
	}
	a, _ := s.JobByKey(ctx, h.ID, "a")
	b, _ := s.JobByKey(ctx, h.ID, "b")
	c, _ := s.JobByKey(ctx, h.ID, "c")
	other, err := s.CreateTeam(ctx, "Other")
	if err != nil {
		t.Fatal(err)
	}
	// c belongs to another team, b carries the tag through its host.
	if err := s.SetJobTeam(ctx, c.ID, &other.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetJobTags(ctx, a.ID, []string{"backup"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetJobTags(ctx, c.ID, []string{"backup"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	// a: 8 successes and a failure over the window, one failure in the
	// last hour, a manual failure and a run older than the window.
	for i := 0; i < 8; i++ {
		sloRun(t, s, a, StatusSuccess, now.Add(-time.Duration(i+2)*24*time.Hour), false)
	}
	sloRun(t, s, a, StatusFailed, now.Add(-30*time.Minute), false)
	sloRun(t, s, a, StatusFailed, now.Add(-20*time.Minute), true)
	sloRun(t, s, a, StatusFailed, now.Add(-40*24*time.Hour), false)
	// b: a success, a missed run and one still running.
	sloRun(t, s, b, StatusSuccess, now.Add(-5*time.Hour), false)
	sloRun(t, s, b, StatusMissed, now.Add(-3*time.Hour), false)
	sloRun(t, s, b, StatusRunning, now.Add(-time.Minute), false)
	// c: other team, failures only.
	sloRun(t, s, c, StatusFailed, now.Add(-2*time.Hour), false)

	success, punctual := 90.0, 95.0
	budget := 20
	mk := func(in SLOInput) *SLO {
		t.Helper()
		in.SuccessObjective, in.PunctualityObjective, in.WindowDays = &success, &punctual, 30
		in.AlertBudgetPercent = &budget
		id, err := s.CreateSLO(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		o, err := s.SLOByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	onJob := mk(SLOInput{Name: "A", Target: SLOTargetJob, JobID: a.ID})
	onTag := mk(SLOInput{Name: "Backups", Target: SLOTargetTag, Tag: "backup", TeamID: DefaultTeamID})
	onTeam := mk(SLOInput{Name: "Default team", Target: SLOTargetTeam, TeamID: DefaultTeamID})
	if onJob.TeamID != DefaultTeamID || onJob.Job == nil || onJob.Job.Label == "" || onJob.Job.Hostname != "web-1" {
		t.Fatalf("job objective = %+v %+v", onJob, onJob.Job)
	}
	list := []SLO{*onJob, *onTag, *onTeam}
	if err := s.SLOReports(ctx, list, now); err != nil {
		t.Fatal(err)
	}
	// Job a: 8 good out of 9 finished; 9 expected, all started.
	if r := list[0].Success; r.Good != 8 || r.Total != 9 || r.BurnRate1h != 10 || list[0].Jobs != 1 {
		t.Fatalf("job success = %+v (jobs %d)", r, list[0].Jobs)
	}
	if r := list[0].Punctuality; r.Good != 9 || r.Total != 9 || r.RemainingPercent != 100 {
		t.Fatalf("job punctuality = %+v", r)
	}
	// The tag: a only (c is another team's, b doesn't carry it).
	if r := list[1].Success; r.Total != 9 || list[1].Jobs != 1 {
		t.Fatalf("tag success = %+v (jobs %d)", r, list[1].Jobs)
	}
	// The team: a and b; b's running run counts as started on time, not
	// as finished; its missed run is the only late one, and did not
	// succeed either.
	if r := list[2].Success; r.Good != 9 || r.Total != 11 || list[2].Jobs != 2 {
		t.Fatalf("team success = %+v (jobs %d)", r, list[2].Jobs)
	}
	if r := list[2].Punctuality; r.Good != 11 || r.Total != 12 {
		t.Fatalf("team punctuality = %+v", r)
	}
	// Two bad runs are more than the 10 % allowed of eleven: exhausted.
	if list[2].Status != SLOExhausted || list[2].Success.RemainingPercent != 0 {
		t.Fatalf("team status = %s", list[2].Status)
	}

	// Objectives covering each job.
	cover := func(j *Job, sc Scope) []string {
		t.Helper()
		j, _ = s.JobByID(ctx, j.ID)
		l, err := s.SLOsForJob(ctx, j, sc)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, o := range l {
			names = append(names, o.Name)
		}
		return names
	}
	if got := cover(a, AllTeams()); len(got) != 3 {
		t.Fatalf("a covered by %v", got)
	}
	if got := cover(b, AllTeams()); len(got) != 1 || got[0] != "Default team" {
		t.Fatalf("b covered by %v", got)
	}
	if got := cover(c, AllTeams()); len(got) != 0 {
		t.Fatalf("c covered by %v", got)
	}
	// Scopes.
	if l, err := s.SLOs(ctx, OnlyTeams(other.ID)); err != nil || len(l) != 0 {
		t.Fatalf("other team's objectives = %+v %v", l, err)
	}
	if l, err := s.SLOs(ctx, OnlyTeams(DefaultTeamID)); err != nil || len(l) != 3 {
		t.Fatalf("default team's objectives = %d %v", len(l), err)
	}
	// Moving a to the other team moves its objective along.
	if err := s.SetJobTeam(ctx, a.ID, &other.ID); err != nil {
		t.Fatal(err)
	}
	if o, err := s.SLOByID(ctx, onJob.ID); err != nil || o.TeamID != other.ID {
		t.Fatalf("moved objective = %+v %v", o, err)
	}
	// A removed job's runs no longer count.
	if _, err := s.DB.Exec(`UPDATE jobs SET removed_at = ? WHERE id = ?`, now.Unix(), b.ID); err != nil {
		t.Fatal(err)
	}
	list = []SLO{*onTeam}
	if err := s.SLOReports(ctx, list, now); err != nil {
		t.Fatal(err)
	}
	if list[0].Jobs != 0 || list[0].Success.Total != 0 || list[0].Success.SLI != nil || list[0].Status != SLOHealthy {
		t.Fatalf("team after the moves = %+v %+v", list[0], list[0].Success)
	}
}

func TestSLOHistory(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	_ = s.SyncInventory(ctx, h.ID, []protocol.Job{{Key: "a", Type: "cron", Schedule: "0 3 * * *", Command: "/a"}})
	a, _ := s.JobByKey(ctx, h.ID, "a")
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 7; i++ {
		status := StatusSuccess
		if i == 3 {
			status = StatusFailed
		}
		sloRun(t, s, a, status, time.Date(2026, 12, 13+i, 3, 0, 0, 0, time.UTC), false)
	}
	obj := 50.0
	id, err := s.CreateSLO(ctx, SLOInput{Name: "A", Target: SLOTargetJob, JobID: a.ID, WindowDays: 7, SuccessObjective: &obj})
	if err != nil {
		t.Fatal(err)
	}
	o, _ := s.SLOByID(ctx, id)
	points, err := s.SLOHistory(ctx, o, now)
	if err != nil || len(points) != 7 {
		t.Fatalf("points = %d %v", len(points), err)
	}
	if !points[0].Day.Equal(time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)) || points[0].SuccessTotal != 1 || points[0].PunctualityRemainingPercent != nil {
		t.Fatalf("first point = %+v", points[0])
	}
	// Day 4 fails: 1 bad out of 4, half of 4 allowed → 50 % consumed.
	if r := points[3].SuccessRemainingPercent; r == nil || *r != 50 {
		t.Fatalf("day 4 = %+v", points[3])
	}
	if r := points[6].SuccessRemainingPercent; r == nil || *r != 71.4 {
		t.Fatalf("last day = %v", *r)
	}
}

func TestSLOAlertingAndChanges(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	_ = s.SyncInventory(ctx, h.ID, []protocol.Job{{Key: "a", Type: "cron", Schedule: "0 3 * * *", Command: "/a"}})
	a, _ := s.JobByKey(ctx, h.ID, "a")
	obj, burn := 99.0, 10.0
	id, err := s.CreateSLO(ctx, SLOInput{Name: "A", Target: SLOTargetJob, JobID: a.ID, WindowDays: 30, SuccessObjective: &obj, AlertBurnRate: &burn})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSLOAlerting(ctx, id, false, true); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAlert(ctx, &Alert{Type: AlertSLO, JobID: &a.ID, SLOID: &id, Title: "burning"}); err != nil {
		t.Fatal(err)
	}
	alerts, _, err := s.AlertsIn(ctx, OnlyTeams(DefaultTeamID), 10, 0)
	if err != nil || len(alerts) != 1 || alerts[0].SLOID == nil || *alerts[0].SLOID != id || alerts[0].ResolvedAt != nil {
		t.Fatalf("alerts = %+v %v", alerts, err)
	}
	// Renaming keeps the alert raised; turning the alert off ends it.
	in := SLOInput{Name: "Renamed", Target: SLOTargetJob, JobID: a.ID, WindowDays: 30, SuccessObjective: &obj, AlertBurnRate: &burn}
	if err := s.UpdateSLO(ctx, id, in); err != nil {
		t.Fatal(err)
	}
	if o, _ := s.SLOByID(ctx, id); !o.BurnAlerting || o.Name != "Renamed" {
		t.Fatalf("after a rename = %+v", o)
	}
	in.AlertBurnRate = nil
	if err := s.UpdateSLO(ctx, id, in); err != nil {
		t.Fatal(err)
	}
	if o, _ := s.SLOByID(ctx, id); o.BurnAlerting {
		t.Fatalf("alert still raised: %+v", o)
	}
	if alerts, _, _ := s.AlertsIn(ctx, AllTeams(), 10, 0); alerts[0].ResolvedAt == nil {
		t.Fatal("alert not resolved")
	}
	// An alert about a team's objective: in that team's list only.
	other, _ := s.CreateTeam(ctx, "Other")
	team, err := s.CreateSLO(ctx, SLOInput{Name: "T", Target: SLOTargetTeam, TeamID: other.ID, WindowDays: 7, SuccessObjective: &obj})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAlert(ctx, &Alert{Type: AlertSLO, SLOID: &team, TeamID: &other.ID, Title: "team"}); err != nil {
		t.Fatal(err)
	}
	if l, _, _ := s.AlertsIn(ctx, OnlyTeams(DefaultTeamID), 10, 0); len(l) != 1 {
		t.Fatalf("default team's alerts = %d", len(l))
	}
	if l, _, _ := s.AlertsIn(ctx, OnlyTeams(other.ID), 10, 0); len(l) != 1 || *l[0].TeamID != other.ID {
		t.Fatalf("other team's alerts = %+v", l)
	}
	// Deleting resolves its alerts and keeps them.
	if err := s.DeleteSLO(ctx, team); err != nil {
		t.Fatal(err)
	}
	if l, _, _ := s.AlertsIn(ctx, OnlyTeams(other.ID), 10, 0); len(l) != 1 || l[0].ResolvedAt == nil || l[0].SLOID != nil {
		t.Fatalf("after delete = %+v", l)
	}
	if err := s.DeleteSLO(ctx, team); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice = %v", err)
	}
	// Deleting the job deletes its objective.
	if _, err := s.DB.Exec(`DELETE FROM jobs WHERE id = ?`, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SLOByID(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("objective of a deleted job = %v", err)
	}
}
