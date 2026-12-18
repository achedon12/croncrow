//go:build !windows

package agent

import (
	"os"
	"os/exec"
	"syscall"
)

// oNoFollow makes an open fail on a symbolic link.
const oNoFollow = syscall.O_NOFOLLOW

// fileStat is the part of a file's status the agent checks: owner, group,
// link count and inode.
type fileStat struct {
	UID, GID uint32
	Nlink    uint64
	Ino      uint64
}

// statOf returns the owner, link count and inode of a file.
func statOf(info os.FileInfo) (fileStat, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileStat{}, false
	}
	return fileStat{UID: st.Uid, GID: st.Gid, Nlink: uint64(st.Nlink), Ino: uint64(st.Ino)}, true
}

// ownedBySelf reports whether the file belongs to the agent's user.
func ownedBySelf(info os.FileInfo) bool {
	st, ok := statOf(info)
	return !ok || int(st.UID) == os.Geteuid()
}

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
