package agent

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/achedon12/croncrow/internal/journal"
)

// LogSource feeds new log entries to a tracker, at most max per call (0:
// no limit). Read returns a commit function that persists the position
// reached; call it once the resulting events are safely sent or spooled.
// more is true when it stopped at max with entries left.
type LogSource interface {
	Name() string
	Read(max int, fn func(journal.Entry)) (commit func() error, more bool, err error)
}

// maxLogLine bounds one syslog line; longer lines are skipped.
const maxLogLine = 64 * 1024

// journalIdentifiers are the syslog identifiers of cron-related programs.
var journalIdentifiers = []string{"CRON", "cron", "crond", "CROND", "run-parts", "anacron"}

// JournalSource follows the systemd journal with journalctl.
type JournalSource struct {
	StateDir string
	// Units returns the services whose runs are followed.
	Units func() []string
	// Since is used on first start, when no cursor is stored.
	Since string
	// Command builds the journalctl command; tests replace it.
	Command func(args []string) *exec.Cmd
}

// Name implements LogSource.
func (j *JournalSource) Name() string { return "journal" }

func (j *JournalSource) cursorPath() string { return filepath.Join(j.StateDir, "journal.cursor") }

// Args returns the journalctl arguments for the next read.
func (j *JournalSource) Args(cursor string) []string {
	args := []string{"-o", "json", "--no-pager", "--quiet"}
	if cursor != "" {
		args = append(args, "--after-cursor="+cursor)
	} else {
		since := j.Since
		if since == "" {
			since = "-24h"
		}
		args = append(args, "--since="+since)
	}
	var matches []string
	for _, id := range journalIdentifiers {
		matches = append(matches, "SYSLOG_IDENTIFIER="+id)
	}
	if j.Units != nil {
		for _, u := range j.Units() {
			if !safeUnitName(u) {
				continue
			}
			matches = append(matches, "UNIT="+u, "_SYSTEMD_UNIT="+u)
		}
	}
	for i, m := range matches {
		if i > 0 {
			args = append(args, "+")
		}
		args = append(args, m)
	}
	return args
}

func safeUnitName(u string) bool {
	if u == "" || strings.HasPrefix(u, "-") {
		return false
	}
	for _, r := range u {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("@._:-\\", r)) {
			return false
		}
	}
	return true
}

// Read implements LogSource.
func (j *JournalSource) Read(max int, fn func(journal.Entry)) (func() error, bool, error) {
	cursor := ""
	if b, err := os.ReadFile(j.cursorPath()); err == nil {
		cursor = strings.TrimSpace(string(b))
	}
	build := j.Command
	if build == nil {
		build = func(args []string) *exec.Cmd { return exec.Command("journalctl", args...) }
	}
	cmd := build(j.Args(cursor))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err := cmd.Start(); err != nil {
		return nil, false, err
	}
	last := cursor
	n, more := 0, false
	readErr := journal.ReadJournal(stdout, func(e journal.Entry) bool {
		if e.ID != "" {
			last = e.ID
		}
		fn(e)
		n++
		if max > 0 && n >= max && e.ID != "" {
			more = true
			return false
		}
		return true
	})
	if more {
		_ = cmd.Process.Kill() // the rest is read from the cursor next time
	}
	waitErr := cmd.Wait()
	if readErr != nil && !more {
		return nil, false, readErr
	}
	// journalctl exits 1 when the cursor is unknown (journal rotated or
	// vacuumed): start over from now.
	if waitErr != nil && !more && last == cursor {
		if cursor != "" {
			_ = os.Remove(j.cursorPath())
		}
		return nil, false, waitErr
	}
	return func() error {
		if last == "" || last == cursor {
			return nil
		}
		return writeFileAtomic(j.cursorPath(), []byte(last+"\n"), 0o600)
	}, more, nil
}

// SyslogFiles are read when the journal is not available.
var SyslogFiles = []string{"/var/log/syslog", "/var/log/cron", "/var/log/messages"}

// SyslogSource tails classic syslog files. Lines in these files cannot be
// authenticated (any local user can write them with logger), so the runs
// they produce are best effort.
type SyslogSource struct {
	Root     string
	StateDir string
	Files    []string
	Location *time.Location
	Now      func() time.Time
	// MaxAge skips lines older than this on first read.
	MaxAge time.Duration
}

type fileState struct {
	Inode  uint64 `json:"inode"`
	Offset int64  `json:"offset"`
}

// Name implements LogSource.
func (s *SyslogSource) Name() string { return "syslog" }

func (s *SyslogSource) statePath() string { return filepath.Join(s.StateDir, "syslog.state") }

// Read implements LogSource.
func (s *SyslogSource) Read(max int, fn func(journal.Entry)) (func() error, bool, error) {
	state := map[string]fileState{}
	if b, err := os.ReadFile(s.statePath()); err == nil {
		_ = json.Unmarshal(b, &state)
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	loc := s.Location
	if loc == nil {
		loc = time.Local
	}
	files := s.Files
	if files == nil {
		files = SyslogFiles
	}
	// Files not reached in this call keep their position.
	next := map[string]fileState{}
	for k, v := range state {
		next[k] = v
	}
	found, more, n := false, false, 0
	for _, name := range files {
		if more {
			if _, err := os.Lstat(filepath.Join(s.Root, name)); err == nil {
				found = true
			}
			continue
		}
		path := name
		if s.Root != "" && s.Root != "/" {
			path = filepath.Join(s.Root, name)
		}
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		found = true
		info, err := f.Stat()
		if err != nil {
			f.Close()
			continue
		}
		var inode uint64
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			inode = uint64(st.Ino)
		}
		prev, known := state[name]
		offset := int64(0)
		cutoff := time.Time{}
		if known && prev.Inode == inode && prev.Offset <= info.Size() {
			offset = prev.Offset
		} else if !known && s.MaxAge > 0 {
			cutoff = now().Add(-s.MaxAge)
		}
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			f.Close()
			continue
		}
		r := bufio.NewReaderSize(f, maxLogLine)
		pos := offset
		skipping := false // inside a line longer than maxLogLine
		for {
			if max > 0 && n >= max {
				more = true
				break
			}
			chunk, err := r.ReadSlice('\n')
			if errors.Is(err, bufio.ErrBufferFull) {
				pos += int64(len(chunk))
				skipping = true
				continue
			}
			if err != nil {
				break // keep partial lines for the next read
			}
			pos += int64(len(chunk))
			n++
			if skipping {
				skipping = false
				continue
			}
			e, ok := journal.ParseSyslogLine(strings.TrimRight(string(chunk), "\r\n"), now(), loc)
			if !ok || (!cutoff.IsZero() && e.Time.Before(cutoff)) {
				continue
			}
			fn(e)
		}
		f.Close()
		next[name] = fileState{Inode: inode, Offset: pos}
	}
	if !found {
		return nil, false, errors.New("no syslog file found")
	}
	return func() error {
		b, err := json.Marshal(next)
		if err != nil {
			return err
		}
		return writeFileAtomic(s.statePath(), b, 0o600)
	}, more, nil
}

// DetectLogSource prefers the journal and falls back to syslog files.
func DetectLogSource(stateDir string, units func() []string) LogSource {
	if _, err := exec.LookPath("journalctl"); err == nil {
		if _, err := os.Stat("/run/systemd/journal"); err == nil {
			return &JournalSource{StateDir: stateDir, Units: units}
		}
	}
	return &SyslogSource{StateDir: stateDir, MaxAge: 24 * time.Hour}
}
