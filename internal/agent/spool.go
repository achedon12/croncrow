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
//     the API key). Each user writes into inbox/<uid>/ (0700, see
//     inbox.go). The daemon checks that each file's owner matches the
//     user of the job it reports on.
type Spool struct {
	Dir      string
	MaxFiles int
	MaxBytes int64 // per file, 0 for no limit
	// MaxTotalBytes bounds the files together; the oldest go first.
	MaxTotalBytes int64
	// OnDrop, when set, is told how many batches trim removed.
	OnDrop func(n int)
}

// SpoolFile is one queued batch.
type SpoolFile struct {
	Path    string
	ModTime time.Time
	Size    int64
	// UID owns the entry when it was listed (lstat). Read checks the owner
	// again on the open file; this one only groups files by writer.
	UID uint32
}

const spoolExt = ".json"

// ErrBadSpoolFile marks a file that will never be readable (too large, not
// a regular file, a symlink, invalid JSON): callers delete it.
var ErrBadSpoolFile = errors.New("unusable spool file")

// ErrBatchTooLarge is returned for a single run larger than MaxBytes.
var ErrBatchTooLarge = errors.New("run too large for the spool")

// Put writes a batch atomically. A batch larger than MaxBytes is split
// into several files, so that Read never rejects what Put wrote.
func (s *Spool) Put(req protocol.EventsRequest) error {
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if s.MaxBytes > 0 && int64(len(data)) > s.MaxBytes {
		if len(req.Runs) < 2 {
			return ErrBatchTooLarge
		}
		half := len(req.Runs) / 2
		first, second := req, req
		first.Runs, second.Runs = req.Runs[:half], req.Runs[half:]
		if err := s.Put(first); err != nil {
			return err
		}
		return s.Put(second)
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
		f := SpoolFile{Path: filepath.Join(s.Dir, e.Name()), ModTime: info.ModTime(), Size: info.Size()}
		if st, ok := statOf(info); ok {
			f.UID = st.UID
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
	fd, err := openNoFollow(f.Path, os.O_RDONLY|syscall.O_NONBLOCK)
	if err != nil {
		if errors.Is(err, errLink) {
			return protocol.EventsRequest{}, 0, fmt.Errorf("%w: symlink", ErrBadSpoolFile)
		}
		return protocol.EventsRequest{}, 0, err
	}
	defer fd.Close()
	return readBatch(fd, s.MaxBytes)
}

// readBatch reads a batch from an open file, checking the file itself
// (fstat): a regular file with a single link, at most maxBytes long.
func readBatch(fd *os.File, maxBytes int64) (protocol.EventsRequest, uint32, error) {
	var req protocol.EventsRequest
	info, err := fd.Stat()
	if err != nil {
		return req, 0, err
	}
	if !info.Mode().IsRegular() {
		return req, 0, fmt.Errorf("%w: not a regular file", ErrBadSpoolFile)
	}
	st, ok := fileStatOf(fd, info)
	if err := checkSpoolStat(st, ok); err != nil {
		return req, 0, err
	}
	var r io.Reader = fd
	if maxBytes > 0 {
		if info.Size() > maxBytes {
			return req, st.UID, fmt.Errorf("%w: too large", ErrBadSpoolFile)
		}
		r = io.LimitReader(fd, maxBytes+1)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return req, st.UID, err
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return req, st.UID, fmt.Errorf("%w: too large", ErrBadSpoolFile)
	}
	if err := json.Unmarshal(data, &req); err != nil {
		return req, st.UID, fmt.Errorf("%w: %v", ErrBadSpoolFile, err)
	}
	return req, st.UID, nil
}

// checkSpoolStat refuses a spool file whose owner is not known (ok false:
// never trusted by default) or that has several hard links (its owner did
// not necessarily write it here).
func checkSpoolStat(st fileStat, ok bool) error {
	if !ok {
		return fmt.Errorf("%w: no owner information", ErrBadSpoolFile)
	}
	if st.Nlink != 1 {
		return fmt.Errorf("%w: %d hard links", ErrBadSpoolFile, st.Nlink)
	}
	return nil
}

// Remove deletes a batch (a symlink itself, never its target).
func (s *Spool) Remove(f SpoolFile) { _ = os.Remove(f.Path) }

// trim drops the oldest batches beyond MaxFiles and MaxTotalBytes.
func (s *Spool) trim() {
	if s.MaxFiles <= 0 && s.MaxTotalBytes <= 0 {
		return
	}
	files, err := s.Files()
	if err != nil {
		return
	}
	var total int64
	for _, f := range files {
		total += f.Size
	}
	dropped := 0
	for len(files) > 0 && (s.MaxFiles > 0 && len(files) > s.MaxFiles || s.MaxTotalBytes > 0 && total > s.MaxTotalBytes) {
		s.Remove(files[0])
		total -= files[0].Size
		files = files[1:]
		dropped++
	}
	if dropped > 0 && s.OnDrop != nil {
		s.OnDrop(dropped)
	}
}
