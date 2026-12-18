//go:build !windows

package agent

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// osInfo returns the distribution's name (/etc/os-release) and the kernel
// release.
func osInfo(root string) (name, kernel string) {
	if b, err := os.ReadFile(filepath.Join(root, "proc/sys/kernel/osrelease")); err == nil {
		kernel = strings.TrimSpace(string(b))
	}
	return osName(root), kernel
}

func osName(root string) string {
	f, err := os.Open(filepath.Join(root, "etc/os-release"))
	if err != nil {
		return "Linux"
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	name := "Linux"
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"'`)
		switch k {
		case "PRETTY_NAME":
			return v
		case "NAME":
			name = v
		}
	}
	return name
}

// Timezone returns the host's IANA zone name, "UTC" when unknown.
func Timezone(root string) string {
	if tz := os.Getenv("TZ"); tz != "" && (root == "" || root == "/") {
		return strings.TrimPrefix(tz, ":")
	}
	if b, err := os.ReadFile(filepath.Join(root, "etc/timezone")); err == nil {
		if tz := strings.TrimSpace(string(b)); tz != "" {
			return tz
		}
	}
	if target, err := os.Readlink(filepath.Join(root, "etc/localtime")); err == nil {
		if i := strings.Index(target, "zoneinfo/"); i >= 0 {
			return target[i+len("zoneinfo/"):]
		}
	}
	return "UTC"
}
