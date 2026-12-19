package github

import (
	"errors"
	"net"
)

// ErrBlockedAddress: the API's address is not one the client may reach.
var ErrBlockedAddress = errors.New("the GitHub API address is not allowed (a private or local address: set CRONCROW_GITHUB_ALLOW_PRIVATE=true for a GitHub Enterprise Server on a private network)")

var (
	cgnat    = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}
	metadata = []net.IP{net.ParseIP("100.100.100.200"), net.ParseIP("fd00:ec2::254")}
)

// CheckIP decides whether the client may connect to ip. Unspecified,
// loopback, link-local (where cloud metadata services live), multicast
// and the known metadata addresses are always refused; private ranges
// (RFC 1918, fc00::/7) and CGNAT (100.64.0.0/10) unless allowPrivate.
func CheckIP(ip net.IP, allowPrivate bool) error {
	if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return ErrBlockedAddress
	}
	for _, m := range metadata {
		if ip.Equal(m) {
			return ErrBlockedAddress
		}
	}
	if !allowPrivate && (ip.IsPrivate() || cgnat.Contains(ip)) {
		return ErrBlockedAddress
	}
	return nil
}
