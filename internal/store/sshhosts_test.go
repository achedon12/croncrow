package store

import (
	"errors"
	"testing"
	"time"
)

// TestUpgradeFrom040SSH upgrades a 0.4.0 database: its agent host stays
// an agent host, and SSH hosts can be added next to it.
func TestUpgradeFrom040SSH(t *testing.T) {
	s, err := Open(openV040(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM ssh_hosts`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("ssh_hosts: %d %v", n, err)
	}
	if h, err := s.HostByID(ctx, 5); err != nil || h.SSH || h.Hostname != "db-1" {
		t.Fatalf("agent host = %+v %v", h, err)
	}

	h, err := s.CreateSSHHost(ctx, &SSHHost{Address: "192.0.2.7", Port: 2222, Username: "croncrow", PrivateKey: []byte{1, 2, 3},
		PublicKey: "ssh-ed25519 AAAA croncrow", KeyFingerprint: "SHA256:abc", KeyType: "ssh-ed25519", IntervalSeconds: 120})
	if err != nil {
		t.Fatal(err)
	}
	if h.Hostname != "192.0.2.7" || h.Port != 2222 || !h.Offline || h.HostKey != "" || h.LastPollAt != nil || string(h.PrivateKey) != "\x01\x02\x03" {
		t.Fatalf("created = %+v", h)
	}
	host, err := s.HostByID(ctx, h.ID)
	if err != nil || !host.SSH || host.AllowRunNow || host.AllowCrontabEdits || host.HeartbeatInterval != 120 {
		t.Fatalf("its host = %+v %v", host, err)
	}
	// No agent key leads to it.
	var keyHash string
	if err := s.DB.QueryRow(`SELECT api_key_hash FROM hosts WHERE id = ?`, h.ID).Scan(&keyHash); err != nil || len(keyHash) < 20 || keyHash[:4] != "ssh:" {
		t.Fatalf("api key hash %q %v", keyHash, err)
	}
	if n, _ := s.CountSSHHosts(ctx); n != 1 {
		t.Fatalf("count = %d", n)
	}
	// Not offline-checked before its first poll.
	if stale, _ := s.StaleHosts(ctx, time.Now().Add(time.Hour)); len(stale) != 1 || stale[0].ID != 5 {
		t.Fatalf("stale = %+v", stale)
	}

	// Host keys: pending, confirmed, changed.
	if err := s.SetSSHPendingHostKey(ctx, h.ID, "SHA256:one", false); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmSSHHostKey(ctx, h.ID, "SHA256:two"); !errors.Is(err, ErrHostKeyMismatch) {
		t.Fatalf("wrong confirmation: %v", err)
	}
	if err := s.ConfirmSSHHostKey(ctx, h.ID, "SHA256:one"); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmSSHHostKey(ctx, h.ID, "SHA256:one"); !errors.Is(err, ErrHostKeyMismatch) {
		t.Fatalf("confirmed twice: %v", err)
	}
	if err := s.SetSSHPendingHostKey(ctx, h.ID, "SHA256:new", true); err != nil {
		t.Fatal(err)
	}
	h, _ = s.SSHHostByID(ctx, h.ID)
	if h.HostKey != "SHA256:one" || h.PendingHostKey != "SHA256:new" || !h.HostKeyChanged {
		t.Fatalf("changed = %+v", h)
	}

	// Polls.
	at := time.Now().Truncate(time.Second)
	if err := s.RecordSSHPoll(ctx, h.ID, at, 1500*time.Millisecond, "", "journal: no access"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordSSHPoll(ctx, h.ID, at.Add(time.Minute), time.Second, "connection refused", ""); err != nil {
		t.Fatal(err)
	}
	h, _ = s.SSHHostByID(ctx, h.ID)
	if !h.LastSuccessAt.Equal(at) || !h.LastPollAt.Equal(at.Add(time.Minute)) || h.LastError != "connection refused" ||
		h.LastWarning != "journal: no access" || *h.LastDurationMs != 1000 {
		t.Fatalf("polls = %+v", h)
	}

	// Same address: the key stays; another port: it is forgotten.
	h.Username, h.IntervalSeconds = "monitor", 600
	if err := s.UpdateSSHHost(ctx, h); err != nil {
		t.Fatal(err)
	}
	if h, _ = s.SSHHostByID(ctx, h.ID); h.HostKey != "SHA256:one" || h.Username != "monitor" {
		t.Fatalf("updated = %+v", h)
	}
	h.Port = 22
	if err := s.UpdateSSHHost(ctx, h); err != nil {
		t.Fatal(err)
	}
	if h, _ = s.SSHHostByID(ctx, h.ID); h.HostKey != "" || h.PendingHostKey != "" || h.HostKeyChanged {
		t.Fatalf("moved = %+v", h)
	}
	if host, _ := s.HostByID(ctx, h.ID); host.HeartbeatInterval != 600 {
		t.Fatalf("interval not on the host: %d", host.HeartbeatInterval)
	}
	if err := s.UpdateSSHHost(ctx, &SSHHost{ID: 999}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update unknown: %v", err)
	}

	// Deleting the host deletes its SSH row.
	if err := s.DeleteHost(ctx, h.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SSHHostByID(ctx, h.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	if all, err := s.SSHHosts(ctx); err != nil || len(all) != 0 {
		t.Fatalf("list = %+v %v", all, err)
	}
}
