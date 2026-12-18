package sshpoll

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"

	"golang.org/x/crypto/ssh"
)

func hostKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestHostKeyCallback(t *testing.T) {
	key, other := hostKey(t), hostKey(t)
	fp := ssh.FingerprintSHA256(key)

	// Pending: nothing confirmed yet, the key is only recorded.
	var hk *HostKeyError
	err := HostKeyCallback("")("h:22", nil, key)
	if !errors.As(err, &hk) || hk.Fingerprint != fp || hk.Changed {
		t.Fatalf("first connection: %v", err)
	}
	// Confirmed.
	if err := HostKeyCallback(fp)("h:22", nil, key); err != nil {
		t.Fatalf("confirmed key refused: %v", err)
	}
	// Changed.
	err = HostKeyCallback(fp)("h:22", nil, other)
	if !errors.As(err, &hk) || !hk.Changed || hk.Fingerprint != ssh.FingerprintSHA256(other) {
		t.Fatalf("changed key: %v", err)
	}
	if hk.Error() == "" {
		t.Fatal("no message")
	}
}
