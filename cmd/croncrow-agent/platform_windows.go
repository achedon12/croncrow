package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"

	"github.com/achedon12/croncrow/internal/agent"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/schtasks"
)

// serviceName is the Windows service scripts/install-windows.ps1
// registers, and the event log source the agent writes to.
const serviceName = "croncrow-agent"

// exitRestart is the exit code after a self-update: the service stops in
// error, and its recovery actions start the new binary.
const exitRestart = 3

// logSource is the log source shown for a Windows host.
const logSource = "task-scheduler"

// setupLocal makes the agent report the tasks of the Task Scheduler, with
// their runs from its history. Nothing is ever changed or started on a
// Windows host.
func setupLocal(a *agent.Agent, cfg *agent.Config, _, _ string, log *slog.Logger) {
	cfg.AllowCrontabEdits, cfg.AllowRunNow = false, false
	a.Sources = append(a.Sources, newTaskSource(cfg, log))
	a.Host = func() protocol.HostInfo {
		h := agent.HostInfo("", cfg.Hostname)
		h.LogSource = logSource
		return h
	}
}

func newTaskSource(cfg *agent.Config, log *slog.Logger) *schtasks.Source {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		dir = `C:\Windows\System32`
	}
	return &schtasks.Source{Runner: schtasks.ExecRunner{Dir: dir}, StateDir: cfg.StateDir,
		Include: cfg.TaskScheduler.Include, Exclude: cfg.TaskScheduler.Exclude, Location: time.Local, Log: log}
}

// restart ends the agent with exitRestart: the service manager starts the
// updated binary (see the recovery actions install-windows.ps1 sets).
func restart(string, *slog.Logger) int { return exitRestart }

// errWindows answers the commands that only exist on Linux.
func errWindows(cmd string) int {
	fmt.Fprintf(os.Stderr, "croncrow-agent %s is not supported on Windows\n", cmd)
	return 2
}

func runNow([]string) int { return errWindows("run-now") }

func run([]string) int { return errWindows("run") }

// discover prints the tasks the agent would report, as JSON.
func discover() int {
	cfg, err := agent.LoadConfig(agent.DefaultConfigPath)
	if err != nil {
		cfg = agent.DefaultConfig()
	}
	jobs, err := newTaskSource(cfg, nil).Jobs(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(jobs); err != nil {
		return 1
	}
	return 0
}

// runService runs the daemon as a Windows service when the service
// manager started the process, with the arguments of its command line
// ("daemon --config ..."). It reports false in a console.
func runService() (int, bool) {
	isService, err := svc.IsWindowsService()
	if err != nil || !isService {
		return 0, false
	}
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "daemon" {
		args = args[1:]
	}
	s := &service{args: args}
	if err := svc.Run(serviceName, s); err != nil {
		return 1, true
	}
	return int(s.code), true
}

type service struct {
	args []string
	code uint32
}

// Execute implements svc.Handler.
func (s *service) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	cfgPath, debug := daemonFlags(s.args)
	log := serviceLogger(debug)
	cfg, err := agent.LoadConfig(cfgPath)
	if err != nil {
		log.Error("cannot load config", "err", err)
		s.code = 1
		return true, s.code
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	go func() { done <- runDaemon(ctx, cfg, cfgPath, log) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case req := <-requests:
			switch req.Cmd {
			case svc.Interrogate:
				status <- req.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
				<-done
				return false, 0
			}
		case code := <-done:
			// Stopped on its own: an error, or a restart after a
			// self-update. A service-specific exit code other than 0 makes
			// the service manager apply the recovery actions.
			s.code = uint32(code)
			return code != 0, s.code
		}
	}
}

// serviceLogger writes to the Application event log, under the
// croncrow-agent source (registered by install-windows.ps1).
func serviceLogger(debug bool) *slog.Logger {
	el, err := eventlog.Open(serviceName)
	if err != nil {
		return newLogger(debug)
	}
	level := slog.LevelInfo
	if debug {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(&eventWriter{log: el}, &slog.HandlerOptions{Level: level}))
}

// eventWriter turns each log line into an event of the matching type.
type eventWriter struct {
	log *eventlog.Log
}

func (w *eventWriter) Write(p []byte) (int, error) {
	line := strings.TrimSpace(string(p))
	var err error
	switch {
	case strings.Contains(line, "level=ERROR"):
		err = w.log.Error(3, line)
	case strings.Contains(line, "level=WARN"):
		err = w.log.Warning(2, line)
	default:
		err = w.log.Info(1, line)
	}
	return len(p), err
}
