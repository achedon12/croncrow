package agent

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
}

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
	if ents, err := os.ReadDir(ed.path(discovery.CronD)); err == nil {
		for _, e := range ents {
			if e.Type().IsRegular() {
				out = append(out, crontabSource{path: discovery.CronD + "/" + e.Name(), system: true})
			}
		}
	}
	for _, dir := range []string{discovery.DebianSpool, discovery.RedHatSpool, discovery.BusyboxSpool} {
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
	for _, src := range ed.sources() {
		content, err := ed.read(src)
		if err != nil {
			continue
		}
		entries := discovery.ParseCrontab(content, src.system, src.user)
		for i := range entries {
			if discovery.KeyForEntry(src.path, entries, i) != jobKey {
				continue
			}
			return ed.apply(src, content, entries[i], jobKey, enable)
		}
	}
	return ErrJobNotFound
}

func (ed *Editor) read(src crontabSource) (string, error) {
	if src.user != "" && ed.Crontab != nil {
		return ed.Crontab.List(src.user)
	}
	b, err := os.ReadFile(ed.path(src.path))
	return string(b), err
}

func (ed *Editor) apply(src crontabSource, content string, e discovery.Entry, key string, enable bool) error {
	tracked := discovery.TrackedWithKey(e, key)
	if enable && tracked || !enable && !e.Tracked {
		return nil // already in the requested state
	}
	var newCmd string
	if enable {
		// A line wrapped with a wrong key is wrapped again, correctly.
		w, err := discovery.Wrap(e.EffectiveCommand(), ed.Binary, key)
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
	check := discovery.ParseCrontab(updated, src.system, src.user)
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
	if src.user != "" && ed.Crontab != nil {
		return ed.Crontab.Install(src.user, updated)
	}
	return replaceFile(ed.path(src.path), []byte(updated))
}

func (ed *Editor) backup(source, content string) error {
	dir := filepath.Join(ed.StateDir, "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	now := time.Now
	if ed.Now != nil {
		now = ed.Now
	}
	name := strings.ReplaceAll(strings.TrimPrefix(source, "/"), "/", "_") + "." + now().UTC().Format("20060102T150405.000000000Z")
	return os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600)
}

// replaceFile writes data atomically, keeping mode and ownership. Cron
// notices the new modification time and reloads the file by itself.
func replaceFile(path string, data []byte) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(path, data, info.Mode().Perm()); err != nil {
		return err
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && os.Geteuid() == 0 {
		_ = os.Chown(path, int(st.Uid), int(st.Gid))
	}
	return nil
}
