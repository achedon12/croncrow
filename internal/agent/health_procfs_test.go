//go:build linux

package agent

import (
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/protocol"
)

func TestProcHealth(t *testing.T) {
	var asked []string
	space := func(path string) (int64, int64, int64, bool) {
		asked = append(asked, path)
		if path == "/boot/efi" {
			return 0, 0, 0, false // cannot be measured: left out
		}
		// 100 GB, 40 GB free, 35 GB available to users.
		return 100e9, 40e9, 35e9, true
	}
	h := procHealth("testdata/health", space)
	if h.MemoryTotalBytes == nil || *h.MemoryTotalBytes != 16303428*1024 || h.MemoryAvailableBytes == nil || *h.MemoryAvailableBytes != 8151714*1024 {
		t.Fatalf("memory = %v / %v", h.MemoryTotalBytes, h.MemoryAvailableBytes)
	}
	if h.SwapTotalBytes == nil || *h.SwapTotalBytes != 2097148*1024 || *h.SwapFreeBytes != 1048574*1024 {
		t.Fatalf("swap = %v / %v", h.SwapTotalBytes, h.SwapFreeBytes)
	}
	if h.Load1 == nil || *h.Load1 != 0.52 || *h.Load5 != 1.04 || *h.Load15 != 2.10 {
		t.Fatalf("load = %v %v %v", h.Load1, h.Load5, h.Load15)
	}
	// Virtual, network and container file systems are left out, the
	// second subvolume of the same btrfs device and the bind mount too
	// (the shortest mount point of a device is kept).
	want := "/ /srv /boot/efi /mnt/my disk"
	if got := strings.Join(asked, " "); got != want {
		t.Fatalf("measured %q, want %q", got, want)
	}
	if len(h.Disks) != 3 {
		t.Fatalf("disks = %+v", h.Disks)
	}
	d := h.Disks[0]
	if d.Mount != "/" || d.FSType != "ext4" || d.TotalBytes != 100e9 || d.UsedBytes != 60e9 || d.AvailableBytes != 35e9 {
		t.Fatalf("root = %+v", d)
	}
	if p := d.UsedPercent(); p < 63.15 || p > 63.17 {
		t.Fatalf("used percent = %v, want 60/95", p)
	}
}

func TestProcHealthMissingFiles(t *testing.T) {
	h := procHealth(t.TempDir(), func(string) (int64, int64, int64, bool) { return 1, 1, 1, true })
	if h.MemoryTotalBytes != nil || h.Load1 != nil || len(h.Disks) != 0 {
		t.Fatalf("health from nothing = %+v", h)
	}
}

func TestParseMeminfoAndLoadavg(t *testing.T) {
	m := parseMeminfo(strings.NewReader("MemTotal: abc kB\nMemAvailable:   1 kB\nnot a line\nSwapTotal: 99999999999999999999 kB\n"))
	if m["MemTotal"] != nil || m["SwapTotal"] != nil || m["MemAvailable"] == nil || *m["MemAvailable"] != 1024 {
		t.Fatalf("meminfo = %v", m)
	}
	for _, bad := range []string{"", "1 2", "a b c", "-1 0 0", "NaN 1 1"} {
		if _, ok := parseLoadavg(bad); ok {
			t.Errorf("loadavg %q accepted", bad)
		}
	}
}

func TestPickMountsCaps(t *testing.T) {
	var all []mountEntry
	for i := 0; i < 50; i++ {
		all = append(all, mountEntry{Mount: "/data/" + strings.Repeat("x", i), FSType: "xfs"})
	}
	all = append(all, mountEntry{Mount: "/" + strings.Repeat("y", protocol.MaxMountPath), FSType: "xfs"})
	got := pickMounts(all)
	if len(got) != protocol.MaxHealthDisks {
		t.Fatalf("kept %d mounts", len(got))
	}
	for _, m := range got {
		if len(m.Mount) > protocol.MaxMountPath {
			t.Fatalf("kept %q", m.Mount)
		}
	}
	if unescapeMount(`/a\040b\134c\04`) != `/a b\c\04` {
		t.Fatalf("unescape = %q", unescapeMount(`/a\040b\134c\04`))
	}
}

func TestHealthOfThisMachine(t *testing.T) {
	h := Health()
	if h == nil || h.CPUs <= 0 {
		t.Fatalf("health = %+v", h)
	}
}
