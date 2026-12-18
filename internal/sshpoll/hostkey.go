package sshpoll

import (
	"fmt"
	"net"

	"golang.org/x/crypto/ssh"
)

// HostKeyError stops a connection whose host key is not the confirmed one:
// nothing is sent to the host, not even the client key. Fingerprint is the
// key the host presented, for an admin to confirm.
type HostKeyError struct {
	Fingerprint string
	// Changed: a key had been confirmed and the host presented another.
	Changed bool
}

func (e *HostKeyError) Error() string {
	if e.Changed {
		return fmt.Sprintf("host key changed: the host now presents %s; polling is stopped until an admin confirms it", e.Fingerprint)
	}
	return fmt.Sprintf("host key %s waits for an admin's confirmation", e.Fingerprint)
}

// HostKeyCallback accepts only the host key whose SHA-256 fingerprint is
// confirmed ("SHA256:..."). With none confirmed yet (trust on first use),
// or with another key, it refuses the connection with a *HostKeyError
// naming the key presented.
func HostKeyCallback(confirmed string) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		fp := ssh.FingerprintSHA256(key)
		if confirmed != "" && fp == confirmed {
			return nil
		}
		return &HostKeyError{Fingerprint: fp, Changed: confirmed != ""}
	}
}
