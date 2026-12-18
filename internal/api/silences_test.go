package api

import (
	"strings"
	"testing"
	"time"
)

func TestSilencesAPI(t *testing.T) {
	e := newEnv(t)
	expect(t, e.do("GET", "/api/silences", nil), 401)
	e.setup()
	_, jobID := e.agentJob()
	var hosts []hostDTO
	e.do("GET", "/api/hosts", nil).json(t, &hosts)
	hostID := hosts[0].ID

	future := time.Now().Add(2 * time.Hour).UTC()
	for _, bad := range []map[string]any{
		{"scope": "all"},
		{"scope": "galaxy", "duration_minutes": 60},
		{"scope": "host", "duration_minutes": 60},
		{"scope": "host", "host_id": 999, "duration_minutes": 60},
		{"scope": "job", "job_id": 999, "duration_minutes": 60},
		{"scope": "all", "duration_minutes": 0},
		{"scope": "all", "duration_minutes": 60, "ends_at": future},
		{"scope": "all", "ends_at": time.Now().Add(-time.Hour)},
		{"scope": "all", "ends_at": time.Now().AddDate(2, 0, 0)},
		{"scope": "all", "weekly": map[string]any{"days": []int{}, "start": "22:00", "duration_minutes": 60}},
		{"scope": "all", "weekly": map[string]any{"days": []int{7}, "start": "22:00", "duration_minutes": 60}},
		{"scope": "all", "weekly": map[string]any{"days": []int{1}, "start": "24:00", "duration_minutes": 60}},
		{"scope": "all", "weekly": map[string]any{"days": []int{1}, "start": "22:00", "duration_minutes": 20000}},
		{"scope": "all", "weekly": map[string]any{"days": []int{1}, "start": "22:00", "duration_minutes": 60, "timezone": "Nowhere/Land"}},
		{"scope": "all", "duration_minutes": 60, "reason": strings.Repeat("x", 201)},
	} {
		expect(t, e.do("POST", "/api/silences", bad), 400)
	}
	r := e.do("POST", "/api/silences", map[string]any{"scope": "host", "host_id": hostID, "duration_minutes": 60, "reason": "kernel upgrade"})
	expect(t, r, 201)
	var si silenceDTO
	r.json(t, &si)
	if si.Scope != "host" || si.Hostname != "web-1" || !si.Active || si.EndsAt == nil || si.Weekly != nil || si.Reason != "kernel upgrade" {
		t.Fatalf("silence = %+v", si)
	}
	r = e.do("POST", "/api/silences", map[string]any{"scope": "job", "job_id": jobID, "weekly": map[string]any{"days": []int{0, 6}, "start": "03:30", "duration_minutes": 90, "timezone": "Europe/Paris"}})
	expect(t, r, 201)
	r.json(t, &si)
	if si.Scope != "job" || si.JobLabel != "backup" || si.Weekly == nil || si.Weekly.Start != "03:30" || len(si.Weekly.Days) != 2 || si.WindowStart == nil {
		t.Fatalf("weekly = %+v %+v", si, si.Weekly)
	}
	r = e.do("POST", "/api/silences", map[string]any{"scope": "all", "starts_at": future, "duration_minutes": 30})
	expect(t, r, 201)
	r.json(t, &si)
	if si.Active || !si.StartsAt.Equal(future.Truncate(time.Second)) {
		t.Fatalf("scheduled = %+v", si)
	}
	var list []silenceDTO
	e.do("GET", "/api/silences", nil).json(t, &list)
	if len(list) != 3 {
		t.Fatalf("list = %+v", list)
	}
	expect(t, e.do("DELETE", "/api/silences/"+itoa(si.ID), nil), 204)
	expect(t, e.do("DELETE", "/api/silences/"+itoa(si.ID), nil), 404)
	// Deleting the host deletes its silences.
	expect(t, e.do("DELETE", "/api/hosts/"+itoa(hostID), nil), 204)
	e.do("GET", "/api/silences", nil).json(t, &list)
	if len(list) != 0 {
		t.Fatalf("silences of a deleted host = %+v", list)
	}
}
