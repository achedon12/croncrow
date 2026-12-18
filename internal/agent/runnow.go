package agent

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/achedon12/croncrow/internal/discovery"
	"github.com/achedon12/croncrow/internal/protocol"
)

// RunNowDir holds the run specs written by the agent for "run now", in
// its state directory.
const RunNowDir = "run-now"

// RunSpec is what "croncrow-agent run-now" runs: written by the agent
// from what it read on the host itself (never from what the server sent,
// which only names the job by its key), and read by the root process
// that starts the job.
type RunSpec struct {
	JobKey string   `json:"job_key"`
	User   string   `json:"user"`
	Args   []string `json:"args"`
	Env    []string `json:"env"`
}

var (
	runSpecName = regexp.MustCompile(`^[0-9a-f]{24}\.json$`)
	unitName    = regexp.MustCompile(`^[A-Za-z0-9:_.@\\-]+\.(service|target)$`)
	safeArg     = regexp.MustCompile(`^/[A-Za-z0-9_./-]+$`)
)

// RunNow starts jobs on demand ("run now"). It needs root: jobs run as
// their user.
type RunNow struct {
	// StateDir is the agent's state directory; specs go to its run-now
	// folder.
	StateDir string
	// Binary and ConfigPath: the agent's binary and its configuration,
	// for the process that runs the job.
	Binary     string
	ConfigPath string
	// Editor finds crontab lines.
	Editor *Editor
	// Start starts a command in the background, outside the agent's own
	// sandbox when it has one: systemd-run on systemd hosts.
	Start func(args []string) error
}

// errRunNowOff is the answer when the configuration does not allow it.
var errRunNowOff = errors.New("run now is disabled in the agent configuration (allow_run_now: false)")

// runNow handles a run_now instruction: it finds the job among the ones
// the agent discovered itself and starts it.
func (a *Agent) runNow(key string) error {
	if !a.Config.AllowRunNow {
		return errRunNowOff
	}
	if a.RunNow == nil {
		return errors.New("run now is not available on this host")
	}
	if !discovery.ValidKey(key) {
		return errors.New("invalid job key")
	}
	a.mu.Lock()
	var job *protocol.Job
	for i := range a.jobs {
		if a.jobs[i].Key == key {
			j := a.jobs[i]
			job = &j
			break
		}
	}
	a.mu.Unlock()
	if job == nil {
		return ErrJobNotFound
	}
	return a.RunNow.Run(job)
}

// Run starts a discovered job.
func (rn *RunNow) Run(job *protocol.Job) error {
	switch job.Type {
	case protocol.JobTimer:
		svc := job.Service
		if svc == "" || !unitName.MatchString(svc) {
			return fmt.Errorf("the timer has no service to start")
		}
		// The run is followed in the journal like any other.
		return rn.Start([]string{"systemctl", "start", "--no-block", "--", svc})
	case protocol.JobCron:
		if rn.Editor == nil {
			return errors.New("crontabs cannot be read")
		}
		e, err := rn.Editor.FindEntry(job.Key)
		if err != nil {
			return err
		}
		cmd, err := cronCommand(e.EffectiveCommand())
		if err != nil {
			return err
		}
		shell := e.Shell
		if shell == "" {
			shell = discovery.DefaultShell
		}
		if !safeArg.MatchString(shell) || strings.Contains(shell, "..") {
			return fmt.Errorf("unsupported SHELL %q", shell)
		}
		return rn.spawn(RunSpec{JobKey: job.Key, User: e.User, Args: []string{shell, "-c", cmd}, Env: e.Env})
	case protocol.JobAnacron:
		return rn.spawn(RunSpec{JobKey: job.Key, User: "root", Args: []string{discovery.DefaultShell, "-c", job.Command}})
	case protocol.JobRunParts:
		if !safeArg.MatchString(job.Command) || strings.Contains(job.Command, "..") {
			return errors.New("unsupported script path")
		}
		return rn.spawn(RunSpec{JobKey: job.Key, User: "root", Args: []string{job.Command}})
	}
	return fmt.Errorf("jobs of type %s cannot be run from Croncrow", job.Type)
}

// cronCommand returns the command cron would give the shell. A % that is
// not escaped starts cron's standard input section: such lines are not
// run, as their input would be lost.
func cronCommand(cmd string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(cmd); i++ {
		switch {
		case cmd[i] == '\\' && i+1 < len(cmd) && cmd[i+1] == '%':
			b.WriteByte('%')
			i++
		case cmd[i] == '%':
			return "", errors.New("this line feeds its command through % (standard input): run it from the host instead")
		default:
			b.WriteByte(cmd[i])
		}
	}
	if strings.ContainsAny(cmd, "\n\r\x00") {
		return "", errors.New("command must be a single line")
	}
	return b.String(), nil
}

// spawn writes the spec, readable by root only, and starts the process
// that runs it.
func (rn *RunNow) spawn(spec RunSpec) error {
	if spec.User == "" {
		return errors.New("the job has no user")
	}
	if !safeArg.MatchString(rn.Binary) || strings.Contains(rn.Binary, "..") {
		return fmt.Errorf("invalid agent binary path %q", rn.Binary)
	}
	if !safeArg.MatchString(rn.ConfigPath) || strings.Contains(rn.ConfigPath, "..") {
		return fmt.Errorf("invalid config path %q", rn.ConfigPath)
	}
	dir := filepath.Join(rn.StateDir, RunNowDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	var id [12]byte
	_, _ = rand.Read(id[:])
	name := hex.EncodeToString(id[:]) + ".json"
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	if !safeArg.MatchString(path) {
		_ = os.Remove(path)
		return fmt.Errorf("invalid state directory %q", rn.StateDir)
	}
	if err := rn.Start([]string{rn.Binary, "run-now", "--config", rn.ConfigPath, "--spec", path}); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

// FindEntry returns the crontab line whose key is key, read from the
// files themselves.
func (ed *Editor) FindEntry(key string) (discovery.Entry, error) {
	for _, src := range ed.sources() {
		b, err := readNoFollow(ed.path(src.path), maxCrontabSize)
		if err != nil {
			continue
		}
		if e, ok := findKey(string(b), src, key); ok {
			return e, nil
		}
	}
	return discovery.Entry{}, ErrJobNotFound
}

// SystemdRun returns a Start that runs a command as a transient systemd
// service, outside the agent's sandbox (its read-only file system, memory
// limit and private /tmp are the agent's, not the job's). The arguments
// are the agent's own: a binary path and the path of a spec.
func SystemdRun(args []string) error {
	var id [8]byte
	_, _ = rand.Read(id[:])
	full := append([]string{"systemd-run", "--no-block", "--collect", "--quiet",
		"--unit", "croncrow-run-" + hex.EncodeToString(id[:]), "--"}, args...)
	if args[0] == "systemctl" {
		full = args
	}
	cmd := exec.Command(full[0], full[1:]...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %v: %s", full[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

// DetachedStart returns a Start for hosts without systemd: the command
// runs in a session of its own, reaped when it ends.
func DetachedStart(args []string) error {
	if args[0] == "systemctl" {
		return errors.New("systemd is not running on this host")
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// HasSystemd reports whether systemd runs the host.
func HasSystemd() bool {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return false
	}
	_, err := exec.LookPath("systemd-run")
	return err == nil
}

// ReadRunSpec reads a spec written by the agent and deletes it: it must be
// a regular file owned by root and private to it.
func ReadRunSpec(path string) (*RunSpec, error) {
	if !runSpecName.MatchString(filepath.Base(path)) {
		return nil, errors.New("not a run spec")
	}
	defer os.Remove(path)
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !ok || st.Uid != 0 || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("the run spec must be a private file of root")
	}
	var spec RunSpec
	if err := json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&spec); err != nil {
		return nil, err
	}
	if !discovery.ValidKey(spec.JobKey) || len(spec.Args) == 0 || spec.User == "" {
		return nil, errors.New("incomplete run spec")
	}
	return &spec, nil
}

// PrepareAs sets cmd up to run as a user, the way cron does: the user's
// ids and groups, HOME, LOGNAME, USER, SHELL and PATH, then the crontab's
// own variables, in the home folder.
func PrepareAs(cmd *exec.Cmd, name string, env []string) error {
	u, err := user.Lookup(name)
	if err != nil {
		return err
	}
	uid, err := strconv.ParseUint(u.Uid, 10, 32)
	if err != nil {
		return err
	}
	gid, err := strconv.ParseUint(u.Gid, 10, 32)
	if err != nil {
		return err
	}
	var groups []uint32
	if ids, err := u.GroupIds(); err == nil {
		for _, g := range ids {
			if n, err := strconv.ParseUint(g, 10, 32); err == nil {
				groups = append(groups, uint32(n))
			}
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true,
		Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: groups}}
	shell := discovery.DefaultShell
	if len(cmd.Args) == 3 && cmd.Args[1] == "-c" {
		shell = cmd.Args[0]
	}
	vars := []string{"HOME=" + u.HomeDir, "LOGNAME=" + u.Username, "USER=" + u.Username, "SHELL=" + shell, "PATH=/usr/bin:/bin"}
	cmd.Env = append(vars, env...)
	cmd.Dir = "/"
	if st, err := os.Stat(u.HomeDir); err == nil && st.IsDir() {
		cmd.Dir = u.HomeDir
	}
	return nil
}
