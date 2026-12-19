//go:build linux || darwin || freebsd

package agent

import (
	"sort"
	"strings"

	"github.com/achedon12/croncrow/internal/protocol"
)

// diskFS lists the file system types worth reporting: those that hold
// data on a disk. Virtual ones (proc, tmpfs, overlay, squashfs…) are left
// out, and so are network ones, whose statfs can hang when the server is
// gone.
var diskFS = map[string]bool{
	"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true, "bcachefs": true,
	"f2fs": true, "jfs": true, "reiserfs": true, "nilfs2": true, "vfat": true, "exfat": true, "ntfs": true,
	"ntfs3": true, "fuseblk": true, "hfsplus": true,
	// macOS and FreeBSD.
	"apfs": true, "hfs": true, "ufs": true, "msdos": true, "msdosfs": true,
}

// skippedMounts are the places container engines mount their layers and
// volumes: the space is the host file system's, already counted.
var skippedMounts = []string{"/var/lib/docker/", "/var/lib/containers/", "/var/lib/kubelet/", "/snap/",
	"/System/Volumes/", "/private/var/vm", "/Library/Developer/CoreSimulator/"}

// mountEntry is a mounted file system.
type mountEntry struct {
	Mount  string
	FSType string
	// Device tells file systems apart: the same one mounted twice (bind
	// mounts, btrfs subvolumes) is reported once.
	Device string
}

// keepMount reports whether a mount point is worth reporting.
func keepMount(m mountEntry) bool {
	if !diskFS[m.FSType] || m.Mount == "" || len(m.Mount) > protocol.MaxMountPath || !strings.HasPrefix(m.Mount, "/") {
		return false
	}
	if m.Mount == "/System/Volumes/Data" {
		return true // macOS: the volume that holds the data
	}
	for _, p := range skippedMounts {
		if strings.HasPrefix(m.Mount+"/", p) || strings.HasPrefix(m.Mount, p) {
			return false
		}
	}
	return true
}

// pickMounts keeps the mounts worth reporting, once per device, at most
// protocol.MaxHealthDisks, the shortest mount point first.
func pickMounts(all []mountEntry) []mountEntry {
	kept := make([]mountEntry, 0, len(all))
	for _, m := range all {
		if keepMount(m) {
			kept = append(kept, m)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool {
		if len(kept[i].Mount) != len(kept[j].Mount) {
			return len(kept[i].Mount) < len(kept[j].Mount)
		}
		return kept[i].Mount < kept[j].Mount
	})
	seen := map[string]bool{}
	out := kept[:0]
	for _, m := range kept {
		if m.Device != "" {
			if seen[m.Device] {
				continue
			}
			seen[m.Device] = true
		}
		out = append(out, m)
		if len(out) == protocol.MaxHealthDisks {
			break
		}
	}
	return out
}

// spaceFunc returns the total, free and available (to users other than
// root) bytes of the file system mounted at path.
type spaceFunc func(path string) (total, free, avail int64, ok bool)

// diskUsages measures each mount with space.
func diskUsages(mounts []mountEntry, space spaceFunc) []protocol.DiskUsage {
	var out []protocol.DiskUsage
	for _, m := range pickMounts(mounts) {
		total, free, avail, ok := space(m.Mount)
		if !ok || total <= 0 || free < 0 || free > total {
			continue
		}
		if avail < 0 {
			avail = 0 // FreeBSD: below zero when root dug into its reserve
		}
		out = append(out, protocol.DiskUsage{Mount: m.Mount, FSType: m.FSType, TotalBytes: total, UsedBytes: total - free, AvailableBytes: avail})
	}
	return out
}
