//go:build !windows

package agent

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/protocol"
)

func TestCronCommand(t *testing.T) {
	for in, want := range map[string]string{
		`date +\%F`: `date +%F`,
		`echo hi`:   `echo hi`,
	} {
		if got, err := cronCommand(in); err != nil || got != want {
			t.Errorf("cronCommand(%q) = %q %v", in, got, err)
		}
	}
	if _, err := cronCommand(`mail -s hi root %body`); err == nil {
		t.Error("stdin section accepted")
	}
}

func TestRunNowStartsWhatTheAgentFound(t *testing.T) {
	ed, root := editorFixture(t)
	jobs := keysOf(t, root)
	var started [][]string
	rn := &RunNow{StateDir: filepath.Join(root, "state"), Binary: "/usr/local/bin/croncrow-agent", ConfigPath: "/etc/croncrow/agent.yml", Editor: ed,
		Start: func(args []string) error { started = append(started, args); return nil }}
	a := &Agent{Config: &Config{}, RunNow: rn, jobs: append(jobs,
		protocol.Job{Key: "t1", Type: protocol.JobTimer, Unit: "certbot.timer", Service: "certbot.service"},
		protocol.Job{Key: "t2", Type: protocol.JobTimer, Unit: "x.timer", Service: "x.service; reboot"},
		protocol.Job{Key: "rp", Type: protocol.JobRunParts, Command: "/etc/cron.daily/logrotate", User: "root"},
		protocol.Job{Key: "an", Type: protocol.JobAnacron, Command: "nice run-backup --all", User: "root"},
		protocol.Job{Key: "k8", Type: protocol.JobK8sCronJob},
	)}
	var pg protocol.Job
	for _, j := range jobs {
		if j.User == "postgres" {
			pg = j
		}
	}

	// Off unless the configuration allows it.
	if res := a.Apply(protocol.Instruction{ID: 1, Type: protocol.InstructionRunNow, JobKey: pg.Key}); res.OK || !strings.Contains(res.Error, "allow_run_now") {
		t.Fatalf("res = %+v", res)
	}
	a.Config.AllowRunNow = true
	if res := a.Apply(protocol.Instruction{ID: 2, Type: protocol.InstructionRunNow, JobKey: pg.Key}); !res.OK {
		t.Fatalf("res = %+v", res)
	}
	if len(started) != 1 || started[0][0] != "/usr/local/bin/croncrow-agent" || started[0][1] != "run-now" || started[0][len(started[0])-2] != "--spec" {
		t.Fatalf("started = %v", started)
	}
	// The spec holds what the agent read in the crontab, private to root.
	spec := started[0][len(started[0])-1]
	st, err := os.Stat(spec)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("spec = %v %v", st, err)
	}
	var s RunSpec
	b, _ := os.ReadFile(spec)
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if s.User != "postgres" || strings.Join(s.Args, "|") != "/bin/sh|-c|pg_dumpall | gzip > /var/backups/pg.sql.gz" || len(s.Env) != 1 || s.Env[0] != "MAILTO=ops@example.com" {
		t.Fatalf("spec = %+v", s)
	}

	for key, want := range map[string]string{
		"t1": "systemctl start --no-block -- certbot.service",
		"rp": "/usr/local/bin/croncrow-agent run-now",
		"an": "/usr/local/bin/croncrow-agent run-now",
	} {
		started = nil
		if res := a.Apply(protocol.Instruction{Type: protocol.InstructionRunNow, JobKey: key}); !res.OK || !strings.HasPrefix(strings.Join(started[0], " "), want) {
			t.Errorf("%s: %+v %v", key, res, started)
		}
	}
	// Unknown keys, kinds it cannot run, odd unit names and stdin lines
	// are refused; nothing from the server is ever run.
	for _, key := range []string{"nope", "k8", "t2", "../x", jobs[1].Key} {
		started = nil
		if res := a.Apply(protocol.Instruction{Type: protocol.InstructionRunNow, JobKey: key}); res.OK || len(started) != 0 {
			t.Errorf("%s: %+v %v", key, res, started)
		}
	}
}

func TestReadRunSpec(t *testing.T) {
	dir := t.TempDir()
	if _, err := ReadRunSpec(filepath.Join(dir, "spec.json")); err == nil {
		t.Fatal("odd name accepted")
	}
	p := filepath.Join(dir, "0123456789abcdef01234567.json")
	if err := os.WriteFile(p, []byte(`{"job_key":"a","user":"root","args":["/bin/true"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRunSpec(p); err == nil {
		t.Fatal("readable by others, accepted")
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("spec kept")
	}
	if os.Geteuid() != 0 {
		t.Skip("ownership checks need root")
	}
	if err := os.WriteFile(p, []byte(`{"job_key":"a","user":"root","args":["/bin/true"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err := ReadRunSpec(p); err != nil || s.Args[0] != "/bin/true" {
		t.Fatalf("spec = %+v %v", s, err)
	}
}

func TestPrepareAs(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "true")
	cmd.Args = []string{"/bin/bash", "-c", "true"}
	if err := PrepareAs(cmd, "root", []string{"PATH=/opt/bin:/usr/bin", "MAILTO=x"}); err != nil {
		t.Skip("no root user:", err)
	}
	env := strings.Join(cmd.Env, "\n")
	if cmd.SysProcAttr.Credential.Uid != 0 || !strings.Contains(env, "HOME=") || !strings.Contains(env, "SHELL=/bin/bash") ||
		!strings.HasSuffix(env, "PATH=/opt/bin:/usr/bin\nMAILTO=x") {
		t.Fatalf("cmd = %+v", cmd)
	}
	if err := PrepareAs(exec.Command("/bin/true"), "no-such-user-here", nil); err == nil {
		t.Fatal("unknown user accepted")
	}
}

func TestConfigAllowRunNow(t *testing.T) {
	cfg, err := ParseConfig("server_url: https://cron.example.com\napi_key: k\n")
	if err != nil || cfg.AllowRunNow {
		t.Fatalf("default = %+v %v", cfg, err)
	}
	cfg, err = ParseConfig("server_url: https://cron.example.com\napi_key: k\nallow_run_now: true\n")
	if err != nil || !cfg.AllowRunNow {
		t.Fatalf("cfg = %+v %v", cfg, err)
	}
	again, err := ParseConfig(cfg.Marshal())
	if err != nil || !again.AllowRunNow {
		t.Fatalf("round trip = %+v %v", again, err)
	}
}
