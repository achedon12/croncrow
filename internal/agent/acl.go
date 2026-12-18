package agent

import (
	"errors"
	"fmt"
)

// Windows access control, as plain data so that the rules are tested on
// every platform; sys_windows.go reads them from the security descriptors.

// Windows SIDs the agent's files may belong to and be writable by.
const (
	sidSystem         = "S-1-5-18"
	sidAdministrators = "S-1-5-32-544"
)

// Types of the access control entries that matter.
const (
	aceAllowed = 0 // ACCESS_ALLOWED_ACE_TYPE
	aceDenied  = 1 // ACCESS_DENIED_ACE_TYPE
)

// aceInfo is one entry of a DACL: its type and the SID it is for.
type aceInfo struct {
	Type byte
	SID  string
}

// trustedSIDs are the owners and grantees accepted: SYSTEM,
// Administrators and the account the agent runs as.
func trustedSIDs(self string) map[string]bool {
	m := map[string]bool{sidSystem: true, sidAdministrators: true}
	if self != "" {
		m[self] = true
	}
	return m
}

// checkOwner refuses an owner outside trusted ("" when it could not be
// read: refused too).
func checkOwner(owner string, trusted map[string]bool) error {
	if owner == "" || !trusted[owner] {
		return fmt.Errorf("owned by %q, not by SYSTEM or Administrators", owner)
	}
	return nil
}

// checkDACL refuses an access list that lets anyone but trusted in: a
// missing (null) DACL, an entry granting access to another SID, or any
// entry of an unknown type. Deny entries only restrict and are accepted.
// The state directory itself must also be protected from inheritance,
// so that a looser parent cannot widen it.
func checkDACL(present, protected, wantProtected bool, aces []aceInfo, trusted map[string]bool) error {
	if !present {
		return errors.New("no access list: open to everyone")
	}
	if wantProtected && !protected {
		return errors.New("its access list inherits from its parent")
	}
	for _, a := range aces {
		switch a.Type {
		case aceDenied:
		case aceAllowed:
			if !trusted[a.SID] {
				return fmt.Errorf("its access list lets %s in", a.SID)
			}
		default:
			return fmt.Errorf("its access list has an entry of type %d", a.Type)
		}
	}
	return nil
}

// securityInfo is what the agent checks of a file or directory it trusts:
// whether it is a reparse point, its owner and its access list.
type securityInfo struct {
	Reparse   bool
	Owner     string
	Present   bool // a DACL is set (a null one lets everyone in)
	Protected bool // the DACL does not inherit from the parent
	ACEs      []aceInfo
}

// checkPrivate refuses a file or directory that is a reparse point, that
// another account owns or that its access list opens to anyone but
// trusted; wantProtected also refuses one inheriting from its parent.
func checkPrivate(si securityInfo, trusted map[string]bool, wantProtected bool) error {
	if si.Reparse {
		return errors.New("a link (reparse point)")
	}
	if err := checkOwner(si.Owner, trusted); err != nil {
		return err
	}
	return checkDACL(si.Present, si.Protected, wantProtected, si.ACEs, trusted)
}
