// Package sshpoll polls hosts over SSH, without an agent: it runs a fixed
// set of read-only commands, parses their output with the agent's own
// parsers (internal/discovery and internal/journal) and hands the result
// to the server, which stores it like an agent's inventory and events.
package sshpoll

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
)

// sealVersion is the first byte of every sealed value: the format (AES-256-GCM,
// a 4-byte key id, a 12-byte random nonce, then the ciphertext and its tag).
const sealVersion = 1

// sealContext is the additional data of every sealed value, so that a value
// sealed for another purpose with the same key cannot be passed off as a
// private key.
const sealContext = "croncrow ssh private key"

// Sealing errors.
var (
	ErrWrongKey     = errors.New("sealed with another CRONCROW_SECRET_KEY: enter the private key again")
	ErrSealed       = errors.New("sealed value is damaged or was altered")
	ErrSealTooLarge = errors.New("value too large to seal")
)

// MaxSealSize bounds what Seal accepts: far more than any SSH private key,
// and small enough that the size of the sealed value cannot overflow.
const MaxSealSize = 1 << 20

// Sealer encrypts the private keys of SSH hosts at rest with the server's
// secret key (CRONCROW_SECRET_KEY).
type Sealer struct {
	aead    cipher.AEAD
	keyID   [4]byte
	context []byte
}

// ParseSecretKey reads CRONCROW_SECRET_KEY: 32 bytes, as base64 (standard
// or URL alphabet, padded or not) or as 64 hexadecimal digits.
func ParseSecretKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if len(s) == 64 {
		if b, err := hex.DecodeString(s); err == nil {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			if len(b) != 32 {
				break
			}
			return b, nil
		}
	}
	return nil, errors.New("CRONCROW_SECRET_KEY must be 32 random bytes, in base64 or hexadecimal (generate one with: openssl rand -base64 32)")
}

// NewSealer returns a sealer of SSH private keys for a 32-byte key.
func NewSealer(key []byte) (*Sealer, error) {
	return NewSealerFor(key, sealContext)
}

// NewSealerFor returns a sealer for a 32-byte key whose values are bound
// to purpose: a value sealed for one purpose does not open for another.
func NewSealerFor(key []byte, purpose string) (*Sealer, error) {
	if len(key) != 32 {
		return nil, errors.New("the secret key must be 32 bytes long")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	s := &Sealer{aead: aead, context: []byte(purpose)}
	// The key id tells a value sealed with another key from a damaged
	// one; it is a hash, from which nothing about the key can be learned.
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("croncrow key id"))
	copy(s.keyID[:], mac.Sum(nil)[:4])
	return s, nil
}

// Seal encrypts plaintext with a fresh random nonce.
func (s *Sealer) Seal(plaintext []byte) ([]byte, error) {
	if len(plaintext) > MaxSealSize {
		return nil, ErrSealTooLarge
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	size := 1 + len(s.keyID) + len(nonce) + len(plaintext) + s.aead.Overhead()
	head := make([]byte, 0, size)
	head = append(append(append(head, sealVersion), s.keyID[:]...), nonce...)
	return s.aead.Seal(head, nonce, plaintext, s.context), nil
}

// Open decrypts a value made by Seal. It returns ErrWrongKey for a value
// sealed with another key and ErrSealed for a damaged or altered one.
func (s *Sealer) Open(sealed []byte) ([]byte, error) {
	n := 1 + len(s.keyID) + s.aead.NonceSize()
	if len(sealed) < n+s.aead.Overhead() || sealed[0] != sealVersion {
		return nil, ErrSealed
	}
	if string(sealed[1:1+len(s.keyID)]) != string(s.keyID[:]) {
		return nil, ErrWrongKey
	}
	out, err := s.aead.Open(nil, sealed[1+len(s.keyID):n], sealed[n:], s.context)
	if err != nil {
		return nil, ErrSealed
	}
	return out, nil
}
