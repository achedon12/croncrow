package agent

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/achedon12/croncrow/internal/discovery"
)

// CrontabTool reads and installs per-user crontabs with crontab(1), so
// the cron daemon notices the change and the spool keeps its format.
type CrontabTool interface {
	List(user string) (string, error)
	Install(user, content string) error
}

// SystemCrontab runs the real crontab command.
type SystemCrontab struct{}

// List returns `crontab -u user -l`.
func (SystemCrontab) List(user string) (string, error) {
	out, err := exec.Command("crontab", "-u", user, "-l").Output()
	return string(out), err
}

// Install pipes content to `crontab -u user -`.
func (SystemCrontab) Install(user, content string) error {
	cmd := exec.Command("crontab", "-u", user, "-")
	cmd.Stdin = strings.NewReader(content)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("crontab -u %s -: %v: %s", user, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// Editor switches full tracking on and off for a single crontab line.
type Editor struct {
	Root     string // filesystem root, "/" in production
	StateDir string // backups go to StateDir/backups
	Binary   string // absolute path of croncrow-agent
	Crontab  CrontabTool
	Now      func() time.Time
	// Options is the crontab dialect, the discoverer's.
	Options discovery.ParseOptions

	beforeWrite func() // tests: runs just before the concurrent-change check
}

// ErrCrontabChanged is returned when a crontab changed between the agent
// reading it and writing it back: nothing is written.
var ErrCrontabChanged = errors.New("the crontab was changed by someone else meanwhile: nothing written, try again")

// ErrJobNotFound is returned when no crontab line has the requested key.
var ErrJobNotFound = errors.New("no crontab line matches this job (it may have changed since the last inventory)")

func (ed *Editor) path(p string) string {
	if ed.Root == "" || ed.Root == "/" {
		return p
	}
	return filepath.Join(ed.Root, p)
}

type crontabSource struct {
	path   string // as reported in the inventory
	system bool
	user   string // spool owner, empty for /etc files
}

func (ed *Editor) sources() []crontabSource {
	out := []crontabSource{{path: discovery.SystemCrontab, system: true}}
	for _, dir := range discovery.CronDDirs {
		if ents, err := os.ReadDir(ed.path(dir)); err == nil {
			for _, e := range ents {
				if e.Type().IsRegular() {
					out = append(out, crontabSource{path: dir + "/" + e.Name(), system: true})
				}
			}
		}
	}
	for _, dir := range discovery.SpoolDirs {
		if ents, err := os.ReadDir(ed.path(dir)); err == nil {
			for _, e := range ents {
				if e.Type().IsRegular() && !strings.HasPrefix(e.Name(), ".") {
					out = append(out, crontabSource{path: dir + "/" + e.Name(), user: e.Name()})
				}
			}
		}
	}
	return out
}

// SetTracking finds the line whose locally computed key equals jobKey and
// wraps or unwraps it. The key sent by the server is only ever compared
// with keys the agent computed itself: no command text or key coming from
// the server is written to a crontab.
func (ed *Editor) SetTracking(jobKey string, enable bool) error {
	if !discovery.ValidKey(jobKey) {
		return fmt.Errorf("invalid job key")
	}
	// Find the line in the files themselves, without running crontab(1)
	// for every user: only the crontab that holds the line is read with
	// it, and the line looked up again in what it returns.
	for _, src := range ed.sources() {
		b, err := readNoFollow(ed.path(src.path), maxCrontabSize)
		if err != nil {
			continue
		}
		if _, ok := ed.findKey(string(b), src, jobKey); !ok {
			continue
		}
		content := string(b)
		if src.user != "" && ed.Crontab != nil {
			if content, err = ed.Crontab.List(src.user); err != nil {
				return fmt.Errorf("crontab -u %s -l: %w", src.user, err)
			}
		}
		e, ok := ed.findKey(content, src, jobKey)
		if !ok {
			return ErrJobNotFound
		}
		return ed.apply(src, content, e, jobKey, enable)
	}
	return ErrJobNotFound
}

// maxCrontabSize bounds what the agent reads of one crontab file.
const maxCrontabSize = 1 << 20

func (ed *Editor) findKey(content string, src crontabSource, key string) (discovery.Entry, bool) {
	entries := discovery.ParseCrontabWith(content, src.system, src.user, ed.Options)
	for i := range entries {
		if discovery.KeyForEntry(src.path, entries, i) == key {
			return entries[i], true
		}
	}
	return discovery.Entry{}, false
}

// readNoFollow reads a regular file without following a link, at most max
// bytes.
func readNoFollow(path string, max int64) ([]byte, error) {
	f, err := openNoFollow(path, os.O_RDONLY|syscall.O_NONBLOCK)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New(path + " is not a regular file")
	}
	if info.Size() > max {
		return nil, errors.New(path + " is too large")
	}
	return io.ReadAll(io.LimitReader(f, max))
}

func (ed *Editor) apply(src crontabSource, content string, e discovery.Entry, key string, enable bool) error {
	tracked := discovery.TrackedWithKey(e, key)
	if enable && tracked || !enable && !e.Tracked {
		return nil // already in the requested state
	}
	var newCmd string
	if enable {
		// A line wrapped with a wrong key is wrapped again, correctly.
		w, err := discovery.WrapShell(e.EffectiveCommand(), ed.Binary, key, e.Shell)
		if err != nil {
			return err
		}
		newCmd = w
	} else {
		newCmd = e.Inner
	}
	idx := strings.LastIndex(e.Raw, e.Command)
	if idx < 0 {
		return errors.New("could not locate the command in its line")
	}
	newLine := e.Raw[:idx] + newCmd + e.Raw[idx+len(e.Command):]

	lines := strings.Split(content, "\n")
	if e.Line < 1 || e.Line > len(lines) || lines[e.Line-1] != e.Raw {
		return errors.New("crontab changed while editing")
	}
	lines[e.Line-1] = newLine
	updated := strings.Join(lines, "\n")

	// Check the result before writing it.
	check := discovery.ParseCrontabWith(updated, src.system, src.user, ed.Options)
	ok := false
	for _, c := range check {
		if c.Line == e.Line && c.Tracked == enable && c.EffectiveCommand() == e.EffectiveCommand() && (!enable || c.TrackedKey == key) {
			ok = true
		}
	}
	if !ok {
		return errors.New("refusing to write: the edited line does not parse back as expected")
	}

	if err := ed.backup(src.path, content); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	if ed.beforeWrite != nil {
		ed.beforeWrite()
	}
	// Someone (crontab -e, a deployment) may have changed the crontab since
	// it was read: never overwrite their change with an older copy.
	var current string
	if src.user != "" && ed.Crontab != nil {
		c, err := ed.Crontab.List(src.user)
		if err != nil {
			return fmt.Errorf("crontab -u %s -l: %w", src.user, err)
		}
		current = c
	} else {
		b, err := readNoFollow(ed.path(src.path), maxCrontabSize)
		if err != nil {
			return err
		}
		current = string(b)
	}
	if current != content {
		return ErrCrontabChanged
	}
	if src.user != "" && ed.Crontab != nil {
		return ed.Crontab.Install(src.user, updated)
	}
	return replaceFile(ed.path(src.path), []byte(updated))
}

// backupsPerSource is how many backups are kept for one crontab.
const backupsPerSource = 10

// backup saves content before an edit, unless the newest backup of that
// crontab already holds it, and keeps the backupsPerSource newest ones.
func (ed *Editor) backup(source, content string) error {
	dir := filepath.Join(ed.StateDir, "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	now := time.Now
	if ed.Now != nil {
		now = ed.Now
	}
	prefix := strings.ReplaceAll(strings.TrimPrefix(source, "/"), "/", "_") + "."
	var mine []string
	if ents, err := os.ReadDir(dir); err == nil {
		for _, e := range ents {
			// Names end with a fixed-width UTC time: they sort by age.
			if rest, ok := strings.CutPrefix(e.Name(), prefix); ok && len(rest) == len("20060102T150405.000000000Z") && e.Type().IsRegular() {
				mine = append(mine, e.Name())
			}
		}
	}
	sort.Strings(mine)
	if n := len(mine); n > 0 {
		if last, err := readNoFollow(filepath.Join(dir, mine[n-1]), maxCrontabSize); err == nil && string(last) == content {
			return nil // unchanged since the last backup
		}
	}
	name := prefix + now().UTC().Format("20060102T150405.000000000Z")
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		return err
	}
	mine = append(mine, name)
	for len(mine) > backupsPerSource {
		_ = os.Remove(filepath.Join(dir, mine[0]))
		mine = mine[1:]
	}
	return nil
}

// replaceFile writes data atomically, keeping mode and ownership. Cron
// notices the new modification time and reloads the file by itself.
func replaceFile(path string, data []byte) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(path, data, info.Mode().Perm()); err != nil {
		// Under the hardened service unit only the crontab files are
		// writable, not /etc itself: no temporary file next to
		// /etc/crontab. Rewrite it in place then.
		if !errors.Is(err, syscall.EROFS) && !errors.Is(err, syscall.EACCES) && !errors.Is(err, syscall.EPERM) {
			return err
		}
		return writeInPlace(path, data)
	}
	if st, ok := statOf(info); ok && os.Geteuid() == 0 {
		_ = os.Chown(path, int(st.UID), int(st.GID))
	}
	return nil
}

// writeInPlace overwrites an existing regular file without following a
// link, keeping its inode, mode and owner.
func writeInPlace(path string, data []byte) error {
	f, err := openNoFollow(path, os.O_WRONLY)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New(path + " is not a regular file")
	}
	if err == nil {
		_, err = f.WriteAt(data, 0)
	}
	if err == nil {
		err = f.Truncate(int64(len(data)))
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
