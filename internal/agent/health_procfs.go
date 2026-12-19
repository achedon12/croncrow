//go:build linux

package agent

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/achedon12/croncrow/internal/protocol"
)

// procHealth reads the health of a Linux system whose /proc is under
// root ("/" on the host itself), measuring the file systems with space.
func procHealth(root string, space spaceFunc) *protocol.HostHealth {
	h := &protocol.HostHealth{}
	if f, err := os.Open(filepath.Join(root, "proc/meminfo")); err == nil {
		mem := parseMeminfo(io.LimitReader(f, 64<<10))
		_ = f.Close()
		h.MemoryTotalBytes, h.MemoryAvailableBytes = mem["MemTotal"], mem["MemAvailable"]
		h.SwapTotalBytes, h.SwapFreeBytes = mem["SwapTotal"], mem["SwapFree"]
	}
	if b, err := os.ReadFile(filepath.Join(root, "proc/loadavg")); err == nil {
		if l, ok := parseLoadavg(string(b)); ok {
			h.Load1, h.Load5, h.Load15 = &l[0], &l[1], &l[2]
		}
	}
	if f, err := os.Open(filepath.Join(root, "proc/self/mountinfo")); err == nil {
		mounts := parseMountinfo(io.LimitReader(f, 4<<20))
		_ = f.Close()
		h.Disks = diskUsages(mounts, space)
	}
	return h
}

// parseMeminfo reads the values of /proc/meminfo, in bytes, of the keys
// the agent reports.
func parseMeminfo(r io.Reader) map[string]*int64 {
	out := map[string]*int64{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		key, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		switch key {
		case "MemTotal", "MemAvailable", "SwapTotal", "SwapFree":
		default:
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		n, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil || n < 0 || n > 1<<52 {
			continue
		}
		if len(fields) > 1 && fields[1] == "kB" {
			n *= 1024
		}
		out[key] = &n
	}
	return out
}

// parseLoadavg reads the three load averages of /proc/loadavg.
func parseLoadavg(s string) ([3]float64, bool) {
	var out [3]float64
	fields := strings.Fields(s)
	if len(fields) < 3 {
		return out, false
	}
	for i := range out {
		v, err := strconv.ParseFloat(fields[i], 64)
		if err != nil || !(v >= 0 && v <= 1e6) {
			return out, false
		}
		out[i] = v
	}
	return out, true
}

// parseMountinfo reads /proc/self/mountinfo: per line, the mount ID,
// the parent ID, major:minor, the root, the mount point, options,
// optional fields up to "-", then the file system type and the source.
func parseMountinfo(r io.Reader) []mountEntry {
	var out []mountEntry
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 64<<10)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		sep := -1
		for i := 6; i < len(fields); i++ {
			if fields[i] == "-" {
				sep = i
				break
			}
		}
		if len(fields) < 5 || sep < 0 || sep+2 >= len(fields) {
			continue
		}
		device := fields[2]
		if src := fields[sep+2]; strings.HasPrefix(src, "/dev/") {
			device = src // btrfs subvolumes have a major:minor of their own
		}
		out = append(out, mountEntry{Mount: unescapeMount(fields[4]), FSType: fields[sep+1], Device: device})
	}
	return out
}

// unescapeMount decodes the octal escapes (\040 for a space) of a mount
// point.
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
