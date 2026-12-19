package agent

import (
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// rusage holds what wait4 reports for a command and the children it
// waited for, in the platform's own units.
type rusage struct {
	User, System      time.Duration
	MaxRSS            int64
	InBlock, OutBlock int64
}

// usageFrom converts rusage numbers for goos. ru_maxrss is in kilobytes on
// Linux and FreeBSD, in bytes on macOS. On Linux, ru_inblock and
// ru_oublock are the bytes the processes made the storage layer read and
// write, in 512-byte units; elsewhere they count block operations of any
// size, which say nothing about bytes, so I/O is left out.
func usageFrom(r rusage, goos string) *protocol.ResourceUsage {
	user, sys := r.User.Milliseconds(), r.System.Milliseconds()
	u := &protocol.ResourceUsage{CPUUserMs: &user, CPUSystemMs: &sys}
	switch goos {
	case "linux":
		rss, in, out := r.MaxRSS*1024, r.InBlock*512, r.OutBlock*512
		u.MaxRSSBytes, u.IOReadBytes, u.IOWriteBytes = &rss, &in, &out
	case "freebsd":
		rss := r.MaxRSS * 1024
		u.MaxRSSBytes = &rss
	case "darwin":
		rss := r.MaxRSS
		u.MaxRSSBytes = &rss
	default:
		return nil
	}
	return u
}
