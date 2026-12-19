package api

import (
	"fmt"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// Nomad periodic jobs reported by a host's agent: accepted with their
// runs, stopped ones suspended, next runs in the job's zone from Nomad's
// 6 and 7-field specs, none from several specs; prohibit_overlap kept for
// them only.
func TestNomadJobs(t *testing.T) {
	e := newEnv(t)
	e.setup()
	_, key := e.enroll()
	expect(t, e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "nomad-client-1", OS: "Debian 12",
		Arch: "amd64", Timezone: "UTC", LogSource: protocol.SourceJournal, AgentVersion: "0.9.0"}}), 200)
	expect(t, e.agent(key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "report", Type: protocol.JobNomad, Source: "batch/nightly-report", Description: "nightly-report",
			Schedule: "30 2 * * * *", Timezone: "Europe/Paris", Command: "/app/report --all", Image: "registry.example.com/report:1.4",
			ProhibitOverlap: true},
		{Key: "cleanup", Type: protocol.JobNomad, Source: "default/cleanup", Description: "cleanup",
			Schedule: "0 0 4 * * * *", Timezone: "UTC", Command: "/usr/local/bin/prune-tmp", Suspended: true},
		{Key: "backups", Type: protocol.JobNomad, Source: "default/backups", Description: "Database backups",
			Schedule: "0 1 * * 1-5; 0 3 * * 0,6", Timezone: "America/New_York", Command: "exec: dump/dump"},
		// Only a Nomad job prohibits overlaps.
		{Key: "cron", Type: protocol.JobCron, Source: "/etc/crontab", Schedule: "0 * * * *", Command: "true", ProhibitOverlap: true},
	}}), 204)

	var jobs paged[jobDTO]
	e.do("GET", "/api/jobs?type=nomad", nil).json(t, &jobs)
	if jobs.Total != 3 {
		t.Fatalf("jobs = %+v", jobs.Items)
	}
	byKey := map[string]jobDTO{}
	for _, j := range jobs.Items {
		byKey[j.Key] = j
	}
	report := byKey["report"]
	if report.Label != "nightly-report" || report.Suspended || report.Trackable || !report.ProhibitOverlap ||
		report.Timezone != "Europe/Paris" || !byKey["cleanup"].Suspended || byKey["backups"].Label != "Database backups" {
		t.Errorf("jobs = %+v", byKey)
	}
	var detail jobDTO
	e.do("GET", fmt.Sprintf("/api/jobs/%d", report.ID), nil).json(t, &detail)
	if detail.NextRuns == nil || len(*detail.NextRuns) == 0 {
		t.Fatalf("next runs = %v", detail.NextRuns)
	}
	paris, _ := time.LoadLocation("Europe/Paris")
	if l := (*detail.NextRuns)[0].In(paris); l.Hour() != 2 || l.Minute() != 30 || l.Second() != 0 {
		t.Errorf("next run %v", l)
	}
	e.do("GET", fmt.Sprintf("/api/jobs/%d", byKey["backups"].ID), nil).json(t, &detail)
	if detail.NextRuns != nil && len(*detail.NextRuns) != 0 {
		t.Errorf("backups next runs = %v", *detail.NextRuns)
	}
	var all paged[jobDTO]
	e.do("GET", "/api/jobs?type=cron", nil).json(t, &all)
	if all.Total != 1 || all.Items[0].ProhibitOverlap {
		t.Errorf("cron job = %+v", all.Items)
	}

	start := time.Now().UTC().Add(-10 * time.Minute)
	end := start.Add(70 * time.Second)
	code := 3
	r := e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "nomad-5f0c1e2d3a4b5c6d", JobKey: "report", Source: protocol.SourceNomad,
			StartedAt: start, EndedAt: &end, ExitCode: &code, Output: "[9a1c3e5f report] Terminated: Exit Code: 3\n"},
	}})
	expect(t, r, 200)
	var er protocol.EventsResponse
	r.json(t, &er)
	if er.Accepted != 1 {
		t.Fatalf("events = %+v", er)
	}
	e.do("GET", fmt.Sprintf("/api/jobs/%d", report.ID), nil).json(t, &detail)
	if detail.Status != "failing" || detail.LastRun == nil || detail.LastRun.Source != protocol.SourceNomad {
		t.Errorf("detail = %+v", detail)
	}
	// An unknown type filter is refused, nomad is not.
	expect(t, e.do("GET", "/api/runs?type=nomad", nil), 200)
}
