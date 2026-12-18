package backup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

func newManager(t *testing.T) (*Manager, *time.Time) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)
	m := &Manager{Store: st, Dir: filepath.Join(t.TempDir(), DirName)}
	m.Now = func() time.Time { return now }
	return m, &now
}

func TestCreateListPrune(t *testing.T) {
	m, now := newManager(t)
	if list, err := m.List(); err != nil || len(list) != 0 {
		t.Fatalf("list = %v %v", list, err)
	}
	a, err := m.Create(t.Context())
	if err != nil || a.Name != "croncrow-20261218-030000.db" {
		t.Fatalf("create = %+v %v", a, err)
	}
	// Same second: the next name.
	b, err := m.Create(t.Context())
	if err != nil || b.Name != "croncrow-20261218-030001.db" {
		t.Fatalf("create = %+v %v", b, err)
	}
	*now = now.Add(time.Hour)
	if _, err := m.Create(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Other files are left alone and never listed.
	if err := os.WriteFile(filepath.Join(m.Dir, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(m.Dir, "croncrow-20261218-050000.db")); err != nil {
		t.Fatal(err)
	}
	list, _ := m.List()
	if len(list) != 3 || list[0].Name != "croncrow-20261218-040000.db" {
		t.Fatalf("list = %+v", list)
	}
	if _, err := m.Path("croncrow-20261218-050000.db"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("link served: %v", err)
	}
	for _, bad := range []string{"../croncrow.db", "notes.txt", "croncrow-2026121-030000.db"} {
		if _, err := m.Path(bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if err := m.Prune(2); err != nil {
		t.Fatal(err)
	}
	list, _ = m.List()
	if len(list) != 2 || list[1].Name != b.Name {
		t.Fatalf("after prune = %+v", list)
	}
	if _, err := os.Stat(filepath.Join(m.Dir, "notes.txt")); err != nil {
		t.Fatal("prune removed another file")
	}
	st, _ := os.Stat(m.Dir)
	if st.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode = %v", st.Mode())
	}
}

func TestTickFollowsTheInterval(t *testing.T) {
	m, now := newManager(t)
	m.Tick(t.Context(), 0, 3) // off
	if list, _ := m.List(); len(list) != 0 {
		t.Fatal("backup made while off")
	}
	m.Tick(t.Context(), 24*time.Hour, 3)
	m.Tick(t.Context(), 24*time.Hour, 3)
	if list, _ := m.List(); len(list) != 1 {
		t.Fatalf("list = %+v", list)
	}
	st := m.State(24 * time.Hour)
	if st.LastAt == nil || st.NextAt == nil || !st.NextAt.Equal(now.Add(24*time.Hour)) || st.LastError != "" {
		t.Fatalf("state = %+v", st)
	}
	for i := 0; i < 5; i++ {
		*now = now.Add(25 * time.Hour)
		m.Tick(t.Context(), 24*time.Hour, 3)
	}
	if list, _ := m.List(); len(list) != 3 {
		t.Fatalf("kept = %+v", list)
	}
	// A failure is retried an hour later, not at every tick.
	m.Dir = "/proc/croncrow-cannot-write"
	*now = now.Add(48 * time.Hour)
	m.Tick(t.Context(), 24*time.Hour, 3)
	if st := m.State(24 * time.Hour); st.LastError == "" || st.NextAt == nil || !st.NextAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("state after failure = %+v", st)
	}
}
