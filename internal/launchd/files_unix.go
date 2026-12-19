//go:build !windows

package launchd

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// fileID is what a file is checked against: owner, links, inode.
type fileID struct {
	uid   uint32
	nlink uint64
	ino   uint64
}

func idOf(info os.FileInfo) (fileID, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, false
	}
	return fileID{uid: st.Uid, nlink: uint64(st.Nlink), ino: uint64(st.Ino)}, true
}

// errNotOwned is returned for a file that fails the ownership checks.
var errNotOwned = errors.New("not a regular file of the expected owner")

// openOwned opens path without following a link (in its last component)
// and checks the open file with fstat: a regular file with a single link,
// owned by uid and, when private, that neither group nor others may write.
// The owner is checked on the opened file, so whatever the path pointed to
// meanwhile, what is read belongs to uid.
func openOwned(path string, uid uint32, private bool) (*os.File, os.FileInfo, uint64, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, 0, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, 0, err
	}
	id, ok := idOf(info)
	if !ok || !info.Mode().IsRegular() || id.nlink != 1 || id.uid != uid || (private && info.Mode().Perm()&0o022 != 0) {
		f.Close()
		return nil, nil, 0, fmt.Errorf("%s: %w", path, errNotOwned)
	}
	return f, info, id.ino, nil
}

// dirOwner returns the owner of a real directory (not a link) that
// neither group nor others may write to.
func dirOwner(path string) (uint32, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o022 != 0 {
		return 0, false
	}
	id, ok := idOf(info)
	return id.uid, ok
}
