//go:build !windows

package agent

// Default paths.
const (
	DefaultConfigPath = "/etc/croncrow/agent.yml"
	DefaultStateDir   = "/var/lib/croncrow"
)
