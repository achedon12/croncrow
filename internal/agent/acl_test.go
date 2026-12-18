package agent

import (
	"errors"
	"testing"
)

func TestCheckOwner(t *testing.T) {
	trusted := trustedSIDs("S-1-5-21-1-2-3-1001")
	for _, owner := range []string{sidSystem, sidAdministrators, "S-1-5-21-1-2-3-1001"} {
		if err := checkOwner(owner, trusted); err != nil {
			t.Errorf("%s refused: %v", owner, err)
		}
	}
	for _, owner := range []string{"", "S-1-5-32-545", "S-1-1-0", "S-1-5-21-1-2-3-1002"} {
		if checkOwner(owner, trusted) == nil {
			t.Errorf("%q accepted", owner)
		}
	}
	if checkOwner("", trustedSIDs("")) == nil {
		t.Error("an unknown owner accepted")
	}
}

func TestCheckDACL(t *testing.T) {
	trusted := trustedSIDs("")
	private := []aceInfo{{aceAllowed, sidSystem}, {aceAllowed, sidAdministrators}}
	cases := []struct {
		name                         string
		present, protected, wantProt bool
		aces                         []aceInfo
		ok                           bool
	}{
		{"private", true, true, true, private, true},
		{"inherited sub-directory", true, false, false, private, true},
		{"deny entries only restrict", true, true, true, append([]aceInfo{{aceDenied, "S-1-1-0"}}, private...), true},
		{"null DACL", false, true, true, nil, false},
		{"inherits from its parent", true, false, true, private, false},
		{"Users", true, true, true, append(private, aceInfo{aceAllowed, "S-1-5-32-545"}), false},
		{"Everyone", true, true, true, append(private, aceInfo{aceAllowed, "S-1-1-0"}), false},
		{"Authenticated Users", true, true, true, []aceInfo{{aceAllowed, "S-1-5-11"}}, false},
		{"unknown entry type", true, true, true, append(private, aceInfo{Type: 5}), false},
	}
	for _, c := range cases {
		err := checkDACL(c.present, c.protected, c.wantProt, c.aces, trusted)
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
}

// A file whose owner is unknown is refused, never trusted.
func TestUnknownOwnerIsRefused(t *testing.T) {
	if err := checkSpoolStat(fileStat{Nlink: 1}, false); !errors.Is(err, ErrBadSpoolFile) {
		t.Errorf("ok=false: %v", err)
	}
	if err := checkSpoolStat(fileStat{Nlink: 2}, true); !errors.Is(err, ErrBadSpoolFile) {
		t.Errorf("hard link: %v", err)
	}
	if err := checkSpoolStat(fileStat{Nlink: 1}, true); err != nil {
		t.Errorf("a single link refused: %v", err)
	}
}

// The configuration a non-admin could have planted is refused.
func TestCheckPrivate(t *testing.T) {
	trusted := trustedSIDs(sidSystem)
	private := []aceInfo{{aceAllowed, sidSystem}, {aceAllowed, sidAdministrators}}
	ok := securityInfo{Owner: sidAdministrators, Present: true, ACEs: private}
	if err := checkPrivate(ok, trusted, false); err != nil {
		t.Fatalf("private config refused: %v", err)
	}
	if err := checkPrivate(ok, trusted, true); err == nil {
		t.Error("an inheriting directory accepted where it must be protected")
	}
	user := "S-1-5-21-1-2-3-1001"
	for name, si := range map[string]securityInfo{
		"owned by a user":     {Owner: user, Present: true, ACEs: private},
		"no owner":            {Present: true, ACEs: private},
		"users may write":     {Owner: sidAdministrators, Present: true, ACEs: append(private, aceInfo{aceAllowed, "S-1-5-32-545"})},
		"its owner may write": {Owner: sidAdministrators, Present: true, ACEs: append(private, aceInfo{aceAllowed, user})},
		"null DACL":           {Owner: sidAdministrators},
		"a junction":          {Reparse: true, Owner: sidAdministrators, Present: true, ACEs: private},
	} {
		if checkPrivate(si, trusted, false) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
