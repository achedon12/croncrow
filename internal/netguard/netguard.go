// Package netguard checks every outgoing connection: dialers and HTTP
// clients that check each address after DNS resolution, so neither a DNS
// answer that changes nor a redirect can reach this machine, the local
// network or a cloud metadata service unless the policy allows it.
package netguard

import (
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

// ErrBlocked is returned when a connection would reach a refused address.
var ErrBlocked = errors.New("destination address not allowed")

var (
	cgnat    = netip.MustParsePrefix("100.64.0.0/10")
	metadata = []netip.Addr{netip.MustParseAddr("100.100.100.200"), netip.MustParseAddr("fd00:ec2::254")}
)

// Policy says which addresses beyond public ones a client may reach.
type Policy struct {
	// AllowPrivate lets connections reach private networks: RFC 1918,
	// fc00::/7 and 100.64.0.0/10 (CGNAT, used by Tailscale), for a
	// self-hosted service on the local network.
	AllowPrivate bool
	// AllowLoopback lets connections reach this machine (tests only).
	AllowLoopback bool
}

// Check refuses an address that is not public: unspecified, multicast,
// link-local (169.254.0.0/16, where cloud metadata services live, and
// fe80::/10), the known metadata addresses, loopback, and private
// networks unless the policy allows them.
func (p Policy) Check(ip netip.Addr) error {
	ip = ip.Unmap()
	switch {
	case !ip.IsValid(), ip.IsUnspecified(), ip.IsMulticast(), ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(), ip.IsInterfaceLocalMulticast():
		return ErrBlocked
	case ip.IsLoopback() && !p.AllowLoopback:
		return ErrBlocked
	case (ip.IsPrivate() || cgnat.Contains(ip)) && !p.AllowPrivate:
		return ErrBlocked
	}
	for _, m := range metadata {
		if ip == m {
			return ErrBlocked
		}
	}
	return nil
}

// Dialer returns a dialer under policy: every address it connects to,
// after DNS resolution, is checked first, and a refused one is never
// connected to (the error wraps ErrBlocked). timeout bounds a connection.
// Every outgoing connection that is not HTTP goes through it.
func Dialer(p Policy, timeout time.Duration) *net.Dialer {
	return &net.Dialer{
		Timeout: timeout,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return ErrBlocked
			}
			return p.Check(ap.Addr())
		},
	}
}

// Client returns an HTTP client under policy: every resolved address is
// checked when connecting, redirects are never followed (a 3xx is
// answered as it is), no proxy is used, and a request takes at most
// timeout. tlsConfig may be nil.
func Client(p Policy, timeout time.Duration, tlsConfig *tls.Config) *http.Client {
	dialer := Dialer(p, 5*time.Second)
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           dialer.DialContext,
			TLSClientConfig:       tlsConfig,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: timeout,
			MaxIdleConns:          4,
			IdleConnTimeout:       30 * time.Second,
		},
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
