package webauthn

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/achedon12/croncrow/internal/webauthn/webauthntest"
)

var (
	Encode     = webauthntest.Encode
	ClientData = webauthntest.ClientData
	AuthData   = webauthntest.AuthData
)

func TestCBORRefusesMalformed(t *testing.T) {
	for _, b := range [][]byte{
		{},
		{0x5f},             // indefinite byte string
		{0x43, 1, 2},       // short byte string
		{0xa1, 0x01},       // map without value
		{0xa2, 1, 1, 1, 2}, // duplicate key
		{0xc0, 0x01},       // tag
		{0xfb, 0, 0, 0, 0, 0, 0, 0, 0},
		{0x9a, 0xff, 0xff, 0xff, 0xff}, // huge array
	} {
		if _, _, err := decodeCBOR(b); err == nil {
			t.Errorf("% x decoded", b)
		}
	}
	deep := []byte{}
	for range 20 {
		deep = append(deep, 0x81)
	}
	if _, _, err := decodeCBOR(append(deep, 0)); err == nil {
		t.Error("deep nesting decoded")
	}
}

func TestRegistrationAndAssertionES256(t *testing.T) {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	raw, _ := k.PublicKey.Bytes()
	cose := Encode(map[any]any{int64(1): int64(2), int64(3): int64(-7), int64(-1): int64(1), int64(-2): raw[1:33], int64(-3): raw[33:]})
	sign := func(msg []byte) []byte {
		d := sha256.Sum256(msg)
		s, _ := ecdsa.SignASN1(rand.Reader, k, d[:])
		return s
	}
	roundTrip(t, cose, sign)
}

func TestRegistrationAndAssertionEdDSA(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	cose := Encode(map[any]any{int64(1): int64(1), int64(3): int64(-8), int64(-1): int64(6), int64(-2): []byte(pub)})
	roundTrip(t, cose, func(msg []byte) []byte { return ed25519.Sign(priv, msg) })
}

func roundTrip(t *testing.T, cose []byte, sign func([]byte) []byte) {
	t.Helper()
	e := Expect{Challenge: []byte("challenge-1234567890"), Origin: "https://cron.example.com", RPID: "cron.example.com"}
	credID := []byte("credential-id-1")
	cd := ClientData("webauthn.create", e.Challenge, e.Origin)
	att := Encode(map[any]any{"fmt": "none", "attStmt": map[any]any{}, "authData": AuthData(e.RPID, 0x41, 0, credID, cose)})
	cred, err := VerifyRegistration(e, cd, att)
	if err != nil {
		t.Fatal(err)
	}
	if string(cred.ID) != string(credID) || string(cred.PublicKey) != string(cose) {
		t.Fatalf("credential = %+v", cred)
	}

	for name, c := range map[string]struct {
		e   Expect
		typ string
	}{
		"challenge": {Expect{Challenge: []byte("other"), Origin: e.Origin, RPID: e.RPID}, "webauthn.create"},
		"origin":    {Expect{Challenge: e.Challenge, Origin: "https://evil.example", RPID: e.RPID}, "webauthn.create"},
		"type":      {e, "webauthn.get"},
	} {
		if _, err := VerifyRegistration(c.e, ClientData(c.typ, e.Challenge, e.Origin), att); err == nil {
			t.Errorf("%s: registration accepted", name)
		}
	}
	other := Expect{Challenge: e.Challenge, Origin: e.Origin, RPID: "evil.example"}
	if _, err := VerifyRegistration(other, cd, att); err == nil {
		t.Error("registration for another rp id accepted")
	}

	e.Challenge = []byte("challenge-for-sign-in")
	ad := AuthData(e.RPID, 0x01, 5, nil, nil)
	gcd := ClientData("webauthn.get", e.Challenge, e.Origin)
	h := sha256.Sum256(gcd)
	sig := sign(append(append([]byte(nil), ad...), h[:]...))
	n, err := VerifyAssertion(e, cred.PublicKey, 0, gcd, ad, sig)
	if err != nil || n != 5 {
		t.Fatalf("assertion: %d %v", n, err)
	}
	if _, err := VerifyAssertion(e, cred.PublicKey, 5, gcd, ad, sig); !errors.Is(err, ErrCloned) {
		t.Fatalf("replayed counter: %v", err)
	}
	sig[len(sig)-1] ^= 1
	if _, err := VerifyAssertion(e, cred.PublicKey, 0, gcd, ad, sig); err == nil {
		t.Fatal("bad signature accepted")
	}
	noUP := AuthData(e.RPID, 0x00, 6, nil, nil)
	if _, err := VerifyAssertion(e, cred.PublicKey, 0, gcd, noUP, sign(append(noUP, h[:]...))); err == nil {
		t.Fatal("assertion without user presence accepted")
	}
}

func TestUnsupportedKey(t *testing.T) {
	if _, err := parseKey(Encode(map[any]any{int64(1): int64(2), int64(3): int64(-35)})); err == nil {
		t.Fatal("ES384 accepted")
	}
}
