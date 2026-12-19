//go:build darwin || freebsd

package agent

import (
	"encoding/binary"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/achedon12/croncrow/internal/protocol"
)

// collectHealth reads the mounted file systems with getfsstat(2), and the
// load and memory through sysctl. macOS does not say how much memory is
// available in a sysctl: only the total is reported there.
func collectHealth() *protocol.HostHealth {
	h := &protocol.HostHealth{}
	if n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT); err == nil && n > 0 {
		if n > 512 {
			n = 512
		}
		buf := make([]unix.Statfs_t, n)
		if n, err = unix.Getfsstat(buf, unix.MNT_NOWAIT); err == nil {
			mounts := make([]mountEntry, 0, n)
			space := map[string][3]int64{}
			for _, st := range buf[:n] {
				m := mountEntry{Mount: cString(st.Mntonname[:]), FSType: cString(st.Fstypename[:]), Device: cString(st.Mntfromname[:])}
				mounts = append(mounts, m)
				bs := int64(st.Bsize)
				space[m.Mount] = [3]int64{int64(st.Blocks) * bs, int64(st.Bfree) * bs, int64(st.Bavail) * bs}
			}
			h.Disks = diskUsages(mounts, func(path string) (int64, int64, int64, bool) {
				s, ok := space[path]
				return s[0], s[1], s[2], ok
			})
		}
	}
	if raw, err := unix.SysctlRaw("vm.loadavg"); err == nil {
		if l, ok := parseLoadavgStruct(raw); ok {
			h.Load1, h.Load5, h.Load15 = &l[0], &l[1], &l[2]
		}
	}
	memory(h)
	return h
}

// parseLoadavgStruct reads a struct loadavg: three fixed-point uint32
// values, then (aligned) the long they are scaled by.
func parseLoadavgStruct(raw []byte) ([3]float64, bool) {
	var out [3]float64
	if len(raw) < 24 {
		return out, false
	}
	scale := int64(binary.LittleEndian.Uint64(raw[16:24]))
	if scale <= 0 {
		return out, false
	}
	for i := range out {
		out[i] = float64(binary.LittleEndian.Uint32(raw[4*i:])) / float64(scale)
	}
	return out, true
}

// cString reads a NUL-terminated byte array.
func cString(b []byte) string {
	s := string(b)
	if i := strings.IndexByte(s, 0); i >= 0 {
		return s[:i]
	}
	return s
}
