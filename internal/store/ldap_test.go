package store

import (
	"errors"
	"testing"
)

func TestLDAPLink(t *testing.T) {
	s := newStore(t)
	a, err := s.CreateFirstUser(ctx, "a@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateUser(ctx, "b@example.com", "hash", RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserByLDAP(ctx, "uuid-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unlinked entry found: %v", err)
	}
	if err := s.LinkUserLDAP(ctx, a.ID, "uuid-a", "uid=a,dc=example,dc=com", "Ann"); err != nil {
		t.Fatal(err)
	}
	if u, err := s.UserByLDAP(ctx, "uuid-a"); err != nil || u.ID != a.ID {
		t.Fatalf("linked = %+v %v", u, err)
	}
	if err := s.LinkUserLDAP(ctx, b.ID, "uuid-a", "uid=a,dc=example,dc=com", ""); !errors.Is(err, ErrIdentityTaken) {
		t.Fatalf("second link of the same entry: %v", err)
	}
	if l, err := s.UserLDAP(ctx, a.ID); err != nil || !l.Linked() || l.DN != "uid=a,dc=example,dc=com" || l.Name != "Ann" {
		t.Fatalf("state = %+v %v", l, err)
	}
	// An admin allows the link for b's email.
	if err := s.AllowUserLDAPLink(ctx, b.ID, "B@example.com"); err != nil {
		t.Fatal(err)
	}
	l, _ := s.UserLDAP(ctx, b.ID)
	if !l.LinkableBy(b.Email, "b@EXAMPLE.com") || l.LinkableBy(b.Email, "c@example.com") || l.LinkableBy("other@example.com", "b@example.com") {
		t.Fatalf("linkable = %+v", l)
	}
	links, err := s.LDAPLinks(ctx)
	if err != nil || len(links) != 2 || links[b.ID].LinkEmail != "b@example.com" {
		t.Fatalf("links = %+v %v", links, err)
	}
	if err := s.LinkUserLDAP(ctx, b.ID, "uuid-b", "uid=b,dc=example,dc=com", ""); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.UserLDAP(ctx, b.ID); l.LinkEmail != "" || l.LinkableBy(b.Email, b.Email) {
		t.Fatalf("link email not used up: %+v", l)
	}
	if err := s.AllowUserLDAPLink(ctx, b.ID, ""); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.UserLDAP(ctx, b.ID); l.Linked() || l.LinkEmail != "" || l.DN != "" {
		t.Fatalf("unlinked = %+v", l)
	}
	if err := s.AllowUserLDAPLink(ctx, 999, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown account: %v", err)
	}
}

func TestLDAPAccess(t *testing.T) {
	s := newStore(t)
	if _, err := s.CreateFirstUser(ctx, "owner@example.com", "hash"); err != nil {
		t.Fatal(err)
	}
	ops, _ := s.CreateTeam(ctx, "ops")
	web, _ := s.CreateTeam(ctx, "web")
	db, _ := s.CreateTeam(ctx, "db")
	u, ch, err := s.CreateLDAPUser(ctx, "jane@example.com", LDAPLink{ID: "uuid-j", DN: "uid=jane,dc=x"},
		LDAPAccess{ManageTeams: true, Teams: map[int64]string{ops.ID: TeamEditor, web.ID: TeamViewer, 999: TeamAdmin}})
	if err != nil || u.Role != RoleMember || u.PasswordHash != "" || len(ch.Added) != 2 {
		t.Fatalf("created = %+v %+v %v", u, ch, err)
	}
	roles, _ := s.UserTeamRoles(ctx, u.ID)
	// No default team: the groups give the teams.
	if len(roles) != 2 || roles[ops.ID] != TeamEditor || roles[web.ID] != TeamViewer {
		t.Fatalf("teams = %v", roles)
	}
	if _, _, err := s.CreateLDAPUser(ctx, "JANE@example.com", LDAPLink{ID: "uuid-x"}, LDAPAccess{}); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("same email: %v", err)
	}
	if _, _, err := s.CreateLDAPUser(ctx, "other@example.com", LDAPLink{ID: "uuid-j"}, LDAPAccess{}); !errors.Is(err, ErrIdentityTaken) {
		t.Fatalf("same entry: %v", err)
	}
	// An admin adds db by hand.
	if err := s.SetTeamMember(ctx, db.ID, u.ID, TeamAdmin); err != nil {
		t.Fatal(err)
	}
	// The groups change: web gone, ops admin, db given as viewer.
	ch, err = s.SyncLDAPAccess(ctx, u.ID, LDAPAccess{Role: RoleAdmin, ManageTeams: true, Teams: map[int64]string{ops.ID: TeamAdmin, db.ID: TeamViewer}})
	if err != nil || ch.Role != RoleAdmin || len(ch.Removed) != 1 || ch.Removed[0].TeamID != web.ID || len(ch.Changed) != 1 || len(ch.Added) != 0 {
		t.Fatalf("sync = %+v %v", ch, err)
	}
	roles, _ = s.UserTeamRoles(ctx, u.ID)
	// The admin's membership of db is left as it is.
	if len(roles) != 2 || roles[ops.ID] != TeamAdmin || roles[db.ID] != TeamAdmin {
		t.Fatalf("teams after = %v", roles)
	}
	// Setting the account's teams by hand keeps what is unchanged the
	// directory's.
	if err := s.SetMemberships(ctx, u.ID, []TeamRole{{TeamID: ops.ID, Role: TeamAdmin}, {TeamID: db.ID, Role: TeamAdmin}}); err != nil {
		t.Fatal(err)
	}
	ch, err = s.SyncLDAPAccess(ctx, u.ID, LDAPAccess{Role: RoleMember, ManageTeams: true, Teams: map[int64]string{}})
	if err != nil || ch.Role != RoleMember || len(ch.Removed) != 1 || ch.Removed[0].TeamID != ops.ID {
		t.Fatalf("all groups gone = %+v %v", ch, err)
	}
	roles, _ = s.UserTeamRoles(ctx, u.ID)
	if len(roles) != 1 || roles[db.ID] != TeamAdmin {
		t.Fatalf("teams at the end = %v", roles)
	}
	if ch, err := s.SyncLDAPAccess(ctx, u.ID, LDAPAccess{Role: RoleMember, ManageTeams: true}); err != nil || !ch.Empty() {
		t.Fatalf("nothing to change = %+v %v", ch, err)
	}
	// Without team mapping, a member keeps a team.
	if err := s.RemoveTeamMember(ctx, db.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SyncLDAPAccess(ctx, u.ID, LDAPAccess{Role: RoleMember}); err != nil {
		t.Fatal(err)
	}
	if roles, _ = s.UserTeamRoles(ctx, u.ID); roles[DefaultTeamID] != TeamViewer {
		t.Fatalf("default team = %v", roles)
	}
	if _, err := s.SyncLDAPAccess(ctx, 999, LDAPAccess{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown account: %v", err)
	}
}
