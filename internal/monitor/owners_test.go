package monitor

import (
	"testing"

	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// TestAlertsFollowTeamsAndOwners checks who an alert of a job of the
// default team reaches: never an account of another team, the job's owner
// whatever its tag filter, and the team's admins when no owner can be
// reached.
func TestAlertsFollowTeamsAndOwners(t *testing.T) {
	e := setup(t)
	e.m.Sender.SMTP = notify.SMTPConfig{Host: "smtp.example.com", Port: 25, From: "croncrow@example.com"}
	other, err := e.s.CreateTeam(ctx, "Data")
	if err != nil {
		t.Fatal(err)
	}
	member := func(email string, team int64, role string, prefs bool, tags ...string) int64 {
		u, err := e.s.CreateUser(ctx, email, "h", store.RoleMember)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.s.SetMemberships(ctx, u.ID, []store.TeamRole{{TeamID: team, Role: role}}); err != nil {
			t.Fatal(err)
		}
		if prefs {
			if err := e.s.SetNotifyPrefs(ctx, store.NotifyPrefs{UserID: u.ID, Email: true, Severities: store.Severities, Tags: tags}); err != nil {
				t.Fatal(err)
			}
		}
		return u.ID
	}
	owner := member("owner@example.com", store.DefaultTeamID, store.TeamEditor, true, "db")
	member("viewer@example.com", store.DefaultTeamID, store.TeamViewer, true)
	outsider := member("outsider@example.com", other.ID, store.TeamAdmin, true)
	member("lead@example.com", store.DefaultTeamID, store.TeamAdmin, true, "nothing-matches")
	e.exec(t, `UPDATE notification_prefs SET email_verified = (SELECT lower(email) FROM users WHERE users.id = user_id)`)

	if err := e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "b", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/usr/local/bin/backup.sh"}}); err != nil {
		t.Fatal(err)
	}
	j := e.job(t, "b")
	route := func() map[string]bool {
		aud := e.m.audienceOf(ctx, &store.Alert{HostID: &e.host.ID, JobID: &j.ID})
		msg := notify.Message{Type: store.AlertFailure}
		chs, _ := e.m.personalFor(ctx, &msg, []string{"web"}, aud)
		got := map[string]bool{}
		for _, c := range chs {
			got[c.Config["to"]] = true
		}
		if msg.OnlyUsers == nil || msg.OnlyUsers[outsider] || !msg.OnlyUsers[owner] {
			t.Errorf("web push not limited to the team: %v", msg.OnlyUsers)
		}
		return got
	}

	// No owner: the team's members by their own filters, never the
	// outsider.
	to := route()
	if !to["viewer@example.com"] || to["owner@example.com"] || to["outsider@example.com"] || to["lead@example.com"] {
		t.Fatalf("no owner: %v", to)
	}
	// The owner gets it whatever its tag filter.
	if err := e.s.SetJobOwner(ctx, j.ID, store.Owner{UserID: &owner}); err != nil {
		t.Fatal(err)
	}
	if to = route(); !to["owner@example.com"] || to["outsider@example.com"] || to["lead@example.com"] {
		t.Fatalf("owner: %v", to)
	}
	// An owner nobody can reach: the team's admins take over.
	e.exec(t, `UPDATE notification_prefs SET email = 0 WHERE user_id = ?`, owner)
	if to = route(); !to["lead@example.com"] || to["outsider@example.com"] {
		t.Fatalf("fallback: %v", to)
	}
	// A team owning the job through a tag: its members, and only those
	// who see the job's team.
	if err := e.s.SetJobOwner(ctx, j.ID, store.Owner{}); err != nil {
		t.Fatal(err)
	}
	if err := e.s.SetTagOwner(ctx, "db", store.Owner{TeamID: &other.ID}); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `INSERT INTO job_tags (job_id, tag) VALUES (?, 'db')`, j.ID)
	if to = route(); to["outsider@example.com"] {
		t.Fatalf("an owner team that does not see the job was mailed: %v", to)
	}
}
