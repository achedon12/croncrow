package sshpoll

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"testing"
)

func testKey(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func TestParseSecretKey(t *testing.T) {
	key := testKey(7)
	for _, in := range []string{
		base64.StdEncoding.EncodeToString(key),
		base64.RawURLEncoding.EncodeToString(key),
		hex.EncodeToString(key),
		" " + base64.StdEncoding.EncodeToString(key) + "\n",
	} {
		got, err := ParseSecretKey(in)
		if err != nil || !bytes.Equal(got, key) {
			t.Errorf("%q: %x %v", in, got, err)
		}
	}
	for _, in := range []string{"", "short", base64.StdEncoding.EncodeToString(key[:16]), hex.EncodeToString(key[:31]) + "zz"} {
		if _, err := ParseSecretKey(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestSealRoundTrip(t *testing.T) {
	s, err := NewSealer(testKey(1))
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nsecret\n")
	a, err := s.Seal(secret)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.Seal(secret)
	if bytes.Equal(a, b) {
		t.Fatal("two seals of the same value are equal: the nonce is not random")
	}
	if bytes.Contains(a, []byte("secret")) || a[0] != sealVersion {
		t.Fatalf("sealed = %x", a)
	}
	got, err := s.Open(a)
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("open = %q %v", got, err)
	}
}

func TestSealWrongKey(t *testing.T) {
	s1, _ := NewSealer(testKey(1))
	s2, _ := NewSealer(testKey(2))
	sealed, _ := s1.Seal([]byte("key"))
	if _, err := s2.Open(sealed); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("open with another key: %v", err)
	}
	if _, err := NewSealer(testKey(1)[:16]); err == nil {
		t.Fatal("16-byte key accepted")
	}
}

func TestSealTamper(t *testing.T) {
	s, _ := NewSealer(testKey(1))
	sealed, _ := s.Seal([]byte("private key"))
	for i := range sealed {
		if i >= 1 && i < 5 {
			continue // the key id: another key, tested above
		}
		bad := bytes.Clone(sealed)
		bad[i] ^= 0x01
		if _, err := s.Open(bad); !errors.Is(err, ErrSealed) {
			t.Fatalf("byte %d altered: %v", i, err)
		}
	}
	for _, bad := range [][]byte{nil, {sealVersion}, sealed[:len(sealed)-1]} {
		if _, err := s.Open(bad); !errors.Is(err, ErrSealed) {
			t.Fatalf("%x: %v", bad, err)
		}
	}
}

func TestSealRejectsOversizedValue(t *testing.T) {
	s, _ := NewSealer(testKey(1))
	if _, err := s.Seal(make([]byte, MaxSealSize+1)); !errors.Is(err, ErrSealTooLarge) {
		t.Fatalf("oversized value: err = %v, want ErrSealTooLarge", err)
	}
	sealed, err := s.Seal(make([]byte, MaxSealSize))
	if err != nil {
		t.Fatalf("value of MaxSealSize bytes refused: %v", err)
	}
	if got, err := s.Open(sealed); err != nil || len(got) != MaxSealSize {
		t.Fatalf("open = %d bytes, %v", len(got), err)
	}
}
