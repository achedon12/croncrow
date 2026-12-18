//go:build !windows

package agent

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/achedon12/croncrow/internal/protocol"
)

// The inbox is laid out per user: the parent directory belongs to root,
// with mode 1733 (anyone may create an entry, nobody may list it or touch
// the entries of others), and the wrapper running as uid U writes into
// inbox/<U>/, a directory U owns with mode 0700. Nobody but U (and root)
// can create a name inside it, so the daemon can remove anything it finds
// there without touching another user's data, and the owner of the
// directory is the user the results are charged to.

// Inbox scan limits.
const (
	inboxParentRemovals = 1000 // stray entries removed from the parent per cycle
	inboxScanPerUser    = 2 * inboxBacklogPerUser
)

// Own returns the calling user's inbox, inbox/<euid>, creating it with
// mode 0700. It refuses a directory that is a link, belongs to someone
// else or is open to others: another user may have created it first.
func (s *Spool) Own() (*Spool, error) {
	uid := os.Geteuid()
	dir := filepath.Join(s.Dir, strconv.Itoa(uid))
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !ownedDir(info, uint32(uid)) {
		return nil, errors.New("inbox directory " + dir + " is not a private directory of this user")
	}
	return &Spool{Dir: dir, MaxFiles: inboxBacklogPerUser, MaxBytes: s.MaxBytes}, nil
}

// ownedDir reports whether info is a real directory owned by uid that
// neither group nor others can write to.
func ownedDir(info os.FileInfo, uid uint32) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.IsDir() && info.Mode()&os.ModeSymlink == 0 && st.Uid == uid && info.Mode().Perm()&0o022 == 0
}

// inboxSource is a set of inbox files from one writer: a user directory,
// or (uid unknown until each file is read) the old flat layout. Every
// operation on its entries (stat, open, unlink) is relative to dir, a
// descriptor of the directory opened without following links and checked
// with fstat, kept open from the listing to the removal: a user who swaps
// their directory for a link meanwhile changes nothing.
type inboxSource struct {
	uid      uint32
	legacy   bool
	dir      *os.File
	maxBytes int64
	files    []SpoolFile
}

func (src *inboxSource) fd() int { return int(src.dir.Fd()) }

// read opens a file of the source without following links and reads it
// with the fstat checks of readBatch.
func (src *inboxSource) read(f SpoolFile) (protocol.EventsRequest, uint32, error) {
	fd, err := unix.Openat(src.fd(), filepath.Base(f.Path), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ELOOP) {
			return protocol.EventsRequest{}, 0, fmt.Errorf("%w: symlink", ErrBadSpoolFile)
		}
		return protocol.EventsRequest{}, 0, err
	}
	file := os.NewFile(uintptr(fd), f.Path)
	defer file.Close()
	return readBatch(file, src.maxBytes)
}

// remove unlinks a name of the source (a link itself, never its target).
func (src *inboxSource) remove(f SpoolFile) { _ = unix.Unlinkat(src.fd(), filepath.Base(f.Path), 0) }

// hardLinked reports whether a name of the source is a regular file with
// more than one link.
func (src *inboxSource) hardLinked(f SpoolFile) bool {
	var st unix.Stat_t
	if unix.Fstatat(src.fd(), filepath.Base(f.Path), &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return false
	}
	return st.Mode&unix.S_IFMT == unix.S_IFREG && st.Nlink > 1
}

func closeSources(sources []inboxSource) {
	for _, src := range sources {
		_ = src.dir.Close()
	}
}

// openDirAt opens name in the directory dirfd as a directory, without
// following links, and returns it with its fstat.
func openDirAt(dirfd int, name string) (*os.File, unix.Stat_t, error) {
	var st unix.Stat_t
	fd, err := unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, st, err
	}
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return nil, st, err
	}
	return os.NewFile(uintptr(fd), name), st, nil
}

// removeTreeAt removes name from dirfd: a file or link is unlinked, a
// directory is emptied through descriptors (never following links) and
// removed. budget bounds the entries visited, so a huge tree only costs a
// bounded amount of work per cycle (what is left goes next cycle).
func removeTreeAt(dirfd int, name string, depth int, budget *int) {
	*budget--
	if *budget < 0 {
		return
	}
	var st unix.Stat_t
	if unix.Fstatat(dirfd, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		_ = unix.Unlinkat(dirfd, name, 0)
		return
	}
	if depth > 0 {
		if d, _, err := openDirAt(dirfd, name); err == nil {
			for *budget > 0 {
				names, err := d.Readdirnames(256)
				for _, n := range names {
					removeTreeAt(int(d.Fd()), n, depth-1, budget)
				}
				if err != nil {
					break
				}
			}
			_ = d.Close()
		}
	}
	_ = unix.Unlinkat(dirfd, name, unix.AT_REMOVEDIR)
}

// inboxSources scans the inbox parent. User directories are opened
// relative to the parent without following links and checked with fstat;
// entries that are not a valid user directory are removed (or ignored when
// they are a user's own directory with loose permissions) and logged.
// Files of the old flat layout written before the daemon started are
// drained during the first 24 hours, with the per-file checks, then
// removed like any stray entry. The caller closes the sources.
func (a *Agent) inboxSources(log *slog.Logger) []inboxSource {
	parentPath := a.Inbox.Dir
	parent, err := os.OpenFile(parentPath, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil
	}
	pfd := int(parent.Fd())
	now := time.Now()
	if a.inboxSince.IsZero() {
		a.inboxSince = now
	}
	draining := now.Sub(a.inboxSince) < inboxMaxAge
	var sources []inboxSource
	legacy := inboxSource{legacy: true, dir: parent, maxBytes: a.Inbox.MaxBytes}
	removed, loose := 0, 0
	budget := inboxParentRemovals * 10
	for {
		names, err := parent.Readdirnames(256)
		for _, name := range names {
			var st unix.Stat_t
			if unix.Fstatat(pfd, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
				continue
			}
			mode := st.Mode & unix.S_IFMT
			if mode == unix.S_IFDIR {
				uid, perr := strconv.ParseUint(name, 10, 32)
				if perr == nil && strconv.FormatUint(uid, 10) == name && st.Uid == uint32(uid) {
					if src, ok := openUserInbox(pfd, name, uint32(uid), a.Inbox.MaxBytes); ok {
						sources = append(sources, src)
					} else {
						loose++ // the user's own directory, left alone
					}
					continue
				}
			} else if draining && mode == unix.S_IFREG && time.Unix(st.Mtim.Unix()).Before(a.inboxSince) && filepath.Ext(name) == spoolExt {
				legacy.files = append(legacy.files, SpoolFile{Path: filepath.Join(parentPath, name), ModTime: time.Unix(st.Mtim.Unix())})
				continue
			}
			// Not a valid entry: a directory named after another uid (it
			// would block that user's wrapper), a file, a link. Nobody's
			// data lives in the parent, so removing the name is safe.
			if removed < inboxParentRemovals {
				removeTreeAt(pfd, name, 8, &budget)
				removed++
			}
		}
		if err != nil {
			break
		}
	}
	if removed > 0 {
		log.Warn("removed stray entries from the inbox (only inbox/<uid> directories owned by that uid are used)", "dir", parentPath, "removed", removed)
	}
	if loose > 0 {
		log.Warn("ignoring inbox directories that others can write to (they must be mode 0700)", "dir", parentPath, "count", loose)
	}
	if len(legacy.files) > 0 {
		sort.Slice(legacy.files, func(i, j int) bool { return legacy.files[i].ModTime.Before(legacy.files[j].ModTime) })
		sources = append(sources, legacy)
	} else {
		_ = parent.Close()
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].uid < sources[j].uid })
	return sources
}

// openUserInbox opens <uid> relative to the parent's descriptor without
// following links, checks it with fstat and lists it. Entries that are not
// regular files of the user with a single link are removed: they are in
// the user's own directory. All entries count towards the user's backlog,
// and the oldest files beyond it are removed.
func openUserInbox(pfd int, name string, uid uint32, maxBytes int64) (inboxSource, bool) {
	dir, st, err := openDirAt(pfd, name)
	if err != nil {
		return inboxSource{}, false
	}
	if st.Uid != uid || st.Mode&0o022 != 0 {
		_ = dir.Close()
		return inboxSource{}, false
	}
	src := inboxSource{uid: uid, dir: dir, maxBytes: maxBytes}
	dfd := src.fd()
	seen := 0
	for {
		names, rerr := dir.Readdirnames(256)
		for _, n := range names {
			seen++
			if seen > inboxScanPerUser {
				_ = unix.Unlinkat(dfd, n, 0) // far beyond the backlog: drop unseen
				continue
			}
			var fst unix.Stat_t
			if unix.Fstatat(dfd, n, &fst, unix.AT_SYMLINK_NOFOLLOW) != nil {
				continue
			}
			mtime := time.Unix(fst.Mtim.Unix())
			if strings.HasPrefix(n, ".tmp-") && time.Since(mtime) < time.Minute {
				continue // being written
			}
			if fst.Mode&unix.S_IFMT != unix.S_IFREG || fst.Nlink != 1 || fst.Uid != uid || filepath.Ext(n) != spoolExt {
				_ = unix.Unlinkat(dfd, n, 0) // a link, someone else's file: only the name goes
				continue
			}
			src.files = append(src.files, SpoolFile{Path: filepath.Join(dir.Name(), n), ModTime: mtime, UID: uid})
		}
		if rerr != nil {
			break
		}
	}
	sort.Slice(src.files, func(i, j int) bool {
		if !src.files[i].ModTime.Equal(src.files[j].ModTime) {
			return src.files[i].ModTime.Before(src.files[j].ModTime)
		}
		return src.files[i].Path < src.files[j].Path
	})
	if drop := len(src.files) - inboxBacklogPerUser; drop > 0 {
		for _, f := range src.files[:drop] {
			src.remove(f)
		}
		src.files = src.files[drop:]
	}
	return src, true
}
