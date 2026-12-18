package selfupdate

import (
	"os"
	"path/filepath"
	"strings"
)

// replace puts the new binary in place of the running one. Windows does
// not let a running program be overwritten, but lets it be renamed: the
// old binary moves to <exe>.old, removed at the next start.
func replace(newPath, exe string) error {
	old := exe + ".old"
	_ = os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := os.Rename(newPath, exe); err != nil {
		_ = os.Rename(old, exe)
		return err
	}
	return nil
}

// cleanup removes the old binary of the last update and the files an
// interrupted one left next to the binary.
func cleanup(exe string) {
	_ = os.Remove(exe + ".old")
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), tempPrefix+"*"))
	for _, m := range matches {
		if strings.HasPrefix(filepath.Base(m), tempPrefix) {
			_ = os.Remove(m)
		}
	}
}

// ManagedBy returns "": there is no agent package for Windows.
func ManagedBy(string) string { return "" }
