package agent

// Default paths. /etc and /var are /private/etc and /private/var, both
// root's; /usr/local is not used for the configuration, as Homebrew may
// give it to an admin user.
const (
	DefaultConfigPath = "/etc/croncrow/agent.yml"
	DefaultStateDir   = "/var/db/croncrow"
)
