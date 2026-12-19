//go:build !windows && !darwin

package main

import (
	"log/slog"

	"github.com/achedon12/croncrow/internal/agent"
	"github.com/achedon12/croncrow/internal/protocol"
)

// setupPlatform has nothing to add on Linux and FreeBSD.
func setupPlatform(*agent.Agent, *agent.Config, *slog.Logger) {}

// platformJobs has nothing to add on Linux and FreeBSD.
func platformJobs() []protocol.Job { return nil }
