package api

import (
	"encoding/csv"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

func TestRunsCSV(t *testing.T) {
	e := newEnv(t)
	e.setup()
	key, id := e.agentJob()
	start := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	end, code := start.Add(2*time.Second), 3
	expect(t, e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "w-1", JobKey: "k-backup", Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &code, Output: "=cmd|' /C calc'!A0 secret output"},
	}}), 200)
	r := e.do("GET", "/api/jobs/"+itoa(id)+"/runs.csv", nil)
	expect(t, r, 200)
	if r.header.Get("Content-Type") != "text/csv; charset=utf-8" || !strings.Contains(r.header.Get("Content-Disposition"), `filename="croncrow-runs-`+itoa(id)+`-backup.csv"`) {
		t.Fatalf("headers = %v", r.header)
	}
	rows, err := csv.NewReader(strings.NewReader(string(r.body))).ReadAll()
	if err != nil || len(rows) != 2 || rows[0][0] != "id" || rows[1][1] != "failed" || rows[1][6] != "2000" || rows[1][7] != "3" || rows[1][4] != start.Format(time.RFC3339) {
		t.Fatalf("csv = %q %v", r.body, err)
	}
	if strings.Contains(string(r.body), "secret output") {
		t.Fatal("output exported")
	}
	expect(t, e.do("GET", "/api/jobs/999/runs.csv", nil), 404)
}
