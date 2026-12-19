//go:build linux || darwin || freebsd

package agent

import (
	"os"
	"runtime"
	"syscall"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// processUsage is what an ended command used, from its wait4 rusage.
func processUsage(ps *os.ProcessState) *protocol.ResourceUsage {
	if ps == nil {
		return nil
	}
	ru, ok := ps.SysUsage().(*syscall.Rusage)
	if !ok || ru == nil {
		return nil
	}
	return usageFrom(rusage{
		User: time.Duration(ru.Utime.Nano()), System: time.Duration(ru.Stime.Nano()),
		MaxRSS: int64(ru.Maxrss), InBlock: int64(ru.Inblock), OutBlock: int64(ru.Oublock),
	}, runtime.GOOS)
}
