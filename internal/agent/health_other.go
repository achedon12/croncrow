//go:build !linux && !darwin && !freebsd && !windows

package agent

import "github.com/achedon12/croncrow/internal/protocol"

// collectHealth reports nothing where the agent has no way to measure.
func collectHealth() *protocol.HostHealth { return nil }
