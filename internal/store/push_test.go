package store

import (
	"errors"
	"testing"
)

func TestPushSubscriptions(t *testing.T) {
	s := newStore(t)
	admin, err := s.CreateFirstUser(ctx, "admin@example.com", "h")
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := s.CreateUser(ctx, "viewer@example.com", "h", RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	save := func(user int64, endpoint, label string, perUser, total int) (*PushSubscription, error) {
		p := &PushSubscription{UserID: user, Endpoint: endpoint, P256dh: "k-" + label, Auth: "a-" + label, Label: label}
		return p, s.SavePushSubscription(ctx, p, perUser, total)
	}
	phone, err := save(admin.ID, "https://push.example.com/1", "phone", 2, 3)
	if err != nil || phone.ID == 0 || phone.CreatedAt.IsZero() {
		t.Fatalf("phone = %+v %v", phone, err)
	}
	if _, err := save(admin.ID, "https://push.example.com/2", "laptop", 2, 3); err != nil {
		t.Fatal(err)
	}
	// The account's limit, then the server's.
	if _, err := save(admin.ID, "https://push.example.com/3", "tablet", 2, 3); !errors.Is(err, ErrPushLimit) {
		t.Fatalf("per user limit: %v", err)
	}
	if _, err := save(viewer.ID, "https://push.example.com/3", "desk", 2, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := save(viewer.ID, "https://push.example.com/4", "other", 2, 3); !errors.Is(err, ErrPushLimit) {
		t.Fatalf("total limit: %v", err)
	}
	// The same endpoint again updates it, within the limits.
	again, err := save(admin.ID, "https://push.example.com/1", "phone 2", 2, 3)
	if err != nil || again.ID != phone.ID {
		t.Fatalf("again = %+v %v", again, err)
	}
	mine, err := s.PushSubscriptions(ctx, admin.ID)
	if err != nil || len(mine) != 2 || mine[0].Label != "phone 2" || mine[0].P256dh != "k-phone 2" || mine[0].UserEmail != "admin@example.com" {
		t.Fatalf("mine = %+v %v", mine, err)
	}
	// A browser subscribed by another account moves to it, if it has room.
	if _, err := save(viewer.ID, "https://push.example.com/1", "shared", 2, 3); err != nil {
		t.Fatal(err)
	}
	if mine, _ := s.PushSubscriptions(ctx, viewer.ID); len(mine) != 2 {
		t.Fatalf("viewer = %+v", mine)
	}
	if _, err := save(viewer.ID, "https://push.example.com/2", "full", 2, 3); !errors.Is(err, ErrPushLimit) {
		t.Fatalf("move beyond the limit: %v", err)
	}

	if err := s.PushDelivered(ctx, phone.ID, false); err != nil {
		t.Fatal(err)
	}
	_ = s.PushDelivered(ctx, phone.ID, false)
	targets, err := s.PushTargets(ctx, []int64{viewer.ID})
	if err != nil || len(targets) != 2 || targets[0].Failures != 2 || targets[0].LastSuccessAt != nil {
		t.Fatalf("targets = %+v %v", targets, err)
	}
	_ = s.PushDelivered(ctx, phone.ID, true)
	if all, _ := s.PushTargets(ctx, nil); len(all) != 3 || all[0].Failures != 0 || all[0].LastSuccessAt == nil {
		t.Fatalf("all = %+v", all)
	}

	// Only its owner (or anyone, with 0) removes a subscription.
	if err := s.DeletePushSubscription(ctx, phone.ID, admin.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete someone else's: %v", err)
	}
	if err := s.DeletePushSubscription(ctx, phone.ID, viewer.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePushSubscription(ctx, mine[1].ID, 0); err != nil {
		t.Fatal(err)
	}
	// Removing an account removes its devices.
	if err := s.DeleteUser(ctx, viewer.ID); err != nil {
		t.Fatal(err)
	}
	if all, _ := s.PushSubscriptions(ctx, 0); len(all) != 0 {
		t.Fatalf("left = %+v", all)
	}

	if v, err := s.InitSetting(ctx, "k", "first"); err != nil || v != "first" {
		t.Fatalf("init = %q %v", v, err)
	}
	if v, _ := s.InitSetting(ctx, "k", "second"); v != "first" {
		t.Fatalf("init again = %q", v)
	}
}
