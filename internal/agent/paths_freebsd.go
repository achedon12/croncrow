package agent

// Default paths, where FreeBSD puts the files of software it does not
// ship: the configuration under /usr/local/etc, the state under /var/db.
const (
	DefaultConfigPath = "/usr/local/etc/croncrow/agent.yml"
	DefaultStateDir   = "/var/db/croncrow"
)
