package agent

import (
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/achedon12/croncrow/internal/protocol"
)

var globalMemoryStatusEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

// memoryStatusEx is the MEMORYSTATUSEX structure.
type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

// collectHealth reads the fixed drives and the physical memory. Windows
// has no load average: it is left out.
func collectHealth() *protocol.HostHealth {
	h := &protocol.HostHealth{}
	buf := make([]uint16, 512)
	if n, err := windows.GetLogicalDriveStrings(uint32(len(buf)), &buf[0]); err == nil && int(n) <= len(buf) {
		for _, root := range splitDriveStrings(buf[:n]) {
			if len(h.Disks) == protocol.MaxHealthDisks {
				break
			}
			p, err := windows.UTF16PtrFromString(root)
			if err != nil || windows.GetDriveType(p) != windows.DRIVE_FIXED {
				continue
			}
			var avail, total, free uint64
			if windows.GetDiskFreeSpaceEx(p, &avail, &total, &free) != nil || total == 0 || free > total {
				continue
			}
			h.Disks = append(h.Disks, protocol.DiskUsage{Mount: root, TotalBytes: int64(total), UsedBytes: int64(total - free), AvailableBytes: int64(avail)})
		}
	}
	ms := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	if ok, _, _ := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms))); ok != 0 && ms.TotalPhys > 0 {
		total, avail := int64(ms.TotalPhys), int64(ms.AvailPhys)
		h.MemoryTotalBytes, h.MemoryAvailableBytes = &total, &avail
	}
	return h
}

// splitDriveStrings splits GetLogicalDriveStrings' list of NUL-terminated
// roots ("C:\").
func splitDriveStrings(buf []uint16) []string {
	var out []string
	start := 0
	for i, c := range buf {
		if c == 0 {
			if i > start {
				out = append(out, windows.UTF16ToString(buf[start:i]))
			}
			start = i + 1
		}
	}
	return out
}
