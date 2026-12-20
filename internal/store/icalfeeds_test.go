package store

import (
	"errors"
	"testing"
	"time"
)

// TestICalFeeds covers an account's feeds: created with their filters,
// found by their hash only, at most MaxICalFeeds, revoked by their owner
// only, and gone with the account.
func TestICalFeeds(t *testing.T) {
	s := newStore(t)
	alice, err := s.CreateUser(ctx, "alice@example.com", "h", RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := s.CreateUser(ctx, "bob@example.com", "h", RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	team := DefaultTeamID
	f, err := s.CreateICalFeed(ctx, ICalFeed{UserID: alice.ID, Name: "On call", Prefix: "ccal_abcd", TeamID: &team, Tag: "db", Runs: true, Holidays: true}, "hash-1")
	if err != nil {
		t.Fatal(err)
	}
	if f.ID == 0 || f.Days != ICalDefaultDays || f.LastFetchedAt != nil || f.Freezes {
		t.Fatalf("created %+v", f)
	}
	if _, err := s.ICalFeedByHash(ctx, "hash-2", time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown hash: %v", err)
	}
	now := time.Now()
	got, err := s.ICalFeedByHash(ctx, "hash-1", now)
	if err != nil || got.ID != f.ID || got.UserID != alice.ID || got.Name != "On call" || got.TeamID == nil || *got.TeamID != team ||
		got.HostID != nil || got.Tag != "db" || !got.Runs || !got.Holidays || got.Freezes || got.LastFetchedAt == nil {
		t.Fatalf("by hash %+v %v", got, err)
	}
	list, err := s.ICalFeeds(ctx, alice.ID)
	if err != nil || len(list) != 1 || list[0].LastFetchedAt == nil || list[0].LastFetchedAt.Unix() != now.Unix() {
		t.Fatalf("alice's feeds %+v %v", list, err)
	}
	if list, _ := s.ICalFeeds(ctx, bob.ID); len(list) != 0 {
		t.Fatalf("bob's feeds %+v", list)
	}

	// At most MaxICalFeeds per account; another account has its own.
	for i := 1; i < MaxICalFeeds; i++ {
		if _, err := s.CreateICalFeed(ctx, ICalFeed{UserID: alice.ID, Name: "x", Prefix: "ccal_x", Runs: true, Days: 7}, "hash-a"+itoa64(int64(i))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateICalFeed(ctx, ICalFeed{UserID: alice.ID, Name: "x", Prefix: "ccal_x", Runs: true}, "hash-over"); !errors.Is(err, ErrTooManyICalFeeds) {
		t.Fatalf("over the limit: %v", err)
	}
	if _, err := s.CreateICalFeed(ctx, ICalFeed{UserID: bob.ID, Name: "x", Prefix: "ccal_x", Runs: true}, "hash-b"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateICalFeed(ctx, ICalFeed{UserID: bob.ID, Name: "x", Prefix: "ccal_x", Runs: true, Days: ICalMaxDays + 1}, "hash-c"); err == nil {
		t.Fatal("a horizon past ICalMaxDays was stored")
	}

	// Only its owner revokes a feed.
	if _, err := s.DeleteICalFeed(ctx, bob.ID, f.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob revoked alice's feed: %v", err)
	}
	if d, err := s.DeleteICalFeed(ctx, alice.ID, f.ID); err != nil || d.Name != "On call" {
		t.Fatalf("revoke %+v %v", d, err)
	}
	if _, err := s.ICalFeedByHash(ctx, "hash-1", time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked feed: %v", err)
	}

	// The feeds go with their account.
	if err := s.DeleteUser(ctx, alice.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ICalFeedByHash(ctx, "hash-a1", time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("feed of a deleted account: %v", err)
	}
	if list, _ := s.ICalFeeds(ctx, bob.ID); len(list) != 1 {
		t.Fatalf("bob's feeds after alice left: %+v", list)
	}
}
