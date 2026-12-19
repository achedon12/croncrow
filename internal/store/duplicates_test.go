package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// dupHost registers a host in zone with jobs.
func dupHost(t *testing.T, s *Store, name, zone string, jobs ...protocol.Job) int64 {
	t.Helper()
	hash := "tok-" + name
	if _, err := s.CreateEnrollmentToken(ctx, name, hash, "ccen_"+name, nil, 0, 0); err != nil {
		t.Fatal(err)
	}
	h, err := s.RegisterHost(ctx, hash, protocol.HostInfo{Hostname: name, Timezone: zone}, "key-"+name, 60, "10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	for i := range jobs {
		if jobs[i].Key == "" {
			jobs[i].Key = fmt.Sprintf("k%d", i)
		}
		if jobs[i].Type == "" {
			jobs[i].Type = protocol.JobCron
		}
	}
	if err := s.SyncInventory(ctx, h.ID, jobs); err != nil {
		t.Fatal(err)
	}
	return h.ID
}

func dupJob(schedule, command string) protocol.Job {
	return protocol.Job{Type: protocol.JobCron, Source: "/etc/crontab", User: "root", Schedule: schedule, Command: command}
}

func TestDuplicateGroups(t *testing.T) {
	s := newStore(t)
	dupHost(t, s, "web-1", "UTC",
		dupJob("0 3 * * *", "/usr/local/bin/backup.sh  --full"),
		dupJob("@daily", "certbot renew"),
		dupJob("*/5 * * * *", "/opt/sync"),
		dupJob("0 4 * * *", "only-here"),
		protocol.Job{Type: protocol.JobTimer, Key: "t", Unit: "logrotate.timer", Service: "logrotate.service", Schedule: "daily"})
	dupHost(t, s, "web-2", "Etc/UTC",
		dupJob("0 3 * * *", "/usr/local/bin/backup.sh --full"),
		dupJob("0 0 * * *", "certbot   renew"),
		dupJob("*/5 * * * *", "/opt/sync"),
		protocol.Job{Type: protocol.JobTimer, Key: "t", Unit: "logrotate.timer", Service: "logrotate.service", Schedule: "daily"})
	// The same lines in another time zone run at other times.
	dupHost(t, s, "paris-1", "Europe/Paris", dupJob("0 3 * * *", "/usr/local/bin/backup.sh --full"))
	// Twice on one host only: not a duplicate across hosts.
	dupHost(t, s, "solo", "UTC", dupJob("0 1 * * *", "twice"), dupJob("1 1 * * *", "twice"), dupJob("0 1 * * *", "twice"))

	groups, err := s.DuplicateGroups(ctx, AllTeams(), false)
	if err != nil {
		t.Fatal(err)
	}
	byCmd := map[string]DuplicateGroup{}
	for _, g := range groups {
		byCmd[g.Command] = g
	}
	for _, cmd := range []string{"/usr/local/bin/backup.sh --full", "certbot renew", "/opt/sync", "unit:logrotate.service"} {
		g, ok := byCmd[cmd]
		if !ok {
			t.Errorf("no group for %q: %+v", cmd, groups)
			continue
		}
		if g.Hosts != 2 || len(g.Jobs) != 2 || g.Timezone != "UTC" || !ValidFingerprint(g.Fingerprint) {
			t.Errorf("%q: %+v", cmd, g)
		}
	}
	if len(groups) != 4 {
		t.Errorf("groups = %d: %+v", len(groups), groups)
	}
	if _, ok := byCmd["twice"]; ok {
		t.Error("a job twice on one host is a duplicate across hosts")
	}

	// A removed job leaves its group.
	web2 := byCmd["/opt/sync"].Jobs[1].HostID
	if err := s.SyncInventory(ctx, web2, []protocol.Job{
		{Key: "k0", Type: protocol.JobCron, Source: "/etc/crontab", User: "root", Schedule: "0 3 * * *", Command: "/usr/local/bin/backup.sh --full"},
	}); err != nil {
		t.Fatal(err)
	}
	groups, _ = s.DuplicateGroups(ctx, AllTeams(), false)
	if len(groups) != 1 || groups[0].Command != "/usr/local/bin/backup.sh --full" {
		t.Errorf("after removal: %+v", groups)
	}

	// Scoped: a team that sees only one of the hosts sees no group.
	team, err := s.CreateTeam(ctx, "Other")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetHostTeam(ctx, web2, team.ID); err != nil {
		t.Fatal(err)
	}
	if groups, _ := s.DuplicateGroups(ctx, OnlyTeams(team.ID), true); len(groups) != 0 {
		t.Errorf("team scope: %+v", groups)
	}
	if groups, _ := s.DuplicateGroups(ctx, OnlyTeams(DefaultTeamID), true); len(groups) != 0 {
		t.Errorf("default team scope: %+v", groups)
	}
	if groups, _ := s.DuplicateGroups(ctx, OnlyTeams(DefaultTeamID, team.ID), true); len(groups) != 1 {
		t.Errorf("both teams: %+v", groups)
	}
}

func TestDuplicateIntended(t *testing.T) {
	s := newStore(t)
	dupHost(t, s, "a", "UTC", dupJob("0 3 * * *", "backup"))
	dupHost(t, s, "b", "UTC", dupJob("0 3 * * *", "backup"))
	groups, err := s.DuplicateGroups(ctx, AllTeams(), false)
	if err != nil || len(groups) != 1 {
		t.Fatalf("groups = %+v %v", groups, err)
	}
	g := groups[0]
	now := time.Unix(1_800_000_000, 0).UTC()
	if err := s.MarkDuplicateIntended(ctx, g.Fingerprint, g.Jobs, "one per site", "admin@example.com", now); err != nil {
		t.Fatal(err)
	}
	if groups, _ := s.DuplicateGroups(ctx, AllTeams(), false); len(groups) != 0 {
		t.Errorf("intended group still listed: %+v", groups)
	}
	got, err := s.DuplicateGroup(ctx, AllTeams(), g.Fingerprint)
	if err != nil || got.Intended == nil || got.Intended.Note != "one per site" || got.Intended.Actor != "admin@example.com" || !got.Intended.At.Equal(now) {
		t.Fatalf("group = %+v %v", got, err)
	}
	// A new host joins: the group shows again.
	dupHost(t, s, "c", "UTC", dupJob("0 3 * * *", "backup"))
	groups, _ = s.DuplicateGroups(ctx, AllTeams(), false)
	if len(groups) != 1 || groups[0].Hosts != 3 || groups[0].Intended != nil {
		t.Fatalf("after a new host: %+v", groups)
	}
	if err := s.MarkDuplicateIntended(ctx, g.Fingerprint, groups[0].Jobs, "three sites", "x", now); err != nil {
		t.Fatal(err)
	}
	if err := s.UnmarkDuplicateIntended(ctx, g.Fingerprint, groups[0].Jobs[:1]); err != nil {
		t.Fatal(err)
	}
	if groups, _ := s.DuplicateGroups(ctx, AllTeams(), false); len(groups) != 1 {
		t.Errorf("after unmarking a job: %+v", groups)
	}
	if err := s.UnmarkDuplicateIntended(ctx, g.Fingerprint, groups[0].Jobs); err != nil {
		t.Fatal(err)
	}
	if err := s.UnmarkDuplicateIntended(ctx, g.Fingerprint, groups[0].Jobs); err != ErrNotFound {
		t.Errorf("unmark twice: %v", err)
	}
	if _, err := s.DuplicateGroup(ctx, AllTeams(), "0123456789abcdef"); err != ErrNotFound {
		t.Errorf("unknown fingerprint: %v", err)
	}
}

func TestValidFingerprint(t *testing.T) {
	for s, want := range map[string]bool{"0123456789abcdef": true, "0123456789ABCDEF": false, "0123": false, "0123456789abcdeg": false} {
		if ValidFingerprint(s) != want {
			t.Errorf("%q: %v", s, !want)
		}
	}
}
