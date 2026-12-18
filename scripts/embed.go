// Package scripts embeds the agent installer served at /install.sh.
package scripts

import _ "embed"

// InstallSh is scripts/install.sh.
//
//go:embed install.sh
var InstallSh []byte
