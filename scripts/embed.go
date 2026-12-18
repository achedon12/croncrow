// Package scripts embeds the agent installers served at /install.sh and
// /install-windows.ps1.
package scripts

import _ "embed"

// InstallSh is scripts/install.sh.
//
//go:embed install.sh
var InstallSh []byte

// InstallWindowsPs1 is scripts/install-windows.ps1.
//
//go:embed install-windows.ps1
var InstallWindowsPs1 []byte
