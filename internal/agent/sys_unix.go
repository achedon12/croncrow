//go:build !windows

package agent

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// errLink is the error of an open that met a symbolic link.
var errLink error = syscall.ELOOP

// openNoFollow opens an existing file, failing on a symbolic link.
func openNoFollow(path string, flag int) (*os.File, error) {
	return os.OpenFile(path, flag|syscall.O_NOFOLLOW, 0)
}

// fileStat is the part of a file's status the agent checks: owner, group,
// link count and inode.
type fileStat struct {
	UID, GID uint32
	Nlink    uint64
	Ino      uint64
}

// statOf returns the owner, link count and inode of a file; ok is false
// when they are not known, and callers then refuse the file.
func statOf(info os.FileInfo) (fileStat, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileStat{}, false
	}
	return fileStat{UID: st.Uid, GID: st.Gid, Nlink: uint64(st.Nlink), Ino: uint64(st.Ino)}, true
}

// fileStatOf is statOf for an open file.
func fileStatOf(_ *os.File, info os.FileInfo) (fileStat, bool) { return statOf(info) }

// lockStateDir has nothing to do on Unix: the modes are set by
// secureStateDir.
func lockStateDir(string) error { return nil }

// secureStateDir checks that the state directory and the inbox are real
// directories of the agent's user, then sets their modes.
func secureStateDir(dir, inbox string) error {
	for _, p := range []string{dir, inbox} {
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s must be a directory, not a link", p)
		}
		st, ok := statOf(info)
		if !ok || int(st.UID) != os.Geteuid() {
			return fmt.Errorf("%s must be owned by the agent's user", p)
		}
	}
	// Sticky and write-only for others: anyone may drop a file, nobody may
	// list, rename or remove the files of another user.
	if err := os.Chmod(inbox, os.ModeSticky|0o733); err != nil {
		return err
	}
	return os.Chmod(dir, 0o755)
}

// checkConfigFile has nothing to check on Unix: install.sh and the
// packages write the configuration as a private file of root in /etc.
func checkConfigFile(string) error { return nil }

// detach makes cmd run in a session of its own.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// runAs makes cmd run in a session of its own with a user's ids and
// groups.
func runAs(cmd *exec.Cmd, uid, gid uint32, groups []uint32) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true,
		Credential: &syscall.Credential{Uid: uid, Gid: gid, Groups: groups}}
	return nil
}
