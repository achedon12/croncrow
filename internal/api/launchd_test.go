package api

import (
	"fmt"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// launchd jobs from a macOS agent: accepted with their runs, disabled ones
// suspended, next runs from a cron expression or an interval, none from a
// list of expressions.
func TestLaunchdJobs(t *testing.T) {
	e := newEnv(t)
	e.setup()
	_, key := e.enroll()
	expect(t, e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "mac-mini", OS: "macOS 15.2",
		Kernel: "24.2.0", Arch: "arm64", Timezone: "Europe/Paris", LogSource: protocol.SourceLaunchd, AgentVersion: "0.6.0"}}), 200)
	expect(t, e.agent(key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "backup", Type: protocol.JobLaunchd, Source: "/Library/LaunchDaemons/com.example.backup.plist", Description: "com.example.backup",
			Schedule: "30 2 * * *", Command: "/usr/local/bin/restic backup /Users", User: "root"},
		{Key: "cleanup", Type: protocol.JobLaunchd, Source: "/Library/LaunchDaemons/com.example.cleanup.plist", Description: "com.example.cleanup",
			Schedule: "@every 1h", Command: "/usr/local/sbin/cleanup.sh", User: "_cleanup"},
		{Key: "sync", Type: protocol.JobLaunchd, Source: "/Library/LaunchAgents/com.example.sync.plist", Description: "com.example.sync",
			Schedule: "0 * * * *; 15 12 * * *", Command: "sync --quiet"},
		{Key: "report", Type: protocol.JobLaunchd, Source: "/Library/LaunchDaemons/com.example.report.plist", Description: "com.example.report",
			Schedule: "0 8 * * 1", Command: "/opt/report/run", User: "root", Suspended: true},
	}}), 204)

	var jobs paged[jobDTO]
	e.do("GET", "/api/jobs?type=launchd", nil).json(t, &jobs)
	if jobs.Total != 4 {
		t.Fatalf("jobs = %+v", jobs.Items)
	}
	byKey := map[string]jobDTO{}
	for _, j := range jobs.Items {
		byKey[j.Key] = j
	}
	backup := byKey["backup"]
	if backup.Label != "com.example.backup" || backup.Suspended || backup.Trackable || !byKey["report"].Suspended {
		t.Errorf("jobs = %+v", byKey)
	}
	var detail jobDTO
	e.do("GET", fmt.Sprintf("/api/jobs/%d", backup.ID), nil).json(t, &detail)
	if detail.NextRuns == nil || len(*detail.NextRuns) == 0 {
		t.Fatalf("next runs = %v", detail.NextRuns)
	}
	paris, _ := time.LoadLocation("Europe/Paris")
	if l := (*detail.NextRuns)[0].In(paris); l.Hour() != 2 || l.Minute() != 30 {
		t.Errorf("next run %v", l)
	}
	e.do("GET", fmt.Sprintf("/api/jobs/%d", byKey["sync"].ID), nil).json(t, &detail)
	if detail.NextRuns != nil && len(*detail.NextRuns) != 0 {
		t.Errorf("sync next runs = %v", *detail.NextRuns)
	}

	start := time.Now().UTC().Add(-10 * time.Minute)
	end := start.Add(5 * time.Second)
	code := 1
	r := e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "launchd-0123456789abcdef", JobKey: "cleanup", Source: protocol.SourceLaunchd,
			StartedAt: start, EndedAt: &end, ExitCode: &code, Output: "cannot remove /tmp/x\n"},
	}})
	expect(t, r, 200)
	var er protocol.EventsResponse
	r.json(t, &er)
	if er.Accepted != 1 {
		t.Fatalf("events = %+v", er)
	}
	e.do("GET", fmt.Sprintf("/api/jobs/%d", byKey["cleanup"].ID), nil).json(t, &detail)
	if detail.Status != "failing" {
		t.Errorf("status = %s", detail.Status)
	}

	// The host reports macOS and the unified log.
	var hosts []hostDTO
	e.do("GET", "/api/hosts", nil).json(t, &hosts)
	if hosts[0].OS != "macOS 15.2" || hosts[0].LogSource != protocol.SourceLaunchd {
		t.Errorf("host = %+v", hosts[0])
	}
}
