//go:build !linux && !darwin && !freebsd

package agent

import (
	"os"

	"github.com/achedon12/croncrow/internal/protocol"
)

// processUsage reports nothing where the wrapper has no rusage to read.
func processUsage(*os.ProcessState) *protocol.ResourceUsage { return nil }
