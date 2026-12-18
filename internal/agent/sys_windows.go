package agent

import (
	"errors"
	"os"
	"os/exec"
)

// errNotOnWindows answers what only Unix hosts can do: run now, full
// tracking, crontab edits and the inbox of jobs running as other users.
var errNotOnWindows = errors.New("not supported on Windows")

// oNoFollow is 0: Windows has no such flag. The state directory is only
// open to SYSTEM and Administrators (see scripts/install-windows.ps1).
const oNoFollow = 0

// fileStat is the part of a file's status the agent checks on Unix.
type fileStat struct {
	UID, GID uint32
	Nlink    uint64
	Ino      uint64
}

// statOf reports every file as a single link: Windows files have no uid,
// and only the agent writes in its state directory.
func statOf(os.FileInfo) (fileStat, bool) {
	return fileStat{Nlink: 1}, true
}

// ownedBySelf is true: the installer restricts the state directory to
// SYSTEM and Administrators.
func ownedBySelf(os.FileInfo) bool { return true }

// detach leaves cmd as it is.
func detach(*exec.Cmd) {}

// runAs is not supported: jobs are never started by the agent on Windows.
func runAs(*exec.Cmd, uint32, uint32, []uint32) error { return errNotOnWindows }
