package agent

import (
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/sys/windows/registry"

	"github.com/achedon12/croncrow/internal/schtasks"
)

// osInfo returns the Windows edition and version, e.g. "Windows Server
// 2022 Datacenter 21H2", and the full build number, e.g. 10.0.20348.2340.
func osInfo(string) (name, kernel string) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE)
	if err != nil {
		return "Windows", ""
	}
	defer func() { _ = k.Close() }()
	name, _, _ = k.GetStringValue("ProductName")
	if name == "" {
		name = "Windows"
	}
	build, _, _ := k.GetStringValue("CurrentBuildNumber")
	// Windows 11 still calls itself Windows 10 there: build 22000 and
	// later are Windows 11.
	if n, err := strconv.Atoi(build); err == nil && n >= 22000 && strings.HasPrefix(name, "Windows 10") {
		name = "Windows 11" + strings.TrimPrefix(name, "Windows 10")
	}
	if v, _, err := k.GetStringValue("DisplayVersion"); err == nil && v != "" {
		name += " " + v
	}
	major, _, err1 := k.GetIntegerValue("CurrentMajorVersionNumber")
	minor, _, err2 := k.GetIntegerValue("CurrentMinorVersionNumber")
	ubr, _, err3 := k.GetIntegerValue("UBR")
	switch {
	case err1 == nil && err2 == nil && err3 == nil && build != "":
		kernel = fmt.Sprintf("%d.%d.%s.%d", major, minor, build, ubr)
	case build != "":
		kernel = build
	}
	return name, kernel
}

// Timezone returns the IANA name of the host's time zone, from its
// Windows name in the registry; "UTC" when unknown.
func Timezone(string) string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\TimeZoneInformation`, registry.QUERY_VALUE)
	if err != nil {
		return "UTC"
	}
	defer func() { _ = k.Close() }()
	name, _, err := k.GetStringValue("TimeZoneKeyName")
	if err != nil {
		return "UTC"
	}
	if tz := schtasks.IANAZone(strings.TrimRight(name, "\x00")); tz != "" {
		return tz
	}
	return "UTC"
}
