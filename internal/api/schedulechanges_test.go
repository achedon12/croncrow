package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// TestScheduleChangesAPI covers the history of a job's definition: an
// edited crontab line followed through the job that replaces it, read by
// the team, hidden from others, and notified only to the channels that
// asked for it.
func TestScheduleChangesAPI(t *testing.T) {
	f := newTeamFixture(t)
	got := &captured{}
	hook := got.server(t, 200)
	// A channel of team A that does not take schedule changes, and one
	// that does.
	expect(t, f.admin.do("POST", "/api/channels", map[string]any{"name": "failures", "type": "webhook",
		"config": map[string]string{"url": hook.URL}, "events": []string{"failure"}}), 201)
	cmd := "/usr/bin/" + marker + "-backup"
	line := func(key, schedule, command string, n int) protocol.Job {
		return protocol.Job{Key: key, Type: protocol.JobCron, Source: "/etc/cron.d/x", Line: n, User: "root", Schedule: schedule, Command: command, Trackable: true}
	}
	// A second line appears: no channel takes it.
	expect(t, f.admin.agent(f.key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{line("k1", "0 3 * * *", cmd, 1), line("k2", "0 4 * * *", "/usr/bin/report", 2)}}), 204)
	if len(got.bodies) != 0 {
		t.Fatalf("notified without a channel for it: %v", got.bodies)
	}
	expect(t, f.admin.do("POST", "/api/channels", map[string]any{"name": "changes", "type": "webhook",
		"config": map[string]string{"url": hook.URL}, "events": []string{"schedule_changed"}, "team_id": f.a}), 201)

	// Line 1 edited: its schedule and command change, which gives it
	// another key; line 2 is removed.
	expect(t, f.admin.agent(f.key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{line("k1b", "30 3 * * *", cmd+" --full", 1)}}), 204)
	var jobs paged[jobDTO]
	f.admin.do("GET", "/api/jobs?host="+itoa(f.host), nil).json(t, &jobs)
	if len(jobs.Items) != 1 {
		t.Fatalf("jobs = %+v", jobs.Items)
	}
	cur := jobs.Items[0]
	// The new job carries the line's tag (set on the first job).
	if len(cur.Tags) != 1 || cur.Tags[0] != marker {
		t.Errorf("tags not carried over: %v", cur.Tags)
	}

	viewer := f.as[store.TeamViewer]
	var hist paged[store.JobChange]
	r := viewer.do("GET", "/api/jobs/"+itoa(cur.ID)+"/changes", nil)
	expect(t, r, http.StatusOK)
	r.json(t, &hist)
	if hist.Total != 1 || hist.Items[0].Kind != store.ChangeChanged || hist.Items[0].RelatedJobID == nil || *hist.Items[0].RelatedJobID != f.job ||
		hist.Items[0].Fields["schedule"] != (store.FieldChange{Old: "0 3 * * *", New: "30 3 * * *"}) {
		t.Fatalf("history = %+v", hist)
	}
	var detail struct {
		ScheduleChangedAt *string `json:"schedule_changed_at"`
	}
	viewer.do("GET", "/api/jobs/"+itoa(cur.ID), nil).json(t, &detail)
	if detail.ScheduleChangedAt == nil {
		t.Error("schedule_changed_at missing")
	}

	var fleet paged[store.JobChange]
	viewer.do("GET", "/api/schedule-changes?host="+itoa(f.host), nil).json(t, &fleet)
	kinds := map[string]int{}
	for _, c := range fleet.Items {
		kinds[c.Kind]++
	}
	if kinds[store.ChangeAppeared] != 1 || kinds[store.ChangeChanged] != 1 || kinds[store.ChangeReplaced] != 1 || kinds[store.ChangeRemoved] != 1 {
		t.Fatalf("fleet changes = %v", kinds)
	}
	viewer.do("GET", "/api/schedule-changes?kind=removed", nil).json(t, &fleet)
	if fleet.Total != 1 {
		t.Errorf("kind filter: %+v", fleet)
	}
	for _, bad := range []string{"?kind=edited", "?host=x", "?since=yesterday"} {
		expect(t, viewer.do("GET", "/api/schedule-changes"+bad, nil), http.StatusBadRequest)
	}

	// Another team sees neither the history nor the changes.
	outsider := f.as["outsider"]
	if r := outsider.do("GET", "/api/jobs/"+itoa(cur.ID)+"/changes", nil); r.status != http.StatusNotFound || strings.Contains(string(r.body), marker) {
		t.Errorf("history as an outsider: %d %s", r.status, r.body)
	}
	if r := outsider.do("GET", "/api/schedule-changes", nil); r.status != http.StatusOK || strings.Contains(string(r.body), marker) {
		t.Errorf("changes as an outsider: %d %s", r.status, r.body)
	}
	expect(t, outsider.do("GET", "/api/schedule-changes?team="+itoa(f.a), nil), http.StatusNotFound)

	// One notification for the sync, to the channel that asked for it,
	// without the command's values.
	if len(got.bodies) != 1 {
		t.Fatalf("notifications = %d: %v", len(got.bodies), got.bodies)
	}
	var msg struct {
		Event   string `json:"event"`
		Title   string `json:"title"`
		Changes []struct {
			Kind   string                       `json:"kind"`
			Fields map[string]map[string]string `json:"fields"`
		} `json:"changes"`
	}
	if err := json.Unmarshal([]byte(got.bodies[0]), &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Event != store.AlertScheduleChanged || len(msg.Changes) != 2 || strings.Contains(got.bodies[0], "--full") {
		t.Fatalf("notification = %s", got.bodies[0])
	}
	for _, c := range msg.Changes {
		if c.Kind == store.ChangeChanged && (c.Fields["schedule"]["new"] != "30 3 * * *" || c.Fields["command"]["new"] != "") {
			t.Errorf("change = %+v", c)
		}
	}
	// The alert is in the list, of team A only.
	var alerts paged[struct {
		Kind string `json:"kind"`
	}]
	viewer.do("GET", "/api/alerts", nil).json(t, &alerts)
	found := false
	for _, a := range alerts.Items {
		found = found || a.Kind == store.AlertScheduleChanged
	}
	if !found {
		t.Errorf("alerts = %+v", alerts.Items)
	}
	if r := outsider.do("GET", "/api/alerts", nil); strings.Contains(string(r.body), store.AlertScheduleChanged) {
		t.Errorf("outsider alerts: %s", r.body)
	}
}
