package api

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

func TestDurationAnomalyAPI(t *testing.T) {
	e := newEnv(t)
	e.setup()
	key, id := e.agentJob()
	path := "/api/jobs/" + itoa(id)

	var j jobDTO
	e.do("GET", path, nil).json(t, &j)
	if j.AnomalyAlert != "" {
		t.Fatalf("default = %q", j.AnomalyAlert)
	}
	for _, bad := range []any{"short", 1, true, strings.Repeat("x", 40)} {
		expect(t, e.do("PATCH", path, map[string]any{"anomaly_alert": bad}), 400)
	}
	r := e.do("PATCH", path, map[string]any{"anomaly_alert": "both"})
	expect(t, r, 200)
	r.json(t, &j)
	if j.AnomalyAlert != "both" {
		t.Fatalf("patched = %q", j.AnomalyAlert)
	}
	var audit paged[store.AuditEntry]
	e.do("GET", "/api/audit?action=job.update", nil).json(t, &audit)
	if len(audit.Items) == 0 || !strings.Contains(audit.Items[0].Details, `anomaly_alert: "both"`) {
		t.Fatalf("audit = %+v", audit.Items)
	}

	// Twelve runs of a minute, then one of ten: the last is marked.
	base := time.Now().Add(-30 * time.Hour).UTC().Truncate(time.Second)
	for i := 0; i <= 12; i++ {
		start := base.Add(time.Duration(i) * time.Hour)
		took := time.Minute
		if i == 12 {
			took = 10 * time.Minute
		}
		end, code := start.Add(took), 0
		expect(t, e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
			{RunID: "a-" + strconv.Itoa(i), JobKey: "k-backup", Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &code},
		}}), 200)
	}
	var runs paged[runDTO]
	e.do("GET", path+"/runs", nil).json(t, &runs)
	if len(runs.Items) != 13 || runs.Items[0].DurationAnomaly == nil || *runs.Items[0].DurationAnomaly != "long" ||
		runs.Items[0].ExpectedDurationMs == nil || *runs.Items[0].ExpectedDurationMs != 60000 || runs.Items[1].DurationAnomaly != nil {
		t.Fatalf("runs = %+v", runs.Items[:2])
	}
	var one runDTO
	e.do("GET", "/api/runs/"+itoa(runs.Items[0].ID), nil).json(t, &one)
	if one.DurationAnomaly == nil || *one.DurationAnomaly != "long" {
		t.Fatalf("run = %+v", one)
	}
	csv := e.do("GET", path+"/runs.csv", nil)
	expect(t, csv, 200)
	lines := strings.Split(strings.TrimSpace(string(csv.body)), "\n")
	if !strings.HasSuffix(lines[0], ",duration_anomaly,expected_duration_ms") || !strings.HasSuffix(strings.TrimSpace(lines[1]), ",long,60000") {
		t.Fatalf("csv = %s", lines[:2])
	}
	var trend trendDTO
	e.do("GET", path+"/trends?days=7", nil).json(t, &trend)
	last := trend.Points[len(trend.Points)-1]
	if last.DurationAnomaly != anomalyHigh {
		t.Fatalf("trend = %+v", last)
	}
	// The job asked for it: an alert of its own kind.
	var alerts paged[alertDTO]
	e.do("GET", "/api/alerts", nil).json(t, &alerts)
	if len(alerts.Items) != 1 || alerts.Items[0].Kind != store.AlertDurationAnomaly {
		t.Fatalf("alerts = %+v", alerts.Items)
	}
}

func TestDurationAnomalySettingTeams(t *testing.T) {
	f := newTeamFixture(t)
	path := "/api/jobs/" + itoa(f.job)
	expect(t, f.as[store.TeamViewer].do("PATCH", path, map[string]any{"anomaly_alert": "long"}), 403)
	expect(t, f.as["outsider"].do("PATCH", path, map[string]any{"anomaly_alert": "long"}), 404)
	r := f.as[store.TeamEditor].do("PATCH", path, map[string]any{"anomaly_alert": "long"})
	expect(t, r, 200)
	var j jobDTO
	r.json(t, &j)
	if j.AnomalyAlert != "long" {
		t.Fatalf("job = %+v", j)
	}
}
