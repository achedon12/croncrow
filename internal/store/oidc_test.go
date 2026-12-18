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
	if l, err := s.UserOIDC(ctx, a.ID); err != nil || l.Linked() || l.LinkableBy(a.Email, a.Email) {
		t.Fatalf("state of a new account = %+v %v", l, err)
	}
	if err := s.LinkUserOIDC(ctx, a.ID, "https://id.example.com", "sub-a"); err != nil {
		t.Fatal(err)
	}
	u, err := s.UserByOIDC(ctx, "https://id.example.com", "sub-a")
	if err != nil || u.ID != a.ID {
		t.Fatalf("linked identity = %+v %v", u, err)
	}
	if l, err := s.UserOIDC(ctx, a.ID); err != nil || l.Issuer != "https://id.example.com" || l.Subject != "sub-a" {
		t.Fatalf("identity = %+v %v", l, err)
	}
	// The same subject at another provider is another identity.
	if _, err := s.UserByOIDC(ctx, "https://other.example.com", "sub-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("subject matched across providers: %v", err)
	}

	// An admin allows the link for the account's email: once, and only
	// while the account keeps that email.
	if err := s.AllowUserOIDCLink(ctx, b.ID, "B@example.com"); err != nil {
		t.Fatal(err)
	}
	l, err := s.UserOIDC(ctx, b.ID)
	if err != nil || !l.LinkableBy("b@example.com", "b@EXAMPLE.com") || l.LinkableBy("b@example.com", "c@example.com") ||
		l.LinkableBy("renamed@example.com", "b@example.com") {
		t.Fatalf("link state = %+v %v", l, err)
	}
	if links, err := s.OIDCLinks(ctx); err != nil || len(links) != 2 || links[b.ID].LinkEmail != "b@example.com" {
		t.Fatalf("links = %+v %v", links, err)
	}
	// One identity, one account.
	if err := s.LinkUserOIDC(ctx, b.ID, "https://id.example.com", "sub-a"); !errors.Is(err, ErrIdentityTaken) {
		t.Fatalf("identity linked twice: %v", err)
	}
	if err := s.LinkUserOIDC(ctx, b.ID, "https://other.example.com", "sub-a"); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.UserOIDC(ctx, b.ID); l.LinkEmail != "" || l.LinkableBy("b@example.com", "b@example.com") {
		t.Fatalf("link email kept after linking: %+v", l)
	}
	// Allowing a new link drops the identity; an empty email only unlinks.
	if err := s.AllowUserOIDCLink(ctx, a.ID, ""); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.UserOIDC(ctx, a.ID); l.Linked() || l.LinkEmail != "" {
		t.Fatalf("after unlinking: %+v", l)
	}
	if err := s.LinkUserOIDC(ctx, 999, "https://id.example.com", "sub-z"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("link of a missing account: %v", err)
	}
	if err := s.AllowUserOIDCLink(ctx, 999, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unlink of a missing account: %v", err)
	}
	// Removing the account frees the identity.
	if err := s.DeleteUser(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserByOIDC(ctx, "https://other.example.com", "sub-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("identity of a removed account: %v", err)
	}
}
