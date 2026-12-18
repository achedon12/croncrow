package sshpoll

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestGenerateAndParseKey(t *testing.T) {
	k, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if k.Type != ssh.KeyAlgoED25519 || !strings.HasPrefix(k.PublicKey, "ssh-ed25519 ") || !strings.HasSuffix(k.PublicKey, " croncrow") ||
		!strings.HasPrefix(k.Fingerprint, "SHA256:") || !strings.Contains(string(k.PEM), "OPENSSH PRIVATE KEY") {
		t.Fatalf("key = %+v", k)
	}
	again, err := ParsePrivateKey(string(k.PEM))
	if err != nil || again.Fingerprint != k.Fingerprint || again.PublicKey != k.PublicKey {
		t.Fatalf("parsed = %+v %v", again, err)
	}
	if _, err := Signer(again.PEM); err != nil {
		t.Fatal(err)
	}
}

func TestParsePrivateKeyRefusals(t *testing.T) {
	small, _ := rsa.GenerateKey(rand.Reader, 1024)
	block, _ := ssh.MarshalPrivateKey(small, "")
	k, _ := GenerateKey()
	raw, _ := ssh.ParseRawPrivateKey(k.PEM)
	locked, _ := ssh.MarshalPrivateKeyWithPassphrase(raw, "", []byte("secret"))
	for name, text := range map[string]string{
		"garbage":    "hello",
		"small rsa":  string(pem.EncodeToMemory(block)),
		"passphrase": string(pem.EncodeToMemory(locked)),
		"too long":   strings.Repeat("A", MaxPrivateKeyBytes+1),
	} {
		if _, err := ParsePrivateKey(text); err == nil {
			t.Errorf("%s accepted", name)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: error shows the key: %v", name, err)
		}
	}
}
