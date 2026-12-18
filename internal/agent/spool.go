package agent

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	Path string
	UID  uint32
	Size int64
}

const spoolExt = ".json"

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

// Files lists queued batches, oldest first.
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
		if !strings.HasSuffix(e.Name(), spoolExt) || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		f := SpoolFile{Path: filepath.Join(s.Dir, e.Name()), Size: info.Size()}
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			f.UID = st.Uid
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// Len returns the number of queued batches.
func (s *Spool) Len() int {
	files, _ := s.Files()
	return len(files)
}

// Read loads a batch.
func (s *Spool) Read(f SpoolFile) (protocol.EventsRequest, error) {
	var req protocol.EventsRequest
	if s.MaxBytes > 0 && f.Size > s.MaxBytes {
		return req, errors.New("spool file too large")
	}
	data, err := os.ReadFile(f.Path)
	if err != nil {
		return req, err
	}
	err = json.Unmarshal(data, &req)
	return req, err
}

// Remove deletes a batch.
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
