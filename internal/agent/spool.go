package agent

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// Spool keeps event batches on disk until the server accepts them.
//
// The agent uses two spools under its state directory:
//   - outbox/ (0700): batches the daemon could not send.
//   - inbox/ (1733, like /tmp without listing): results written by
//     `croncrow-agent run` when it cannot reach the server itself, which is
//     always the case for jobs running as a non-root user (they cannot read
//     the API key). The daemon checks that each file's owner matches the
//     user of the job it reports on.
type Spool struct {
	Dir      string
	MaxFiles int
	MaxBytes int64 // per file, 0 for no limit
}

// SpoolFile is one queued batch.
type SpoolFile struct {
	Path    string
	ModTime time.Time
	// UID owns the entry when it was listed (lstat). Read checks the owner
	// again on the open file; this one only groups files by writer.
	UID uint32
	// Counted is true for a regular file with a single link when it was
	// listed: only those count towards their owner's backlog. A hard link
	// to another user's file must not be charged to (and trimmed from)
	// that user.
	Counted bool
}

const spoolExt = ".json"

// ErrBadSpoolFile marks a file that will never be readable (too large, not
// a regular file, a symlink, invalid JSON): callers delete it.
var ErrBadSpoolFile = errors.New("unusable spool file")

// Put writes a batch atomically.
func (s *Spool) Put(req protocol.EventsRequest) error {
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	name := fmt.Sprintf("%020d-%s%s", time.Now().UnixNano(), hex.EncodeToString(rnd[:]), spoolExt)
	tmp, err := os.CreateTemp(s.Dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(s.Dir, name)); err != nil {
		return err
	}
	s.trim()
	return nil
}

// Files lists queued batches, oldest first by modification time (file
// names are chosen by the writer and are not trusted for ordering).
// Symlinks and other non-regular entries are listed so that Read can
// reject them and the caller remove them; directories are skipped.
func (s *Spool) Files() ([]SpoolFile, error) {
	ents, err := os.ReadDir(s.Dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []SpoolFile
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), spoolExt) || strings.HasPrefix(e.Name(), ".") || e.IsDir() {
			continue
		}
		info, err := e.Info() // lstat
		if err != nil {
			continue
		}
		f := SpoolFile{Path: filepath.Join(s.Dir, e.Name()), ModTime: info.ModTime()}
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			f.UID = st.Uid
			f.Counted = info.Mode().IsRegular() && st.Nlink == 1
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ModTime.Equal(out[j].ModTime) {
			return out[i].ModTime.Before(out[j].ModTime)
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

// Len returns the number of queued batches.
func (s *Spool) Len() int {
	files, _ := s.Files()
	return len(files)
}

// Read loads a batch and returns the uid owning the file. The file is
// opened without following symlinks and its type, owner and size come
// from the open descriptor, so it cannot be swapped between the checks and
// the read.
func (s *Spool) Read(f SpoolFile) (protocol.EventsRequest, uint32, error) {
	var req protocol.EventsRequest
	fd, err := os.OpenFile(f.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return req, 0, fmt.Errorf("%w: symlink", ErrBadSpoolFile)
		}
		return req, 0, err
	}
	defer fd.Close()
	info, err := fd.Stat()
	if err != nil {
		return req, 0, err
	}
	if !info.Mode().IsRegular() {
		return req, 0, fmt.Errorf("%w: not a regular file", ErrBadSpoolFile)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return req, 0, fmt.Errorf("%w: no owner information", ErrBadSpoolFile)
	}
	if st.Nlink != 1 {
		// A hard link: its owner did not necessarily write it here.
		return req, 0, fmt.Errorf("%w: %d hard links", ErrBadSpoolFile, st.Nlink)
	}
	var r io.Reader = fd
	if s.MaxBytes > 0 {
		if info.Size() > s.MaxBytes {
			return req, st.Uid, fmt.Errorf("%w: too large", ErrBadSpoolFile)
		}
		r = io.LimitReader(fd, s.MaxBytes+1)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return req, st.Uid, err
	}
	if s.MaxBytes > 0 && int64(len(data)) > s.MaxBytes {
		return req, st.Uid, fmt.Errorf("%w: too large", ErrBadSpoolFile)
	}
	if err := json.Unmarshal(data, &req); err != nil {
		return req, st.Uid, fmt.Errorf("%w: %v", ErrBadSpoolFile, err)
	}
	return req, st.Uid, nil
}

// Verify reports whether f is still a regular file with a single link,
// owned by uid, checked with fstat on a descriptor opened without following
// symlinks. Callers verify a file before deleting it on its owner's behalf.
func (s *Spool) Verify(f SpoolFile, uid uint32) bool {
	fd, err := os.OpenFile(f.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer fd.Close()
	info, err := fd.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Nlink == 1 && st.Uid == uid
}

// Remove deletes a batch (a symlink itself, never its target).
func (s *Spool) Remove(f SpoolFile) { _ = os.Remove(f.Path) }

// trim drops the oldest batches beyond MaxFiles.
func (s *Spool) trim() {
	if s.MaxFiles <= 0 {
		return
	}
	files, err := s.Files()
	if err != nil {
		return
	}
	for len(files) > s.MaxFiles {
		s.Remove(files[0])
		files = files[1:]
	}
}
