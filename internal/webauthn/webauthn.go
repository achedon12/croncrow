// Package webauthn checks passkey registrations and sign-ins (WebAuthn
// level 2) for use as a second factor: "none" attestation, ES256, EdDSA
// and RS256 keys.
package webauthn

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
)

// Algorithms offered to the browser, in order of preference.
var Algorithms = []int{-7, -8, -257}

// Limits on what a browser sends.
const (
	MaxClientData   = 4096
	MaxAuthData     = 2048
	MaxCredentialID = 1023
	MaxSignature    = 1024
)

var (
	// ErrInvalid: the response does not verify.
	ErrInvalid = errors.New("the passkey response does not verify")
	// ErrCloned: the signature counter went backwards, a sign that the
	// key was copied.
	ErrCloned = errors.New("the passkey's signature counter went backwards")
)

var b64 = base64.RawURLEncoding

// Expect is what a response must match: the challenge the server issued,
// the page's origin and the relying party id (the host name).
type Expect struct {
	Challenge []byte
	Origin    string
	RPID      string
}

type clientData struct {
	Type      string `json:"type"`
	Challenge string `json:"challenge"`
	Origin    string `json:"origin"`
}

func (e Expect) checkClientData(raw []byte, typ string) error {
	if len(raw) == 0 || len(raw) > MaxClientData {
		return ErrInvalid
	}
	var cd clientData
	if err := json.Unmarshal(raw, &cd); err != nil {
		return ErrInvalid
	}
	ch, err := b64.DecodeString(cd.Challenge)
	if err != nil || cd.Type != typ || len(e.Challenge) == 0 || subtle.ConstantTimeCompare(ch, e.Challenge) != 1 {
		return ErrInvalid
	}
	if cd.Origin != e.Origin {
		return fmt.Errorf("%w: the page origin %q is not %q", ErrInvalid, cd.Origin, e.Origin)
	}
	return nil
}

// Authenticator data flags.
const (
	flagUP = 0x01
	flagAT = 0x40
)

type authData struct {
	flags   byte
	count   uint32
	credID  []byte
	coseKey []byte
}

func (e Expect) parseAuthData(b []byte) (*authData, error) {
	if len(b) < 37 || len(b) > MaxAuthData {
		return nil, ErrInvalid
	}
	rp := sha256.Sum256([]byte(e.RPID))
	if subtle.ConstantTimeCompare(b[:32], rp[:]) != 1 {
		return nil, fmt.Errorf("%w: the passkey belongs to another site", ErrInvalid)
	}
	ad := &authData{flags: b[32], count: binary.BigEndian.Uint32(b[33:37])}
	if ad.flags&flagUP == 0 {
		return nil, fmt.Errorf("%w: user presence was not confirmed", ErrInvalid)
	}
	if ad.flags&flagAT != 0 {
		rest := b[37:]
		if len(rest) < 18 {
			return nil, ErrInvalid
		}
		n := int(binary.BigEndian.Uint16(rest[16:18]))
		rest = rest[18:]
		if n == 0 || n > MaxCredentialID || len(rest) < n {
			return nil, ErrInvalid
		}
		ad.credID = append([]byte(nil), rest[:n]...)
		_, used, err := decodeCBOR(rest[n:])
		if err != nil {
			return nil, ErrInvalid
		}
		ad.coseKey = append([]byte(nil), rest[n:n+used]...)
	}
	return ad, nil
}

// Credential is a verified registration.
type Credential struct {
	ID        []byte
	PublicKey []byte // COSE_Key
	SignCount uint32
}

// VerifyRegistration checks a navigator.credentials.create() response
// (clientDataJSON and attestationObject, as the browser gives them). The
// attestation statement is not checked: the server asks for "none", and
// a passkey here is a second factor bound to a password account, not a
// proof of the authenticator's make.
func VerifyRegistration(e Expect, clientDataJSON, attestationObject []byte) (*Credential, error) {
	if err := e.checkClientData(clientDataJSON, "webauthn.create"); err != nil {
		return nil, err
	}
	if len(attestationObject) > MaxAuthData+4096 {
		return nil, ErrInvalid
	}
	v, _, err := decodeCBOR(attestationObject)
	if err != nil {
		return nil, ErrInvalid
	}
	m, ok := v.(map[any]any)
	if !ok {
		return nil, ErrInvalid
	}
	raw, ok := m["authData"].([]byte)
	if !ok {
		return nil, ErrInvalid
	}
	ad, err := e.parseAuthData(raw)
	if err != nil {
		return nil, err
	}
	if ad.credID == nil {
		return nil, ErrInvalid
	}
	if _, err := parseKey(ad.coseKey); err != nil {
		return nil, err
	}
	return &Credential{ID: ad.credID, PublicKey: ad.coseKey, SignCount: ad.count}, nil
}

// VerifyAssertion checks a navigator.credentials.get() response against
// the stored key and counter, and returns the new counter.
func VerifyAssertion(e Expect, publicKey []byte, storedCount uint32, clientDataJSON, authenticatorData, signature []byte) (uint32, error) {
	if err := e.checkClientData(clientDataJSON, "webauthn.get"); err != nil {
		return 0, err
	}
	if len(signature) == 0 || len(signature) > MaxSignature {
		return 0, ErrInvalid
	}
	ad, err := e.parseAuthData(authenticatorData)
	if err != nil {
		return 0, err
	}
	key, err := parseKey(publicKey)
	if err != nil {
		return 0, err
	}
	h := sha256.Sum256(clientDataJSON)
	signed := append(append([]byte(nil), authenticatorData...), h[:]...)
	if !key.verify(signed, signature) {
		return 0, ErrInvalid
	}
	if (ad.count != 0 || storedCount != 0) && ad.count <= storedCount {
		return 0, ErrCloned
	}
	return ad.count, nil
}

type publicKey struct {
	alg int64
	ec  *ecdsa.PublicKey
	ed  ed25519.PublicKey
	rsa *rsa.PublicKey
}

func (k publicKey) verify(msg, sig []byte) bool {
	switch k.alg {
	case -7:
		d := sha256.Sum256(msg)
		return ecdsa.VerifyASN1(k.ec, d[:], sig)
	case -8:
		return ed25519.Verify(k.ed, msg, sig)
	case -257:
		d := sha256.Sum256(msg)
		return rsa.VerifyPKCS1v15(k.rsa, crypto.SHA256, d[:], sig) == nil
	}
	return false
}

// parseKey reads a COSE_Key of one of the supported algorithms.
func parseKey(b []byte) (publicKey, error) {
	bad := fmt.Errorf("%w: unsupported passkey key type", ErrInvalid)
	v, n, err := decodeCBOR(b)
	m, ok := v.(map[any]any)
	if err != nil || n != len(b) || !ok {
		return publicKey{}, ErrInvalid
	}
	kty, _ := m[int64(1)].(int64)
	alg, _ := m[int64(3)].(int64)
	switch {
	case kty == 2 && alg == -7:
		crv, _ := m[int64(-1)].(int64)
		x, _ := m[int64(-2)].([]byte)
		y, _ := m[int64(-3)].([]byte)
		if crv != 1 || len(x) != 32 || len(y) != 32 {
			return publicKey{}, bad
		}
		raw := append(append([]byte{4}, x...), y...)
		pk, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), raw)
		if err != nil {
			return publicKey{}, bad
		}
		return publicKey{alg: alg, ec: pk}, nil
	case kty == 1 && alg == -8:
		crv, _ := m[int64(-1)].(int64)
		x, _ := m[int64(-2)].([]byte)
		if crv != 6 || len(x) != ed25519.PublicKeySize {
			return publicKey{}, bad
		}
		return publicKey{alg: alg, ed: ed25519.PublicKey(x)}, nil
	case kty == 3 && alg == -257:
		nb, _ := m[int64(-1)].([]byte)
		eb, _ := m[int64(-2)].([]byte)
		if len(nb) < 256 || len(nb) > 512 || len(eb) == 0 || len(eb) > 4 {
			return publicKey{}, bad
		}
		e := new(big.Int).SetBytes(eb)
		if !e.IsInt64() || e.Int64() < 3 {
			return publicKey{}, bad
		}
		return publicKey{alg: alg, rsa: &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: int(e.Int64())}}, nil
	}
	return publicKey{}, bad
}

// EncodeID is the base64url form ids and challenges travel in.
func EncodeID(b []byte) string { return b64.EncodeToString(b) }

// DecodeID reads a base64url value from the browser.
func DecodeID(s string) ([]byte, error) { return b64.DecodeString(s) }
