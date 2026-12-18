//go:build !windows

package selfupdate

import (
	"os"
	"path/filepath"
	"strings"
)

// replace renames the new binary over the old one, then syncs the
// directory so that the rename survives a crash.
func replace(newPath, exe string) error {
	if err := os.Rename(newPath, exe); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(exe)); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

// cleanup removes the files an interrupted update left next to the
// binary.
func cleanup(exe string) {
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), tempPrefix+"*"))
	for _, m := range matches {
		if strings.HasPrefix(filepath.Base(m), tempPrefix) {
			_ = os.Remove(m)
		}
	}
}

// ManagedBy returns how the binary was installed when a package manager
// owns it (it must then be upgraded with apt or dnf), "" otherwise. The
// .deb and .rpm packages install it as /usr/bin/croncrow-agent.
func ManagedBy(exe string) string {
	if exe == "/usr/bin/croncrow-agent" {
		return "the agent was installed from a .deb or .rpm package: upgrade it with apt or dnf"
	}
	if b, err := os.ReadFile("/var/lib/dpkg/info/croncrow-agent.list"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if line == exe {
				return "the agent was installed from a .deb package: upgrade it with apt"
			}
		}
	}
	return ""
}
