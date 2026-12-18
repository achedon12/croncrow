package agent

import (
	"context"
	"sync"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/version"
)

// ClusterLogSource is the log source shown for an agent in cluster mode.
const ClusterLogSource = "kubernetes"

// DefaultClusterName is the host name of a cluster without hostname set.
const DefaultClusterName = "kubernetes"

// ClusterHostInfo describes a cluster as the agent's host, in cluster
// mode: its name, "Kubernetes" and the API server's version (asked at
// most once an hour), and the zone of CronJobs without their own.
func ClusterHostInfo(cfg *Config, serverVersion func(context.Context) (string, error)) func() protocol.HostInfo {
	var mu sync.Mutex
	var ver string
	var checked time.Time
	return func() protocol.HostInfo {
		mu.Lock()
		defer mu.Unlock()
		if serverVersion != nil && time.Since(checked) > time.Hour {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if v, err := serverVersion(ctx); err == nil {
				ver, checked = v, time.Now()
			}
			cancel()
		}
		name := cfg.Hostname
		if name == "" {
			name = DefaultClusterName
		}
		os := "Kubernetes"
		if ver != "" {
			os += " " + ver
		}
		return protocol.HostInfo{
			Hostname: name, OS: os, Arch: arch(), Timezone: cfg.Kubernetes.Timezone,
			AgentVersion: version.Version, LogSource: ClusterLogSource,
		}
	}
}
