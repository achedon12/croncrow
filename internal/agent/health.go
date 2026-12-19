package agent

import (
	"runtime"

	"github.com/achedon12/croncrow/internal/protocol"
)

// Host health (0.8.0): the space of the host's file systems, its memory
// and its load, sent with every heartbeat. Whatever cannot be read is left
// out: collecting never fails, and never holds a heartbeat back.

// Health measures the machine the agent runs on (nil when the platform
// reports nothing).
func Health() *protocol.HostHealth {
	h := collectHealth()
	if h == nil {
		return nil
	}
	if h.CPUs == 0 {
		h.CPUs = runtime.NumCPU()
	}
	return h
}
