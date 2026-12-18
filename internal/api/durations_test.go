package api

import (
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// agentJob registers a host with one cron job and returns the host's key
// and the job's id.
func (e *testEnv) agentJob() (string, int64) {
	e.t.Helper()
	_, key := e.enroll()
	expect(e.t, e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1", Timezone: "UTC"}}), 200)
	expect(e.t, e.agent(key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "k-backup", Type: protocol.JobCron, Source: "/etc/crontab", Line: 3, User: "root", Schedule: "30 3 * * *", Command: "/usr/local/bin/backup.sh"},
	}}), 204)
	var jobs paged[jobDTO]
	e.do("GET", "/api/jobs", nil).json(e.t, &jobs)
	if len(jobs.Items) != 1 {
		e.t.Fatalf("jobs = %+v", jobs)
	}
	return key, jobs.Items[0].ID
}

func TestDurationSettings(t *testing.T) {
	e := newEnv(t)
	e.setup()
	key, id := e.agentJob()
	path := "/api/jobs/" + itoa(id)

	var j jobDTO
	e.do("GET", path, nil).json(t, &j)
	if j.MaxRuntimeMinutes != nil || j.SlowFactor != 0 || !j.SlowFactorIsDefault || j.Overrunning || j.MedianDurationMs != nil {
		t.Fatalf("defaults = %+v", j)
	}
	for _, bad := range []map[string]any{
		{"max_runtime_minutes": 0}, {"max_runtime_minutes": 10081}, {"max_runtime_minutes": "1h"},
		{"slow_factor": 1.2}, {"slow_factor": -1}, {"slow_factor": 101},
	} {
		expect(t, e.do("PATCH", path, bad), 400)
	}
	r := e.do("PATCH", path, map[string]any{"max_runtime_minutes": 30, "slow_factor": 4})
	expect(t, r, 200)
	r.json(t, &j)
	if *j.MaxRuntimeMinutes != 30 || j.SlowFactor != 4 || j.SlowFactorIsDefault {
		t.Fatalf("patched = %+v", j)
	}

	// A run going for 40 minutes is overrunning; finished runs give a median.
	start := time.Now().Add(-40 * time.Minute).UTC()
	expect(t, e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "w-1", JobKey: "k-backup", Source: protocol.SourceWrapper, StartedAt: start},
	}}), 200)
	e.do("GET", path, nil).json(t, &j)
	if !j.Overrunning {
		t.Fatalf("not overrunning: %+v", j)
	}
	end, code := start.Add(90*time.Second), 0
	expect(t, e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "w-1", JobKey: "k-backup", Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &code},
	}}), 200)
	e.do("GET", path, nil).json(t, &j)
	if j.Overrunning || j.MedianDurationMs == nil || *j.MedianDurationMs != 90000 {
		t.Fatalf("after the run: %+v", j)
	}

	r = e.do("PATCH", path, map[string]any{"max_runtime_minutes": nil, "slow_factor": nil})
	expect(t, r, 200)
	r.json(t, &j)
	if j.MaxRuntimeMinutes != nil || !j.SlowFactorIsDefault {
		t.Fatalf("cleared = %+v", j)
	}

	// The server-wide factor.
	expect(t, e.do("PUT", "/api/settings", map[string]any{"slow_factor": 1}), 400)
	r = e.do("PUT", "/api/settings", map[string]any{"slow_factor": 2.5})
	expect(t, r, 200)
	var st settingsDTO
	r.json(t, &st)
	if st.SlowFactor != 2.5 {
		t.Fatalf("settings = %+v", st)
	}
	e.do("GET", path, nil).json(t, &j)
	if j.SlowFactor != 2.5 || !j.SlowFactorIsDefault {
		t.Fatalf("default factor = %+v", j)
	}
}
