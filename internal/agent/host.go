package agent

import (
	"os"
	"runtime"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/version"
)

// HostInfo collects facts about the machine. root is "/" in production.
func HostInfo(root, hostnameOverride string) protocol.HostInfo {
	h := protocol.HostInfo{
		Arch:         arch(),
		AgentVersion: version.Version,
		Timezone:     Timezone(root),
	}
	h.OS, h.Kernel = osInfo(root)
	h.Hostname = hostnameOverride
	if h.Hostname == "" {
		h.Hostname, _ = os.Hostname()
	}
	return h
}

func arch() string {
	if runtime.GOARCH == "arm" {
		return "armv7"
	}
	return runtime.GOARCH
}
