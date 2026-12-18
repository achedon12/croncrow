// Package webauthntest is a software passkey for tests: it answers
// registrations and sign-ins like a browser and an authenticator would.
package webauthntest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"sort"
)

// Authenticator holds one ES256 passkey.
type Authenticator struct {
	ID    []byte
	key   *ecdsa.PrivateKey
	Count uint32
}

// New returns an authenticator with a fresh key.
func New() *Authenticator {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &Authenticator{ID: id, key: k}
}

// COSEKey is the passkey's public key as a COSE_Key.
func (a *Authenticator) COSEKey() []byte {
	raw, err := a.key.PublicKey.Bytes()
	if err != nil {
		panic(err)
	}
	return Encode(map[any]any{int64(1): int64(2), int64(3): int64(-7), int64(-1): int64(1), int64(-2): raw[1:33], int64(-3): raw[33:]})
}

// Register answers navigator.credentials.create(): clientDataJSON and the
// attestationObject ("none" attestation).
func (a *Authenticator) Register(rpID, origin string, challenge []byte) (clientData, attestation []byte) {
	cd := ClientData("webauthn.create", challenge, origin)
	ad := AuthData(rpID, 0x41, a.Count, a.ID, a.COSEKey())
	return cd, Encode(map[any]any{"fmt": "none", "attStmt": map[any]any{}, "authData": ad})
}

// Sign answers navigator.credentials.get(): clientDataJSON, authenticator
// data and the signature. The counter goes up by one.
func (a *Authenticator) Sign(rpID, origin string, challenge []byte) (clientData, authData, sig []byte) {
	a.Count++
	cd := ClientData("webauthn.get", challenge, origin)
	ad := AuthData(rpID, 0x01, a.Count, nil, nil)
	h := sha256.Sum256(cd)
	d := sha256.Sum256(append(append([]byte(nil), ad...), h[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, d[:])
	if err != nil {
		panic(err)
	}
	return cd, ad, sig
}

// B64 is the base64url form the browser sends.
func B64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// Encode is a CBOR encoder for maps, byte and text strings, integers.
func Encode(v any) []byte {
	head := func(major byte, n uint64) []byte {
		switch {
		case n < 24:
			return []byte{major<<5 | byte(n)}
		case n < 256:
			return []byte{major<<5 | 24, byte(n)}
		default:
			b := []byte{major<<5 | 25, 0, 0}
			binary.BigEndian.PutUint16(b[1:], uint16(n))
			return b
		}
	}
	switch x := v.(type) {
	case int64:
		if x < 0 {
			return head(1, uint64(-1-x))
		}
		return head(0, uint64(x))
	case []byte:
		return append(head(2, uint64(len(x))), x...)
	case string:
		return append(head(3, uint64(len(x))), x...)
	case map[any]any:
		keys := make([][]byte, 0, len(x))
		for k := range x {
			keys = append(keys, append(Encode(k), Encode(x[k])...))
		}
		sort.Slice(keys, func(i, j int) bool { return string(keys[i]) < string(keys[j]) })
		out := head(5, uint64(len(x)))
		for _, kv := range keys {
			out = append(out, kv...)
		}
		return out
	}
	panic("webauthntest: cannot encode this type")
}

// ClientData builds a clientDataJSON.
func ClientData(typ string, challenge []byte, origin string) []byte {
	b, _ := json.Marshal(map[string]string{"type": typ, "challenge": B64(challenge), "origin": origin})
	return b
}

// AuthData builds authenticator data, with attested credential data when
// credID is set.
func AuthData(rpID string, flags byte, count uint32, credID, cose []byte) []byte {
	rp := sha256.Sum256([]byte(rpID))
	b := append([]byte(nil), rp[:]...)
	b = append(b, flags)
	b = binary.BigEndian.AppendUint32(b, count)
	if credID != nil {
		b = append(b, make([]byte, 16)...)
		b = binary.BigEndian.AppendUint16(b, uint16(len(credID)))
		b = append(b, credID...)
		b = append(b, cose...)
	}
	return b
}
