package store

import (
	"errors"
	"testing"
)

func TestOIDCIdentity(t *testing.T) {
	s := newStore(t)
	a, err := s.CreateFirstUser(ctx, "a@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateUser(ctx, "b@example.com", "", RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserByOIDC(ctx, "https://id.example.com", "sub-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unlinked identity found: %v", err)
	}
	if iss, sub, err := s.UserOIDC(ctx, a.ID); err != nil || iss != "" || sub != "" {
		t.Fatalf("identity of a new account = %q %q %v", iss, sub, err)
	}
	if err := s.LinkUserOIDC(ctx, a.ID, "https://id.example.com", "sub-a"); err != nil {
		t.Fatal(err)
	}
	u, err := s.UserByOIDC(ctx, "https://id.example.com", "sub-a")
	if err != nil || u.ID != a.ID {
		t.Fatalf("linked identity = %+v %v", u, err)
	}
	if iss, sub, err := s.UserOIDC(ctx, a.ID); err != nil || iss != "https://id.example.com" || sub != "sub-a" {
		t.Fatalf("identity = %q %q %v", iss, sub, err)
	}
	// The same subject at another provider is another identity.
	if _, err := s.UserByOIDC(ctx, "https://other.example.com", "sub-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("subject matched across providers: %v", err)
	}
	if err := s.LinkUserOIDC(ctx, b.ID, "https://other.example.com", "sub-a"); err != nil {
		t.Fatal(err)
	}
	// One identity, one account.
	if err := s.LinkUserOIDC(ctx, b.ID, "https://id.example.com", "sub-a"); !errors.Is(err, ErrIdentityTaken) {
		t.Fatalf("identity linked twice: %v", err)
	}
	if err := s.LinkUserOIDC(ctx, 999, "https://id.example.com", "sub-z"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("link of a missing account: %v", err)
	}
	// Removing the account frees the identity.
	if err := s.DeleteUser(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserByOIDC(ctx, "https://other.example.com", "sub-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("identity of a removed account: %v", err)
	}
}
