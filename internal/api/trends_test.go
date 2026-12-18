package api

import (
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

func TestMarkTrend(t *testing.T) {
	var points []store.TrendPoint
	at := time.Unix(1_800_000_000, 0)
	add := func(ms int64, out int64, status string) {
		d := ms
		points = append(points, store.TrendPoint{RunID: int64(len(points) + 1), StartedAt: at.Add(time.Duration(len(points)) * time.Hour),
			Status: status, DurationMs: &d, OutputBytes: out})
	}
	for i := range 12 {
		add(60_000+int64(i%3)*1000, 2048+int64(i%2)*10, store.StatusSuccess)
	}
	add(600_000, 2050, store.StatusSuccess)  // ten times slower
	add(61_000, 900_000, store.StatusFailed) // a huge output
	add(3_000, 2048, store.StatusSuccess)    // far quicker
	add(62_000, 2040, store.StatusSuccess)

	tr := markTrend(points)
	got := map[int64][2]string{}
	for _, p := range tr.Points {
		if p.DurationAnomaly != "" || p.OutputAnomaly != "" {
			got[p.RunID] = [2]string{p.DurationAnomaly, p.OutputAnomaly}
		}
	}
	want := map[int64][2]string{13: {"high", ""}, 14: {"", "high"}, 15: {"low", ""}}
	if len(got) != len(want) || tr.Anomalies != 3 {
		t.Fatalf("anomalies = %v (%d)", got, tr.Anomalies)
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("run %d = %v, want %v", id, got[id], w)
		}
	}
	if tr.DurationMedianMs == nil || *tr.DurationMedianMs != 61_000 {
		t.Fatalf("median = %v", tr.DurationMedianMs)
	}

	// Too few runs to judge: nothing is unusual.
	if few := markTrend(points[:5]); few.Anomalies != 0 {
		t.Fatalf("short history flagged %d", few.Anomalies)
	}
	// A tiny job taking twice as long is no news.
	var tiny []store.TrendPoint
	for i := range 10 {
		d := int64(200)
		if i == 9 {
			d = 900
		}
		tiny = append(tiny, store.TrendPoint{RunID: int64(i), DurationMs: &d, Status: store.StatusSuccess})
	}
	if markTrend(tiny).Anomalies != 0 {
		t.Fatal("a sub-second change was flagged")
	}
}

func TestTrendsAndHeatmapAPI(t *testing.T) {
	e := newEnv(t)
	e.setup()
	key, id := e.agentJob()
	now := time.Now().UTC()
	for i := range 3 {
		exit := 0
		if i == 2 {
			exit = 1
		}
		e.reportRun(key, "k-backup", now.Add(-time.Duration(3-i)*time.Hour), exit)
	}
	var tr trendDTO
	r := e.do("GET", "/api/jobs/"+itoa(id)+"/trends?days=7", nil)
	expect(t, r, 200)
	r.json(t, &tr)
	if tr.Days != 7 || len(tr.Points) != 3 || tr.Points[2].Status != "failed" {
		t.Fatalf("trend = %+v", tr)
	}
	expect(t, e.do("GET", "/api/jobs/"+itoa(id)+"/trends?days=8", nil), 400)
	expect(t, e.do("GET", "/api/jobs/999/trends", nil), 404)

	var job jobDTO
	e.do("GET", "/api/jobs/"+itoa(id), nil).json(t, &job)
	var hm heatmapDTO
	r = e.do("GET", "/api/hosts/"+itoa(job.HostID)+"/heatmap?tz=UTC", nil)
	expect(t, r, 200)
	r.json(t, &hm)
	runs, failed := 0, 0
	for d := range 7 {
		for h := range 24 {
			runs += hm.Runs[d][h]
			failed += hm.Failed[d][h]
		}
	}
	if runs != 3 || failed != 1 || hm.Timezone != "UTC" {
		t.Fatalf("heatmap = %+v", hm)
	}
	last := now.Add(-time.Hour)
	if hm.Failed[(int(last.Weekday())+6)%7][last.Hour()] != 1 {
		t.Fatalf("the failure is not in its cell: %+v", hm.Failed)
	}
	expect(t, e.do("GET", "/api/hosts/"+itoa(job.HostID)+"/heatmap?tz=Not/AZone", nil), 400)
	expect(t, e.do("GET", "/api/hosts/999/heatmap", nil), 404)
}

// reportRun sends a finished wrapper run of the job.
func (e *testEnv) reportRun(key, jobKey string, start time.Time, exit int) {
	e.t.Helper()
	end := start.Add(time.Minute)
	expect(e.t, e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "r-" + start.Format(time.RFC3339Nano), JobKey: jobKey, Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &exit},
	}}), 200)
}
