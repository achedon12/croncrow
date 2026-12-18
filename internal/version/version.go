// Package version holds the build version, injected at link time with
// -ldflags "-X github.com/achedon12/croncrow/internal/version.Version=1.2.3".
package version

// Version is the running build version. "dev" when not set at build time.
var Version = "dev"
