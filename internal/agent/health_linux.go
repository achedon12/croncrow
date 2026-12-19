package agent

import (
	"golang.org/x/sys/unix"

	"github.com/achedon12/croncrow/internal/protocol"
)

func collectHealth() *protocol.HostHealth { return procHealth("/", statfsSpace) }

// statfsSpace measures a file system with statfs(2).
func statfsSpace(path string) (total, free, avail int64, ok bool) {
	var st unix.Statfs_t
	if unix.Statfs(path, &st) != nil {
		return 0, 0, 0, false
	}
	bs := int64(st.Bsize)
	return int64(st.Blocks) * bs, int64(st.Bfree) * bs, int64(st.Bavail) * bs, true
}
