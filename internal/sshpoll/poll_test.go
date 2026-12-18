package sshpoll

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/sshpoll/sshtest"
	"github.com/achedon12/croncrow/internal/store"
)

// replies maps the fixed commands to the fixture host's output.
func replies(now time.Time) map[string]sshtest.Reply {
	h := sshtest.Host(now)
	return map[string]sshtest.Reply{
		CmdHostInfo:       {Stdout: h["hostinfo"]},
		CmdCrontab:        {Stdout: h["crontab"]},
		CmdCronFiles:      {Stdout: h["cronfiles"]},
		CmdTimersJSON:     {Stdout: h["timers"]},
		CmdTimerProps:     {Stdout: h["timerprops"]},
		CmdServiceProps:   {Stdout: h["serviceprops"]},
		CmdJournal:        {Stdout: h["journal"]},
		CmdJournalCatchup: {Stdout: h["journal"]},
		CmdTest:           {},
	}
}

// fakeRunner answers from a reply map, like sshtest's server.
func fakeRunner(r map[string]sshtest.Reply) Runner {
	return func(_ context.Context, cmd string) (*Output, error) {
		rep, ok := r[cmd]
		if !ok {
			return &Output{Exit: 127, Stderr: "command not found"}, nil
		}
		return &Output{Stdout: []byte(rep.Stdout), Stderr: rep.Stderr, Exit: rep.Exit}, nil
	}
}

func jobBy(jobs []protocol.Job, typ, command string) *protocol.Job {
	for i := range jobs {
		if jobs[i].Type == typ && (jobs[i].Command == command || jobs[i].Unit == command) {
			return &jobs[i]
		}
	}
	return nil
}

func checkResult(t *testing.T, res *Result) {
	t.Helper()
	h := res.Host
	if h.Hostname != "web-2" || h.Timezone != "Europe/Paris" || h.Arch != "amd64" || h.OS != "Debian GNU/Linux 12 (bookworm)" ||
		h.Kernel != "6.1.0-18-amd64" || h.LogSource != "journal" {
		t.Fatalf("host = %+v", h)
	}
	jobs := res.Jobs
	if len(jobs) != 6 {
		t.Fatalf("%d jobs: %+v", len(jobs), jobs)
	}
	if j := jobBy(jobs, protocol.JobCron, "/usr/local/bin/backup.sh"); j == nil || j.Source != "/etc/cron.d/backup" || j.User != "root" || j.Trackable {
		t.Fatalf("cron.d job = %+v", j)
	}
	if j := jobBy(jobs, protocol.JobCron, "/home/croncrow/bin/sync.sh"); j == nil || j.User != "croncrow" || j.Source != "crontab -l" {
		t.Fatalf("crontab -l job = %+v", j)
	}
	if j := jobBy(jobs, protocol.JobRunParts, "/etc/cron.daily/logrotate"); j == nil || j.Schedule != "25 6 * * *" {
		t.Fatalf("run-parts job = %+v", j)
	}
	if j := jobBy(jobs, protocol.JobRunParts, "/etc/cron.daily/notes"); j != nil {
		t.Fatal("a script that is not executable is a job")
	}
	timer := jobBy(jobs, protocol.JobTimer, "backup.timer")
	if timer == nil || timer.Service != "backup.service" || timer.Command != "/usr/local/bin/backup --all" ||
		timer.Schedule != "OnCalendar=*-*-* 03:00:00" || timer.NextRunAt == nil {
		t.Fatalf("timer = %+v", timer)
	}
	for _, j := range jobs {
		if strings.Contains(j.Unit, ";") || strings.Contains(j.Command, "evil") {
			t.Fatalf("unsafe job kept: %+v", j)
		}
	}
	// One cron start (the forged line is ignored), and the timer's run:
	// started, then failed with status 3.
	var cronRuns, failed int
	for _, r := range res.Runs {
		switch {
		case r.Source == protocol.SourceCronLog:
			cronRuns++
		case r.Source == protocol.SourceJournal && r.EndedAt != nil:
			if r.ExitCode == nil || *r.ExitCode != 3 || r.JobKey != timer.Key {
				t.Fatalf("timer run = %+v", r)
			}
			failed++
		}
	}
	if cronRuns != 1 || failed != 1 {
		t.Fatalf("runs = %+v", res.Runs)
	}
}

func TestCollectFromFixtures(t *testing.T) {
	res, err := Collect(t.Context(), fakeRunner(replies(time.Now())), "croncrow", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("warnings: %v", res.Warnings)
	}
	checkResult(t, res)
}

func TestCollectDegraded(t *testing.T) {
	r := replies(time.Now())
	// No crontab for the account, no JSON from systemctl (older systemd),
	// a journal it may not read.
	r[CmdCrontab] = sshtest.Reply{Stderr: "no crontab for croncrow", Exit: 1}
	delete(r, CmdTimersJSON)
	r[CmdTimersText] = sshtest.Reply{Stdout: "Sat 2026-12-19 03:00:00 CET 5h left Fri 2026-12-18 03:00:00 CET 18h ago backup.timer backup.service\n"}
	r[CmdJournal] = sshtest.Reply{Stderr: "No journal files were opened due to insufficient permissions.", Exit: 1}
	res, err := Collect(t.Context(), fakeRunner(r), "croncrow", false)
	if err != nil {
		t.Fatal(err)
	}
	if jobBy(res.Jobs, protocol.JobCron, "/home/croncrow/bin/sync.sh") != nil || jobBy(res.Jobs, protocol.JobTimer, "backup.timer") == nil {
		t.Fatalf("jobs = %+v", res.Jobs)
	}
	if len(res.Runs) != 0 || res.Host.LogSource != "" || len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "insufficient permissions") {
		t.Fatalf("runs %v, warnings %v", res.Runs, res.Warnings)
	}
	// Without the host facts, nothing is stored.
	delete(r, CmdHostInfo)
	r2 := fakeRunner(r)
	failing := func(ctx context.Context, cmd string) (*Output, error) {
		if cmd == CmdHostInfo {
			return nil, errors.New("connection lost")
		}
		return r2(ctx, cmd)
	}
	if _, err := Collect(t.Context(), failing, "croncrow", false); err == nil {
		t.Fatal("poll without host facts succeeded")
	}
}

func TestParseCronFilesIgnoresOtherPaths(t *testing.T) {
	f := ParseCronFiles([]byte("\036/etc/cron.d/../shadow\037f\037x\036/etc/cron.d/ok\037f\037* * * * * root true\036/tmp/x\037f\037y\036/etc/cron.d/odd\037q\037z"))
	if _, err := f.ReadFile("/etc/cron.d/ok"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/etc/cron.d/../shadow", "/etc/shadow", "/tmp/x", "/etc/cron.d/odd"} {
		if _, err := f.ReadFile(p); err == nil {
			t.Errorf("%s kept", p)
		}
	}
}

// sink records what the poller stores.
type sink struct {
	mu      sync.Mutex
	results []*Result
	changed []string
}

func (s *sink) Apply(_ context.Context, _ *store.SSHHost, res *Result) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.results = append(s.results, res)
	return nil
}

func (s *sink) HostKeyChanged(_ context.Context, _ *store.SSHHost, fp string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changed = append(s.changed, fp)
}

// TestPollEndToEnd polls an in-process SSH server: the host key is only
// recorded at first, polls run once it is confirmed, and stop when it
// changes.
func TestPollEndToEnd(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sealer, _ := NewSealer(testKey(9))
	key, _ := GenerateKey()
	signer, _ := Signer(key.PEM)
	srv := sshtest.New(t, signer.PublicKey(), replies(time.Now()))
	sealed, _ := sealer.Seal(key.PEM)
	ctx := t.Context()
	h, err := st.CreateSSHHost(ctx, &store.SSHHost{Address: srv.Addr, Port: srv.Port, Username: "croncrow", PrivateKey: sealed,
		PublicKey: key.PublicKey, KeyFingerprint: key.Fingerprint, KeyType: key.Type, IntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	out := &sink{}
	p := &Poller{Store: st, Sealer: sealer, Sink: out, Log: slog.New(slog.DiscardHandler)}
	reload := func() *store.SSHHost {
		h, err := st.SSHHostByID(ctx, h.ID)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}

	// First connection: the host key is recorded, nothing runs.
	if !Due(h, time.Now()) {
		t.Fatal("a new host is not due")
	}
	p.poll(ctx, h.ID)
	h = reload()
	if h.PendingHostKey != srv.HostKeyFingerprint() || h.HostKey != "" || len(srv.Commands()) != 0 || len(out.results) != 0 {
		t.Fatalf("after the first connection: %+v, commands %v", h, srv.Commands())
	}
	if !strings.Contains(h.LastError, "waits for an admin") || Due(h, time.Now().Add(time.Hour)) {
		t.Fatalf("pending host: %+v", h)
	}

	// Confirmed: the poll runs the fixed commands, and only them.
	if err := st.ConfirmSSHHostKey(ctx, h.ID, "SHA256:other"); !errors.Is(err, store.ErrHostKeyMismatch) {
		t.Fatalf("confirming another key: %v", err)
	}
	if err := st.ConfirmSSHHostKey(ctx, h.ID, h.PendingHostKey); err != nil {
		t.Fatal(err)
	}
	p.poll(ctx, h.ID)
	h = reload()
	if h.LastError != "" || h.LastSuccessAt == nil || len(out.results) != 1 {
		t.Fatalf("poll: %+v", h)
	}
	checkResult(t, out.results[0])
	for _, c := range srv.Commands() {
		found := false
		for _, known := range Commands {
			found = found || c == known
		}
		if !found {
			t.Errorf("unexpected command %q", c)
		}
	}
	if Due(h, time.Now()) || !Due(h, time.Now().Add(61*time.Second)) {
		t.Fatalf("interval not followed: %+v", h)
	}

	// The host key changes: polling stops, the change is reported once.
	srv.RotateHostKey(t)
	n := len(srv.Commands())
	p.poll(ctx, h.ID)
	h = reload()
	if !h.HostKeyChanged || h.PendingHostKey != srv.HostKeyFingerprint() || len(out.changed) != 1 || len(srv.Commands()) != n ||
		!strings.Contains(h.LastError, "host key changed") || Due(h, time.Now().Add(time.Hour)) {
		t.Fatalf("after the change: %+v, %v", h, out.changed)
	}
	if err := p.Test(ctx, h); err == nil || len(out.changed) != 1 {
		t.Fatalf("test with a changed key: %v, %v", err, out.changed)
	}
	if err := st.ConfirmSSHHostKey(ctx, h.ID, h.PendingHostKey); err != nil {
		t.Fatal(err)
	}
	if err := p.Test(ctx, reload()); err != nil {
		t.Fatalf("test: %v", err)
	}

	// One poll of a host at a time.
	if !p.acquire(h.ID) {
		t.Fatal("not free")
	}
	if err := p.Test(ctx, h); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent test: %v", err)
	}
	p.release(h.ID)
}

func TestDialPolicy(t *testing.T) {
	key, _ := GenerateKey()
	signer, _ := Signer(key.PEM)
	srv := sshtest.New(t, signer.PublicKey(), nil)
	refuse := func(ip net.IP) error {
		if ip.IsLoopback() {
			return errors.New("refused")
		}
		return nil
	}
	_, err := Dial(t.Context(), Target{Address: srv.Addr, Port: srv.Port, Username: "u", Signer: signer, CheckIP: refuse})
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("dial: %v", err)
	}
	// A wrong client key is refused by the server once the host key is
	// confirmed.
	other, _ := GenerateKey()
	otherSigner, _ := Signer(other.PEM)
	_, err = Dial(t.Context(), Target{Address: srv.Addr, Port: srv.Port, Username: "u", Signer: otherSigner, HostKey: srv.HostKeyFingerprint()})
	var hk *HostKeyError
	if err == nil || errors.As(err, &hk) {
		t.Fatalf("wrong client key: %v", err)
	}
}

func TestRunLimits(t *testing.T) {
	key, _ := GenerateKey()
	signer, _ := Signer(key.PEM)
	srv := sshtest.New(t, signer.PublicKey(), map[string]sshtest.Reply{
		CmdTest:    {Stdout: strings.Repeat("x", MaxOutput+10)},
		CmdCrontab: {Stdout: "ok", Stderr: strings.Repeat("e", 2000), Exit: 2},
	})
	c, err := Dial(t.Context(), Target{Address: srv.Addr, Port: srv.Port, Username: "u", Signer: signer, HostKey: srv.HostKeyFingerprint()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	out, err := Run(t.Context(), c, CmdTest)
	if !errors.Is(err, ErrTooLarge) || len(out.Stdout) != MaxOutput {
		t.Fatalf("large output: %d %v", len(out.Stdout), err)
	}
	out, err = Run(t.Context(), c, CmdCrontab)
	if err != nil || out.Exit != 2 || string(out.Stdout) != "ok" || len(out.Stderr) != maxStderr {
		t.Fatalf("exit: %+v %v", out, err)
	}
}
