//go:build !windows && !darwin && !freebsd

package agent

// Default paths.
const (
	DefaultConfigPath = "/etc/croncrow/agent.yml"
	DefaultStateDir   = "/var/lib/croncrow"
)
