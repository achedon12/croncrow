// Package backup makes online copies of the server's SQLite database in
// the data directory, on a schedule and on demand, and keeps the newest
// ones.
package backup

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// DirName is the folder of the backups, in the data directory.
const DirName = "backups"

// Bounds of the settings.
const (
	MaxIntervalHours = 24 * 7
	MaxKeep          = 100
)

// nameFormat matches the file names made by Create, the only ones listed,
// served or deleted.
var nameFormat = regexp.MustCompile(`^croncrow-[0-9]{8}-[0-9]{6}\.db$`)

// ErrNotFound is returned for a name that is not a backup.
var ErrNotFound = errors.New("backup not found")

// ErrBusy is returned while another backup is being written.
var ErrBusy = errors.New("a backup is already being made")

// Info describes a backup file.
type Info struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

// Manager makes and keeps the backups.
type Manager struct {
	Store *store.Store
	// Dir is where backups go (<data dir>/backups).
	Dir string
	Log *slog.Logger
	// Now is replaceable in tests.
	Now func() time.Time

	mu      sync.Mutex
	running bool
	lastErr error
	lastAt  time.Time
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) log() *slog.Logger {
	if m.Log != nil {
		return m.Log
	}
	return slog.Default()
}

// ValidName reports whether name is the name of a backup file.
func ValidName(name string) bool { return nameFormat.MatchString(name) }

// Create writes a new backup and returns it. The copy is made with VACUUM
// INTO, consistent while the server keeps running, into a file only the
// server's user can read (it holds every secret of the server).
func (m *Manager) Create(ctx context.Context) (Info, error) {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return Info{}, ErrBusy
	}
	m.running = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.running = false
		m.mu.Unlock()
	}()
	info, err := m.create(ctx)
	m.mu.Lock()
	m.lastErr, m.lastAt = err, m.now()
	m.mu.Unlock()
	return info, err
}

func (m *Manager) create(ctx context.Context) (Info, error) {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return Info{}, err
	}
	now := m.now().UTC()
	name := "croncrow-" + now.Format("20060102-150405") + ".db"
	for i := 0; i < 5; i++ {
		if _, err := os.Stat(filepath.Join(m.Dir, name)); errors.Is(err, os.ErrNotExist) {
			break
		}
		// Two backups in the same second: take the next one.
		now = now.Add(time.Second)
		name = "croncrow-" + now.Format("20060102-150405") + ".db"
	}
	final := filepath.Join(m.Dir, name)
	tmp := filepath.Join(m.Dir, "."+name+".tmp")
	_ = os.Remove(tmp)
	// VACUUM INTO writes into an empty file: make it first, private.
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Info{}, err
	}
	_ = f.Close()
	if err := m.Store.BackupTo(ctx, tmp); err != nil {
		_ = os.Remove(tmp)
		return Info{}, fmt.Errorf("backup: %w", err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return Info{}, err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return Info{}, err
	}
	st, err := os.Stat(final)
	if err != nil {
		return Info{}, err
	}
	m.log().Info("backup written", "file", name, "bytes", st.Size())
	return Info{Name: name, Size: st.Size(), CreatedAt: now}, nil
}

// List returns the backups, newest first.
func (m *Manager) List() ([]Info, error) {
	entries, err := os.ReadDir(m.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return []Info{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Info{}
	for _, e := range entries {
		if !e.Type().IsRegular() || !ValidName(e.Name()) {
			continue
		}
		st, err := e.Info()
		if err != nil {
			continue
		}
		at, err := time.Parse("20060102-150405", e.Name()[len("croncrow-"):len(e.Name())-len(".db")])
		if err != nil {
			continue
		}
		out = append(out, Info{Name: e.Name(), Size: st.Size(), CreatedAt: at.UTC()})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name > out[b].Name })
	return out, nil
}

// Path returns the file of a backup, or ErrNotFound.
func (m *Manager) Path(name string) (string, error) {
	if !ValidName(name) {
		return "", ErrNotFound
	}
	p := filepath.Join(m.Dir, name)
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() {
		return "", ErrNotFound
	}
	return p, nil
}

// Delete removes a backup.
func (m *Manager) Delete(name string) error {
	p, err := m.Path(name)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

// Prune keeps the keep newest backups and deletes the others.
func (m *Manager) Prune(keep int) error {
	if keep < 1 {
		keep = 1
	}
	list, err := m.List()
	if err != nil {
		return err
	}
	for i := keep; i < len(list); i++ {
		if err := os.Remove(filepath.Join(m.Dir, list[i].Name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		m.log().Info("old backup deleted", "file", list[i].Name)
	}
	return nil
}

// Status is what the settings page shows about the schedule.
type Status struct {
	LastAt    *time.Time
	LastError string
	NextAt    *time.Time
}

// Tick makes the scheduled backup when it is due: every interval since
// the newest backup (0: never), keeping keep of them. A failure is logged
// and tried again an hour later at the earliest.
func (m *Manager) Tick(ctx context.Context, interval time.Duration, keep int) {
	if interval <= 0 {
		return
	}
	next, err := m.next(interval)
	if err != nil {
		m.log().Error("backups", "err", err)
		return
	}
	if m.now().Before(next) {
		return
	}
	if _, err := m.Create(ctx); err != nil {
		if !errors.Is(err, ErrBusy) {
			m.log().Error("scheduled backup failed", "err", err)
		}
		return
	}
	if err := m.Prune(keep); err != nil {
		m.log().Error("backup retention", "err", err)
	}
}

// next is when the next scheduled backup is due.
func (m *Manager) next(interval time.Duration) (time.Time, error) {
	list, err := m.List()
	if err != nil {
		return time.Time{}, err
	}
	var next time.Time
	if len(list) > 0 {
		next = list[0].CreatedAt.Add(interval)
	}
	m.mu.Lock()
	failed, at := m.lastErr != nil, m.lastAt
	m.mu.Unlock()
	if failed && at.Add(time.Hour).After(next) {
		next = at.Add(time.Hour)
	}
	return next, nil
}

// State returns the latest backup, the latest error and the next one due.
func (m *Manager) State(interval time.Duration) Status {
	var st Status
	if list, err := m.List(); err == nil && len(list) > 0 {
		t := list[0].CreatedAt
		st.LastAt = &t
	}
	m.mu.Lock()
	if m.lastErr != nil {
		st.LastError = "the last backup failed (see the server log)"
	}
	m.mu.Unlock()
	if interval > 0 {
		if next, err := m.next(interval); err == nil {
			if next.IsZero() || next.Before(m.now()) {
				next = m.now()
			}
			n := next.UTC()
			st.NextAt = &n
		}
	}
	return st
}
