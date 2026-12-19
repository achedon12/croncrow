package agent

import (
	"golang.org/x/sys/unix"

	"github.com/achedon12/croncrow/internal/protocol"
)

// memory reports the physical memory of a FreeBSD system, and as
// available the free and inactive pages (those the system hands out
// without swapping).
func memory(h *protocol.HostHealth) {
	if n, err := unix.SysctlUint64("hw.physmem"); err == nil && n > 0 && n < 1<<62 {
		v := int64(n)
		h.MemoryTotalBytes = &v
	}
	page, err := unix.SysctlUint32("hw.pagesize")
	if err != nil || page == 0 {
		return
	}
	free, err1 := unix.SysctlUint32("vm.stats.vm.v_free_count")
	inactive, err2 := unix.SysctlUint32("vm.stats.vm.v_inactive_count")
	if err1 == nil && err2 == nil {
		v := (int64(free) + int64(inactive)) * int64(page)
		h.MemoryAvailableBytes = &v
	}
}
