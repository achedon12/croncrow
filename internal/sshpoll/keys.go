package sshpoll

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"strings"

	"golang.org/x/crypto/ssh"
)

// MaxPrivateKeyBytes bounds a pasted private key.
const MaxPrivateKeyBytes = 16 << 10

// keyComment is the comment of the public keys Croncrow shows.
const keyComment = "croncrow"

// Key is a client key: the private key in OpenSSH format (to be sealed),
// and what may be shown of it.
type Key struct {
	PEM         []byte
	PublicKey   string // authorized_keys line
	Fingerprint string // SHA256:...
	Type        string // ssh-ed25519, ssh-rsa, ecdsa-sha2-nistp256...
}

// GenerateKey makes a new Ed25519 key.
func GenerateKey() (*Key, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return newKey(priv)
}

// ParsePrivateKey reads a pasted private key (OpenSSH or PEM format):
// Ed25519, ECDSA, or RSA of 2048 bits or more, without a passphrase.
func ParsePrivateKey(text string) (*Key, error) {
	if len(text) > MaxPrivateKeyBytes {
		return nil, errors.New("private key too long")
	}
	raw, err := ssh.ParseRawPrivateKey([]byte(strings.TrimSpace(text) + "\n"))
	if err != nil {
		var missing *ssh.PassphraseMissingError
		if errors.As(err, &missing) {
			return nil, errors.New("this private key is protected by a passphrase: paste a key without one (a dedicated key for Croncrow)")
		}
		return nil, errors.New("not a private key in OpenSSH or PEM format")
	}
	switch k := raw.(type) {
	case *ed25519.PrivateKey:
		return newKey(*k)
	case ed25519.PrivateKey, *ecdsa.PrivateKey:
		return newKey(k)
	case *rsa.PrivateKey:
		if k.N.BitLen() < 2048 {
			return nil, errors.New("RSA keys must be at least 2048 bits long")
		}
		return newKey(k)
	}
	return nil, errors.New("unsupported key type: use Ed25519, ECDSA or RSA")
}

func newKey(priv any) (*Key, error) {
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, keyComment)
	if err != nil {
		return nil, err
	}
	pub := signer.PublicKey()
	return &Key{
		PEM:         pem.EncodeToMemory(block),
		PublicKey:   strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))) + " " + keyComment,
		Fingerprint: ssh.FingerprintSHA256(pub),
		Type:        pub.Type(),
	}, nil
}

// Signer reads a private key stored by Croncrow (Key.PEM).
func Signer(pemBytes []byte) (ssh.Signer, error) {
	return ssh.ParsePrivateKey(pemBytes)
}
