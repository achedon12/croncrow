package agent

// Default paths: the configuration and the state under ProgramData, where
// scripts/install-windows.ps1 lets only SYSTEM and Administrators in.
const (
	DefaultConfigPath = `C:\ProgramData\Croncrow\agent.yml`
	DefaultStateDir   = `C:\ProgramData\Croncrow\state`
)
