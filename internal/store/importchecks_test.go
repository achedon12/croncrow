package store

import (
	"strings"
	"testing"
)

// TestCreatePushChecks creates checks with their tags in one transaction:
// a failure on one of them creates none.
func TestCreatePushChecks(t *testing.T) {
	s := newStore(t)
	jobs, err := s.CreatePushChecks(ctx, []ImportedCheck{
		{PushCheck: PushCheck{Name: "a", PeriodSeconds: 3600, GraceSeconds: 300}, Tags: []string{"db", "prod"}},
		{PushCheck: PushCheck{Name: "b", Schedule: "0 3 * * *", Timezone: "Europe/Paris", GraceSeconds: 60}, Tags: []string{}},
	})
	if err != nil || len(jobs) != 2 {
		t.Fatalf("%+v %v", jobs, err)
	}
	if j := jobs[0]; j.Label() != "a" || *j.PeriodSeconds != 3600 || j.PushUUID == "" || j.TeamID != DefaultTeamID || strings.Join(j.Tags, ",") != "db,prod" {
		t.Errorf("a = %+v", j)
	}
	if j := jobs[1]; j.Label() != "b" || j.PeriodSeconds != nil || j.Schedule != "0 3 * * *" || j.Timezone != "Europe/Paris" || len(j.Tags) != 0 {
		t.Errorf("b = %+v", j)
	}
	// The second one names a team that does not exist.
	_, err = s.CreatePushChecks(ctx, []ImportedCheck{
		{PushCheck: PushCheck{Name: "c", PeriodSeconds: 60, GraceSeconds: 60}, Tags: []string{"x"}},
		{PushCheck: PushCheck{Name: "d", PeriodSeconds: 60, GraceSeconds: 60, TeamID: 999}},
	})
	if err == nil {
		t.Fatal("no error")
	}
	list, err := s.Jobs(ctx, JobFilter{Type: JobPush})
	if err != nil || len(list) != 2 {
		t.Fatalf("after a failure: %d checks, %v", len(list), err)
	}
}
