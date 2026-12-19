package api

import (
	"fmt"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// Kubernetes CronJobs and Ofelia jobs: stored with their own fields,
// their runs accepted, their next runs computed from their schedule.
func TestKubernetesAndOfeliaJobs(t *testing.T) {
	e := newEnv(t)
	e.setup()
	_, key := e.enroll()
	expect(t, e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "k8s-prod", Timezone: "UTC", LogSource: "kubernetes"}}), 200)
	expect(t, e.agent(key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "report", Type: protocol.JobK8sCronJob, Source: "batch/nightly-report", Description: "nightly-report", Schedule: "30 2 * * *",
			Timezone: "Europe/Paris", Command: "/app/report --all", Image: "registry.example.com/report:1.4"},
		{Key: "paused", Type: protocol.JobK8sCronJob, Source: "batch/cleanup", Description: "cleanup", Schedule: "*/15 * * * *",
			Suspended: true, Image: "alpine:3.20"},
		{Key: "reload", Type: protocol.JobOfelia, Source: "web:ofelia.job-exec.reload", Description: "reload", Schedule: "0 0 4 * * *",
			Command: "nginx -s reload", Container: "web-nginx-1"},
		{Key: "every", Type: protocol.JobOfelia, Source: "ofelia:ofelia.job-local.prune", Description: "prune", Schedule: "@every 6h",
			Command: "find /tmp -delete", Suspended: true},
		{Key: "unknown", Type: "nomad-periodic", Schedule: "* * * * *", Command: "x"},
	}}), 204)

	var jobs paged[jobDTO]
	e.do("GET", "/api/jobs", nil).json(t, &jobs)
	if jobs.Total != 4 {
		t.Fatalf("jobs = %+v", jobs.Items)
	}
	byKey := map[string]jobDTO{}
	for _, j := range jobs.Items {
		byKey[j.Key] = j
	}
	report := byKey["report"]
	if report.Type != protocol.JobK8sCronJob || report.Label != "nightly-report" || report.Timezone != "Europe/Paris" ||
		report.Image == nil || *report.Image != "registry.example.com/report:1.4" || report.Suspended || report.Trackable {
		t.Errorf("report = %+v", report)
	}
	// Only a CronJob can be suspended.
	if !byKey["paused"].Suspended || byKey["every"].Suspended {
		t.Errorf("suspended: %v %v", byKey["paused"].Suspended, byKey["every"].Suspended)
	}
	if c := byKey["reload"].Container; c == nil || *c != "web-nginx-1" {
		t.Errorf("container = %v", c)
	}

	// Next runs: in the CronJob's zone, with seconds, none when suspended.
	var detail jobDTO
	e.do("GET", fmt.Sprintf("/api/jobs/%d", report.ID), nil).json(t, &detail)
	if detail.NextRuns == nil || len(*detail.NextRuns) == 0 {
		t.Fatalf("next runs = %v", detail.NextRuns)
	}
	paris, _ := time.LoadLocation("Europe/Paris")
	for _, n := range *detail.NextRuns {
		if l := n.In(paris); l.Hour() != 2 || l.Minute() != 30 {
			t.Errorf("next run %v is not 02:30 in Paris", n)
		}
	}
	e.do("GET", fmt.Sprintf("/api/jobs/%d", byKey["paused"].ID), nil).json(t, &detail)
	if detail.NextRuns == nil || len(*detail.NextRuns) != 0 {
		t.Errorf("suspended next runs = %v", detail.NextRuns)
	}
	e.do("GET", fmt.Sprintf("/api/jobs/%d", byKey["reload"].ID), nil).json(t, &detail)
	if detail.NextRuns == nil || len(*detail.NextRuns) == 0 || (*detail.NextRuns)[0].UTC().Hour() != 4 {
		t.Errorf("6-field next runs = %v", detail.NextRuns)
	}

	// Runs from both sources.
	now := time.Now().UTC().Add(-10 * time.Minute)
	end := now.Add(2 * time.Minute)
	fail, ok := 3, 0
	r := e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "k8s-uid-1", JobKey: "report", Source: protocol.SourceKubernetes, StartedAt: now, EndedAt: &end, ExitCode: &fail, Output: "connection refused\n"},
		{RunID: "ofelia-5a8f", JobKey: "every", Source: protocol.SourceOfelia, StartedAt: now, EndedAt: &end, ExitCode: &ok},
		{RunID: "x", JobKey: "every", Source: "rundeck", StartedAt: now},
	}})
	expect(t, r, 200)
	var er protocol.EventsResponse
	r.json(t, &er)
	if er.Accepted != 2 || er.Ignored != 1 {
		t.Fatalf("events = %+v", er)
	}
	// @every: one interval after the last run.
	e.do("GET", fmt.Sprintf("/api/jobs/%d", byKey["every"].ID), nil).json(t, &detail)
	if detail.Status != "ok" || detail.NextRuns == nil || len(*detail.NextRuns) == 0 || !(*detail.NextRuns)[0].Equal(now.Truncate(time.Second).Add(6*time.Hour)) {
		t.Errorf("@every job = %+v next %v", detail, detail.NextRuns)
	}
	e.do("GET", fmt.Sprintf("/api/jobs/%d", report.ID), nil).json(t, &detail)
	if detail.Status != "failing" {
		t.Errorf("status = %s", detail.Status)
	}

	// The type filter knows the new types.
	e.do("GET", "/api/jobs?type=ofelia", nil).json(t, &jobs)
	if jobs.Total != 2 {
		t.Errorf("ofelia jobs = %d", jobs.Total)
	}
	expect(t, e.do("GET", "/api/jobs?type=k8s-cronjob", nil), 200)

	// The calendar leaves the suspended CronJob out.
	var cal calendarDTO
	e.do("GET", "/api/calendar", nil).json(t, &cal)
	for _, h := range cal.Hosts {
		for _, j := range h.Jobs {
			if j.ID == byKey["paused"].ID {
				t.Error("a suspended CronJob in the calendar")
			}
		}
	}
}
