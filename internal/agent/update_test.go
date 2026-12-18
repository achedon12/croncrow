package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/selfupdate"
)

func TestConfigSelfUpdateAndTaskScheduler(t *testing.T) {
	cfg, err := ParseConfig("server_url: https://c.example.com\nself_update: true\ntask_scheduler:\n  include: ['\\Microsoft\\Windows\\Backup\\']\n  exclude: '\\Vendor\\'\n")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.SelfUpdate || len(cfg.TaskScheduler.Include) != 1 || cfg.TaskScheduler.Include[0] != `\Microsoft\Windows\Backup\` ||
		len(cfg.TaskScheduler.Exclude) != 1 || cfg.TaskScheduler.Exclude[0] != `\Vendor\` {
		t.Fatalf("cfg = %+v", cfg)
	}
	def, _ := ParseConfig("server_url: https://c.example.com\n")
	if def.SelfUpdate || len(def.TaskScheduler.Exclude) != 1 || def.TaskScheduler.Exclude[0] != `\Microsoft\` {
		t.Fatalf("defaults = %+v", def)
	}
	if !strings.Contains(def.Marshal(), "self_update: false") {
		t.Error("self_update not written")
	}
	back, err := ParseConfig(cfg.Marshal())
	if err != nil || !back.SelfUpdate {
		t.Fatalf("round trip: %+v %v", back, err)
	}
	if _, err := ParseConfig("server_url: https://c.example.com\ntask_scheduler:\n  exclude: \"it's\"\n"); err == nil {
		t.Error("a quote in a pattern accepted")
	}
	if got := quotedList([]string{`\A\`, `\B*`}); got != `['\A\', '\B*']` {
		t.Errorf("quotedList = %s", got)
	}
}

func TestSelfUpdateInstruction(t *testing.T) {
	a := &Agent{Config: &Config{}}
	in := protocol.Instruction{ID: 1, Type: protocol.InstructionSelfUpdate, Version: "9.9.9"}
	if res := a.Apply(in); res.OK || !strings.Contains(res.Error, "self_update: false") {
		t.Errorf("disabled: %+v", res)
	}
	a.Config.SelfUpdate = true
	if res := a.Apply(in); res.OK || !strings.Contains(res.Error, "not available") {
		t.Errorf("no updater: %+v", res)
	}
	dir := t.TempDir()
	a.Updater = &selfupdate.Updater{Exe: filepath.Join(dir, "croncrow-agent"), StateDir: dir, Current: "0.4.0",
		Refuse: "the agent does not update itself in cluster mode"}
	if res := a.Apply(protocol.Instruction{Type: protocol.InstructionSelfUpdate, Version: "../9"}); res.OK || res.Error != "invalid version" {
		t.Errorf("bad version: %+v", res)
	}
	if res := a.Apply(in); res.OK || !strings.Contains(res.Error, "cluster mode") {
		t.Errorf("refused: %+v", res)
	}
	if st := a.Updater.Status(); st == nil || st.State != protocol.UpdateFailed || st.Version != "9.9.9" {
		t.Errorf("status = %+v", st)
	}
}

func TestHeartbeatReportsSelfUpdate(t *testing.T) {
	var mu sync.Mutex
	var beats []protocol.HeartbeatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/heartbeat") {
			var hb protocol.HeartbeatRequest
			_ = json.NewDecoder(r.Body).Decode(&hb)
			mu.Lock()
			beats = append(beats, hb)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(protocol.HeartbeatResponse{})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	dir := t.TempDir()
	if err := PrepareStateDir(dir); err != nil {
		t.Fatal(err)
	}
	outbox, inbox := NewSpools(dir)
	u := &selfupdate.Updater{Exe: filepath.Join(dir, "croncrow-agent"), StateDir: dir, Current: "0.4.0", Refuse: "refused"}
	_ = u.Start("0.5.0") // fails at once: a finished update to report
	a := &Agent{Config: &Config{SelfUpdate: true, Hostname: "win-1"}, Client: NewClient(srv.URL, "k"), Outbox: outbox, Inbox: inbox, Updater: u,
		Host: func() protocol.HostInfo { return protocol.HostInfo{Hostname: "win-1"} }}
	a.Cycle(context.Background())
	a.Cycle(context.Background())
	mu.Lock()
	defer mu.Unlock()
	if len(beats) != 2 || !beats[0].Host.SelfUpdate {
		t.Fatalf("beats = %+v", beats)
	}
	if st := beats[0].Update; st == nil || st.State != protocol.UpdateFailed || st.Message != "refused" {
		t.Errorf("first heartbeat update = %+v", st)
	}
	if beats[1].Update != nil {
		t.Errorf("a finished update reported twice: %+v", beats[1].Update)
	}
}

func TestRequestRestart(t *testing.T) {
	a := &Agent{Config: &Config{Interval: DefaultInterval}, Client: NewClient("http://127.0.0.1:1", "k"), Outbox: &Spool{Dir: t.TempDir()},
		Host: func() protocol.HostInfo { return protocol.HostInfo{} }}
	a.RequestRestart()
	a.RequestRestart() // twice is fine
	if err := a.Run(context.Background()); !errors.Is(err, ErrRestart) {
		t.Fatalf("err = %v", err)
	}
}
