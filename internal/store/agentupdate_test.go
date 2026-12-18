package store

import (
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// A 0.4.0 database: hosts start with self-update off and no update; an
// update requested afterwards is delivered with its version, followed,
// and expires when its agent never asks for it.
func TestUpgradeFrom040AgentUpdate(t *testing.T) {
	dir := openV040(t)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	u, err := s.HostAgentUpdate(ctx, 5)
	if err != nil || u.SelfUpdate || u.Version != "" || u.InProgress() {
		t.Fatalf("upgraded host = %+v %v", u, err)
	}
	if _, err := s.HostAgentUpdate(ctx, 99); err != ErrNotFound {
		t.Fatalf("unknown host: %v", err)
	}
	// An old agent's heartbeat changes nothing.
	if err := s.RecordAgentUpdate(ctx, 5, protocol.HostInfo{AgentVersion: "0.4.0"}, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if in, err := s.PendingInstructions(ctx, 5); err != nil || len(in) != 0 {
		t.Fatalf("instructions = %+v %v", in, err)
	}

	if err := s.RecordAgentUpdate(ctx, 5, protocol.HostInfo{AgentVersion: "0.5.0", SelfUpdate: true}, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.RequestAgentUpdate(ctx, 5, "0.5.1", 1, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.RequestAgentUpdate(ctx, 5, "0.5.1", 1, time.Now()); err != ErrAgentUpdatePending {
		t.Fatalf("second request: %v", err)
	}
	in, err := s.PendingInstructions(ctx, 5)
	if err != nil || len(in) != 1 || in[0].Version != "0.5.1" || in[0].Type != protocol.InstructionSelfUpdate {
		t.Fatalf("instructions = %+v %v", in, err)
	}
	if err := s.RecordAgentUpdate(ctx, 5, protocol.HostInfo{AgentVersion: "0.5.0", SelfUpdate: true},
		&protocol.UpdateStatus{Version: "0.5.1", State: protocol.UpdateInstalling, Message: "replacing\x00 the binary"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.HostAgentUpdate(ctx, 5); !u.SelfUpdate || u.State != protocol.UpdateInstalling || u.Message != "replacing  the binary" ||
		u.RequestedBy != "admin@example.com" {
		t.Fatalf("installing = %+v", u)
	}
	// The admin who asked is deleted: the update stays.
	if _, err := s.DB.Exec(`DELETE FROM sessions`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`DELETE FROM users WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.HostAgentUpdate(ctx, 5); u.RequestedBy != "" || u.Version != "0.5.1" {
		t.Fatalf("after the user's deletion = %+v", u)
	}
	if err := s.RecordAgentUpdate(ctx, 5, protocol.HostInfo{AgentVersion: "v0.5.1", SelfUpdate: true}, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.HostAgentUpdate(ctx, 5); u.State != protocol.UpdateDone || u.InProgress() {
		t.Fatalf("done = %+v", u)
	}

	// Never fetched: expired and failed after 30 minutes.
	if err := s.RequestAgentUpdate(ctx, 5, "0.6.0", 2, time.Now().Add(-AgentUpdateTimeout-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if in, err := s.PendingInstructions(ctx, 5); err != nil || len(in) != 0 {
		t.Fatalf("expired instruction delivered: %+v %v", in, err)
	}
	if u, _ := s.HostAgentUpdate(ctx, 5); u.State != protocol.UpdateFailed || u.Message == "" {
		t.Fatalf("expired = %+v", u)
	}
}
