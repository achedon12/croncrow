//go:build !windows

package agent

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/achedon12/croncrow/internal/plist"
)

// osInfo returns the system's name (/etc/os-release, or macOS's
// SystemVersion.plist) and the kernel release.
func osInfo(root string) (name, kernel string) {
	if b, err := os.ReadFile(filepath.Join(root, "proc/sys/kernel/osrelease")); err == nil {
		kernel = strings.TrimSpace(string(b))
	} else if root == "" || root == "/" {
		kernel = unameRelease()
	}
	return osName(root, runtime.GOOS), kernel
}

// unameRelease is the kernel release from uname(2): FreeBSD's
// "14.2-RELEASE", Darwin's "24.2.0".
func unameRelease() string {
	var u unix.Utsname
	if unix.Uname(&u) != nil {
		return ""
	}
	return unix.ByteSliceToString(u.Release[:])
}

// defaultOSName is the name reported when the system does not say more.
func defaultOSName(goos string) string {
	switch goos {
	case "darwin":
		return "macOS"
	case "freebsd":
		return "FreeBSD"
	}
	return "Linux"
}

func osName(root, goos string) string {
	if goos == "darwin" {
		if n := macOSName(root); n != "" {
			return n
		}
	}
	name := defaultOSName(goos)
	f, err := os.Open(filepath.Join(root, "etc/os-release"))
	if err != nil {
		return name
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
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

// macOSName reads the product name and version macOS records, e.g.
// "macOS 15.2".
func macOSName(root string) string {
	f, err := os.Open(filepath.Join(root, "System/Library/CoreServices/SystemVersion.plist"))
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 64*1024))
	if err != nil {
		return ""
	}
	v, err := plist.Decode(data)
	if err != nil {
		return ""
	}
	m, _ := plist.Dict(v)
	name, ver := plist.String(m, "ProductName"), plist.String(m, "ProductVersion")
	if name == "" {
		return ""
	}
	return strings.TrimSpace(name + " " + ver)
}

// Timezone returns the host's IANA zone name, "UTC" when unknown.
func Timezone(root string) string {
	if tz := os.Getenv("TZ"); tz != "" && (root == "" || root == "/") {
		return strings.TrimPrefix(tz, ":")
	}
	// Debian's /etc/timezone, FreeBSD's /var/db/zoneinfo (written by
	// tzsetup, where /etc/localtime is a copy rather than a link).
	for _, p := range []string{"etc/timezone", "var/db/zoneinfo"} {
		if b, err := os.ReadFile(filepath.Join(root, p)); err == nil {
			if tz := strings.TrimSpace(string(b)); tz != "" {
				return tz
			}
		}
	}
	if target, err := os.Readlink(filepath.Join(root, "etc/localtime")); err == nil {
		// /usr/share/zoneinfo/Europe/Paris, or on macOS
		// /var/db/timezone/zoneinfo/Europe/Paris.
		if i := strings.LastIndex(target, "zoneinfo/"); i >= 0 {
			return target[i+len("zoneinfo/"):]
		}
	}
	return "UTC"
}
