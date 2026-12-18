package agent

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"syscall"
	"time"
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
// or (uid unknown until each file is read) the old flat layout.
type inboxSource struct {
	uid    uint32
	legacy bool
	spool  *Spool
	files  []SpoolFile
}

// inboxSources scans the inbox parent. User directories are opened
// without following links and checked with fstat; entries that are not a
// valid user directory are removed (or ignored when they are a user's own
// directory with loose permissions) and logged. Files of the old flat
// layout written before the daemon started are drained during the first
// 24 hours, with the per-file checks, then removed like any stray entry.
func (a *Agent) inboxSources(log *slog.Logger) []inboxSource {
	parent := a.Inbox.Dir
	d, err := os.Open(parent)
	if err != nil {
		return nil
	}
	defer d.Close()
	now := time.Now()
	if a.inboxSince.IsZero() {
		a.inboxSince = now
	}
	draining := now.Sub(a.inboxSince) < inboxMaxAge
	var sources []inboxSource
	legacy := inboxSource{legacy: true, spool: a.Inbox}
	removed, loose := 0, 0
	for {
		names, err := d.Readdirnames(256)
		for _, name := range names {
			p := filepath.Join(parent, name)
			info, lerr := os.Lstat(p)
			if lerr != nil {
				continue
			}
			if info.IsDir() {
				uid, perr := strconv.ParseUint(name, 10, 32)
				st, _ := info.Sys().(*syscall.Stat_t)
				if perr == nil && strconv.FormatUint(uid, 10) == name && st != nil && st.Uid == uint32(uid) {
					if src, ok := openUserInbox(p, uint32(uid), a.Inbox.MaxBytes); ok {
						sources = append(sources, src)
					} else {
						loose++ // the user's own directory, left alone
					}
					continue
				}
			} else if draining && info.Mode().IsRegular() && info.ModTime().Before(a.inboxSince) && filepath.Ext(name) == spoolExt {
				legacy.files = append(legacy.files, SpoolFile{Path: p, ModTime: info.ModTime()})
				continue
			}
			// Not a valid entry: a directory named after another uid (it
			// would block that user's wrapper), a file, a link. Nobody's
			// data lives in the parent, so removing the name is safe.
			if removed < inboxParentRemovals {
				if info.IsDir() {
					_ = os.RemoveAll(p) // does not follow links
				} else {
					_ = os.Remove(p)
				}
				removed++
			}
		}
		if err != nil {
			break
		}
	}
	if removed > 0 {
		log.Warn("removed stray entries from the inbox (only inbox/<uid> directories owned by that uid are used)", "dir", parent, "removed", removed)
	}
	if loose > 0 {
		log.Warn("ignoring inbox directories that others can write to (they must be mode 0700)", "dir", parent, "count", loose)
	}
	if len(legacy.files) > 0 {
		sort.Slice(legacy.files, func(i, j int) bool { return legacy.files[i].ModTime.Before(legacy.files[j].ModTime) })
		sources = append(sources, legacy)
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].uid < sources[j].uid })
	return sources
}

// openUserInbox opens inbox/<uid> without following links, checks it with
// fstat and lists it. Entries that are not regular files of the user with
// a single link are removed: they are in the user's own directory. All
// entries count towards the user's backlog, and the oldest files beyond it
// are removed.
func openUserInbox(dir string, uid uint32, maxBytes int64) (inboxSource, bool) {
	src := inboxSource{uid: uid, spool: &Spool{Dir: dir, MaxBytes: maxBytes}}
	fd, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return src, false
	}
	defer fd.Close()
	info, err := fd.Stat()
	if err != nil || !ownedDir(info, uid) {
		return src, false
	}
	// Names are resolved through the directory path: it is the user's
	// own, and checked again on every file read (O_NOFOLLOW, fstat).
	seen := 0
	for {
		names, rerr := fd.Readdirnames(256)
		for _, name := range names {
			p := filepath.Join(dir, name)
			seen++
			if seen > inboxScanPerUser {
				_ = os.Remove(p) // far beyond the backlog: drop unseen
				continue
			}
			fi, err := os.Lstat(p)
			if err != nil {
				continue
			}
			if len(name) > 5 && name[:5] == ".tmp-" && time.Since(fi.ModTime()) < time.Minute {
				continue // being written
			}
			st, _ := fi.Sys().(*syscall.Stat_t)
			if !fi.Mode().IsRegular() || st == nil || st.Nlink != 1 || st.Uid != uid || filepath.Ext(name) != spoolExt {
				_ = os.Remove(p) // a link, a directory, someone else's file: only the name goes
				continue
			}
			src.files = append(src.files, SpoolFile{Path: p, ModTime: fi.ModTime(), UID: uid})
		}
		if rerr != nil {
			if rerr != io.EOF {
				return src, true
			}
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
			_ = os.Remove(f.Path)
		}
		src.files = src.files[drop:]
	}
	return src, true
}
