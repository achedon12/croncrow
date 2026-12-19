//go:build !windows

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/achedon12/croncrow/internal/agent"
	"github.com/achedon12/croncrow/internal/discovery"
)

// runService is for the Windows service manager: never here.
func runService() (int, bool) { return 0, false }

// setupLocal makes the agent report the host's crontabs, anacron,
// run-parts folders and systemd timers, with their runs from the logs,
// and on macOS its launchd jobs.
func setupLocal(a *agent.Agent, cfg *agent.Config, cfgPath, bin string, log *slog.Logger) {
	a.Discoverer = newDiscoverer()
	a.Editor = &agent.Editor{Root: "/", StateDir: cfg.StateDir, Binary: bin, Crontab: agent.SystemCrontab{}, Options: a.Discoverer.Options}
	if cfg.AllowRunNow && os.Geteuid() == 0 {
		start := agent.DetachedStart
		if agent.HasSystemd() {
			start = agent.SystemdRun
		}
		a.RunNow = &agent.RunNow{StateDir: cfg.StateDir, Binary: bin, ConfigPath: cfgPath, Editor: a.Editor, Start: start}
	}
	a.Logs = agent.DetectLogSource(cfg.StateDir, a.Units)
	setupPlatform(a, cfg, log)
}

// restart replaces the process with the updated binary, same arguments
// and environment. Should that fail, the agent exits with an error and
// its service manager starts it again (Restart=always in the unit).
func restart(bin string, log *slog.Logger) int {
	err := syscall.Exec(bin, os.Args, os.Environ())
	log.Error("cannot restart the agent", "err", err)
	return 1
}

type execRunner struct{}

func (execRunner) Output(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).Output()
}

func localZone() *time.Location {
	if loc, err := time.LoadLocation(agent.Timezone("/")); err == nil {
		return loc
	}
	return time.Local
}

func newDiscoverer() *discovery.Discoverer {
	d := &discovery.Discoverer{Root: "/", Location: localZone(),
		Options: discovery.ParseOptions{FreeBSD: runtime.GOOS == "freebsd"}}
	if _, err := exec.LookPath("systemctl"); err == nil {
		d.Exec = execRunner{}
	}
	return d
}

// runNow runs a job the server asked to start, from a spec the agent
// wrote: as the job's user, its output captured and reported, marked as
// started by hand.
func runNow(args []string) int {
	fs := flag.NewFlagSet("run-now", flag.ExitOnError)
	cfgPath := fs.String("config", agent.DefaultConfigPath, "config file")
	specPath := fs.String("spec", "", "run spec written by the agent")
	_ = fs.Parse(args)
	log := newLogger(false)
	if os.Geteuid() != 0 {
		log.Error("run-now must run as root")
		return 2
	}
	spec, err := agent.ReadRunSpec(*specPath)
	if err != nil {
		log.Error("run-now", "err", err)
		return 2
	}
	cfg, err := agent.LoadConfig(*cfgPath)
	if err != nil {
		log.Error("cannot load config", "err", err)
		return 1
	}
	if !cfg.AllowRunNow {
		log.Error("run now is disabled in the agent configuration")
		return 2
	}
	outbox, _ := agent.NewSpools(cfg.StateDir)
	w := &agent.Wrapper{JobKey: spec.JobKey, Manual: true, Client: agent.NewClient(cfg.ServerURL, cfg.APIKey), Fallback: outbox,
		Stdout: io.Discard, Stderr: io.Discard,
		Prepare: func(c *exec.Cmd) error { return agent.PrepareAs(c, spec.User, spec.Env) }}
	log.Info("running a job started from Croncrow", "job", spec.JobKey, "user", spec.User)
	return w.Run(spec.Args)
}

// run is the full-tracking wrapper. It must never get in the way of the
// job: whatever happens with the server, the command runs and its exit
// code and output are passed through unchanged.
func run(args []string) int {
	job, cfgPath := "", agent.DefaultConfigPath
	i := 0
	for ; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--":
			i++
			goto done
		case a == "--job" && i+1 < len(args):
			job = args[i+1]
			i++
		case strings.HasPrefix(a, "--job="):
			job = strings.TrimPrefix(a, "--job=")
		case a == "--config" && i+1 < len(args):
			cfgPath = args[i+1]
			i++
		default:
			goto done
		}
	}
done:
	cmdArgs := args[i:]
	if len(cmdArgs) == 0 {
		fmt.Fprint(os.Stderr, "run needs a command after --\n\n"+usage)
		return 2
	}
	w := &agent.Wrapper{JobKey: job, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	stateDir := agent.DefaultStateDir
	if cfg, err := agent.LoadConfig(cfgPath); err == nil {
		w.Client = agent.NewClient(cfg.ServerURL, cfg.APIKey)
		stateDir = cfg.StateDir
	}
	w.Inbox = &agent.Spool{Dir: filepath.Join(stateDir, agent.InboxDir)}
	if job == "" || !discovery.ValidKey(job) {
		w.Client, w.Inbox = nil, nil // nothing to report against
	}
	return w.Run(cmdArgs)
}

func discover() int {
	jobs, errs := newDiscoverer().Discover()
	jobs = append(jobs, platformJobs()...)
	for _, err := range errs {
		if !errors.Is(err, os.ErrPermission) {
			fmt.Fprintln(os.Stderr, "warning:", err)
		} else {
			fmt.Fprintln(os.Stderr, "warning: permission denied (run as root to see every crontab):", err)
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(jobs); err != nil {
		return 1
	}
	return 0
}
