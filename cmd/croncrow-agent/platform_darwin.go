package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/user"
	"strconv"
	"time"

	"github.com/achedon12/croncrow/internal/agent"
	"github.com/achedon12/croncrow/internal/launchd"
	"github.com/achedon12/croncrow/internal/protocol"
)

// setupPlatform adds macOS's launchd jobs, with their runs from the
// unified log. macOS's cron writes no log line Croncrow can read: its
// crontabs are reported, and their runs come from full tracking.
func setupPlatform(a *agent.Agent, cfg *agent.Config, log *slog.Logger) {
	a.Logs = nil
	a.LogName = protocol.SourceLaunchd
	a.Sources = append(a.Sources, newLaunchdSource(cfg.StateDir, log))
}

func newLaunchdSource(stateDir string, log *slog.Logger) *launchd.Source {
	return &launchd.Source{Root: "/", StateDir: stateDir, Runner: launchd.ExecRunner{}, LookupUID: lookupUID,
		Location: time.Local, Log: log}
}

// lookupUID returns the uid of a user name (the UserName of a daemon).
func lookupUID(name string) (uint32, bool) {
	u, err := user.Lookup(name)
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseUint(u.Uid, 10, 32)
	return uint32(n), err == nil
}

// platformJobs are the launchd jobs `croncrow-agent discover` prints.
func platformJobs() []protocol.Job {
	jobs, err := newLaunchdSource("", nil).Jobs(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, "warning: launchd:", err)
	}
	return jobs
}
