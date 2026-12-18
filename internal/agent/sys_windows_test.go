package agent

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The state directory gets a private access list when created, passes
// the checks, and a reparse point inside it is refused.
func TestWindowsStateDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := PrepareStateDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := PrepareStateDir(dir); err != nil {
		t.Fatalf("second start: %v", err)
	}
	target := filepath.Join(dir, "target.json")
	if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := openNoFollow(target, os.O_RDONLY)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := f.Stat()
	if st, ok := fileStatOf(f, info); !ok || st.Nlink != 1 || st.UID != noUID {
		t.Errorf("stat = %+v %v", st, ok)
	}
	f.Close()
	if _, ok := statOf(info); ok {
		t.Error("statOf claims to know the owner")
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	if _, err := openNoFollow(link, os.O_RDONLY); !errors.Is(err, errLink) {
		t.Errorf("symbolic link opened: %v", err)
	}
}

// A state directory open to others is refused.
func TestWindowsLooseStateDir(t *testing.T) {
	dir := t.TempDir() // inherits the user profile's access list
	if err := PrepareStateDir(dir); err == nil {
		t.Error("a state directory inheriting from its parent accepted")
	}
}
