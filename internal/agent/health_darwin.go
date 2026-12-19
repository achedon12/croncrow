package agent

import (
	"golang.org/x/sys/unix"

	"github.com/achedon12/croncrow/internal/protocol"
)

// memory reports the physical memory of a Mac.
func memory(h *protocol.HostHealth) {
	if n, err := unix.SysctlUint64("hw.memsize"); err == nil && n > 0 && n < 1<<62 {
		v := int64(n)
		h.MemoryTotalBytes = &v
	}
}
