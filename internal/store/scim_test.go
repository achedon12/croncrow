package store

import (
	"errors"
	"testing"
	"time"
)

func TestSCIMTokens(t *testing.T) {
	s := newStore(t)
	owner, _ := s.CreateFirstUser(ctx, "admin@example.com", "h")
	for i := 0; i < MaxSCIMTokens; i++ {
		if _, err := s.CreateSCIMToken(ctx, "idp", "ccscim_abcd", "hash"+string(rune('a'+i)), owner.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateSCIMToken(ctx, "idp", "ccscim_abcd", "hash-more", owner.ID); !errors.Is(err, ErrTooMany) {
		t.Fatalf("past the limit: %v", err)
	}
	tok, err := s.SCIMTokenByHash(ctx, "hasha", time.Now())
	if err != nil || tok.CreatedBy != "admin@example.com" {
		t.Fatalf("by hash = %+v %v", tok, err)
	}
	if again, _ := s.SCIMTokenByHash(ctx, "hasha", time.Now()); again.LastUsedAt == nil {
		t.Fatal("use not recorded")
	}
	if _, err := s.SCIMTokenByHash(ctx, "nope", time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if err := s.DeleteSCIMToken(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.CountSCIMTokens(ctx); n != MaxSCIMTokens-1 {
		t.Fatalf("count = %d", n)
	}
}

// TestSCIMMembershipsAndRoles: the groups give SCIM memberships next to
// the manual and LDAP ones, which they never touch, and a role only with
// an admin group.
func TestSCIMMembershipsAndRoles(t *testing.T) {
	s := newStore(t)
	owner, _ := s.CreateFirstUser(ctx, "admin@example.com", "h")
	ops, _ := s.CreateTeam(ctx, "Ops")
	db, _ := s.CreateTeam(ctx, "DB")
	jane, created, err := s.CreateSCIMUser(ctx, SCIMUserInput{UserName: "jane", Email: "jane@example.com", ExternalID: "x-1"}, 200)
	if err != nil || !created || jane.PasswordHash != "" {
		t.Fatalf("created = %+v %v %v", jane, created, err)
	}
	if _, _, err := s.CreateSCIMUser(ctx, SCIMUserInput{UserName: "JANE", Email: "other@example.com"}, 200); !errors.Is(err, ErrSCIMTaken) {
		t.Fatalf("same userName: %v", err)
	}
	if _, _, err := s.CreateSCIMUser(ctx, SCIMUserInput{UserName: "j2", Email: "j2@example.com", ExternalID: "x-1"}, 200); !errors.Is(err, ErrSCIMTaken) {
		t.Fatalf("same externalId: %v", err)
	}
	if _, _, err := s.CreateSCIMUser(ctx, SCIMUserInput{UserName: "j3", Email: "J3@example.com"}, 2); !errors.Is(err, ErrTooMany) {
		t.Fatalf("past maxUsers: %v", err)
	}
	// The owner is linked, not created.
	if u, created, err := s.CreateSCIMUser(ctx, SCIMUserInput{UserName: "root", Email: "ADMIN@example.com"}, 200); err != nil || created || u.ID != owner.ID {
		t.Fatalf("linked = %+v %v %v", u, created, err)
	}
	// An admin's and the directory's memberships stay as they are.
	if err := s.SetTeamMember(ctx, DefaultTeamID, jane.ID, TeamViewer); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO team_members (team_id, user_id, role, created_at, source) VALUES (?, ?, 'viewer', 0, 'ldap')`, db.ID, jane.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSCIMMappings(ctx, []SCIMMapping{{Group: "ops", TeamID: ops.ID, Role: TeamEditor}, {Group: "dbas", TeamID: db.ID, Role: TeamAdmin},
		{Group: "Default", TeamID: DefaultTeamID, Role: TeamAdmin}}, nil, ""); err != nil {
		t.Fatal(err)
	}
	g := &SCIMGroup{DisplayName: "OPS", Members: []int64{jane.ID, owner.ID}}
	ch, err := s.SaveSCIMGroup(ctx, g, "")
	if err != nil || len(ch[jane.ID].Added) != 1 {
		t.Fatalf("group = %+v %v", ch, err)
	}
	for _, name := range []string{"dbas", "Default"} {
		if _, err := s.SaveSCIMGroup(ctx, &SCIMGroup{DisplayName: name, Members: []int64{jane.ID}}, ""); err != nil {
			t.Fatal(err)
		}
	}
	roles, _ := s.UserTeamRoles(ctx, jane.ID)
	if roles[ops.ID] != TeamEditor || roles[db.ID] != TeamViewer || roles[DefaultTeamID] != TeamViewer {
		t.Fatalf("roles = %v", roles)
	}
	if u, _ := s.UserByID(ctx, jane.ID); u.IsAdmin() {
		t.Fatal("admin without an admin group")
	}
	// The admin group decides the role; the owner stays an admin.
	if _, err := s.SaveSCIMGroup(ctx, &SCIMGroup{DisplayName: "Admins", ExternalID: "grp-9", Members: []int64{jane.ID}}, "grp-9"); err != nil {
		t.Fatal(err)
	}
	for id, admin := range map[int64]bool{jane.ID: true, owner.ID: true} {
		if u, _ := s.UserByID(ctx, id); u.IsAdmin() != admin {
			t.Fatalf("%d admin = %v", id, u.IsAdmin())
		}
	}
	// Leaving the group removes the SCIM membership only.
	g.Members = []int64{owner.ID}
	if _, err := s.SaveSCIMGroup(ctx, g, "grp-9"); err != nil {
		t.Fatal(err)
	}
	roles, _ = s.UserTeamRoles(ctx, jane.ID)
	if _, ok := roles[ops.ID]; ok || roles[db.ID] != TeamViewer || roles[DefaultTeamID] != TeamViewer {
		t.Fatalf("roles after leaving = %v", roles)
	}
	if _, err := s.SaveSCIMGroup(ctx, &SCIMGroup{DisplayName: "x", Members: []int64{999}}, ""); !errors.Is(err, ErrSCIMUnknownMember) {
		t.Fatalf("unknown member: %v", err)
	}
	if _, err := s.SaveSCIMGroup(ctx, &SCIMGroup{DisplayName: "ops"}, ""); !errors.Is(err, ErrSCIMTaken) {
		t.Fatalf("same name: %v", err)
	}
	// Unlinked: out of its groups, without its SCIM memberships, disabled.
	if err := s.UnlinkSCIMUser(ctx, jane.ID); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.UserByID(ctx, jane.ID); !u.Disabled() || u.DisabledBy != DisabledBySCIM {
		t.Fatalf("unlinked = %+v", u)
	}
	if _, err := s.SCIMUserByID(ctx, jane.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("still provisioned: %v", err)
	}
	members, _ := s.TeamMembers(ctx, db.ID)
	if len(members) != 1 || members[0].Source != SourceLDAP {
		t.Fatalf("LDAP membership = %+v", members)
	}
}

// TestDisabledAccounts: a disabled account has no session, no API token,
// no push device and no personal email.
func TestDisabledAccounts(t *testing.T) {
	s := newStore(t)
	if _, err := s.CreateFirstUser(ctx, "admin@example.com", "h"); err != nil {
		t.Fatal(err)
	}
	u, _ := s.CreateUser(ctx, "m@example.com", "h", RoleAdmin)
	if err := s.CreateSession(ctx, "sess", u.ID, "csrf", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAPIToken(ctx, "ci", "ccro_abcd", "tok", nil, u.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SavePushSubscription(ctx, &PushSubscription{UserID: u.ID, Endpoint: "https://push.example.com/1", P256dh: "k", Auth: "a"}, 10, 100); err != nil {
		t.Fatal(err)
	}
	if err := s.SetNotifyPrefs(ctx, NotifyPrefs{UserID: u.ID, Email: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.DisableUser(ctx, u.ID, DisabledByAdmin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionByHash(ctx, "sess"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session: %v", err)
	}
	if _, err := s.APITokenByHash(ctx, "tok", time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("API token: %v", err)
	}
	if subs, _ := s.PushTargets(ctx, nil); len(subs) != 0 {
		t.Fatalf("push = %+v", subs)
	}
	if prefs, _ := s.AllNotifyPrefs(ctx); len(prefs) != 0 {
		t.Fatalf("prefs = %+v", prefs)
	}
	// An admin's lock over one SCIM set becomes the admin's.
	if _, err := s.EnableUser(ctx, u.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DisableUser(ctx, u.ID, DisabledBySCIM); err != nil {
		t.Fatal(err)
	}
	if err := s.DisableUser(ctx, u.ID, DisabledByAdmin); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.UserByID(ctx, u.ID); again.DisabledBy != DisabledByAdmin {
		t.Fatalf("disabled by %q", again.DisabledBy)
	}
	// SCIM disabling again leaves it the admin's.
	if err := s.DisableUser(ctx, u.ID, DisabledBySCIM); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.UserByID(ctx, u.ID); again.DisabledBy != DisabledByAdmin {
		t.Fatalf("disabled by %q", again.DisabledBy)
	}
	// SCIM does not enable what an admin disabled; an admin does.
	if on, err := s.EnableUser(ctx, u.ID, DisabledBySCIM); err != nil || on {
		t.Fatalf("enabled by SCIM: %v %v", on, err)
	}
	if on, err := s.EnableUser(ctx, u.ID, ""); err != nil || !on {
		t.Fatalf("enabled: %v %v", on, err)
	}
	if _, err := s.APITokenByHash(ctx, "tok", time.Now()); err != nil {
		t.Fatalf("API token after enabling: %v", err)
	}
	if subs, _ := s.PushTargets(ctx, []int64{u.ID}); len(subs) != 1 {
		t.Fatalf("push after enabling = %+v", subs)
	}
}
