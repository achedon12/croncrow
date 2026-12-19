package api

import (
	"crypto/tls"
	"net/http/httptest"
	"testing"
)

func TestSecureCookieDecision(t *testing.T) {
	proxies, err := ParseTrustedProxies("10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, mode, remote, proto string
		tls, want                 bool
	}{
		{"auto, plain http on localhost", "auto", "127.0.0.1:5000", "", false, false},
		{"auto, direct TLS", "auto", "127.0.0.1:5000", "", true, true},
		{"auto, trusted proxy reporting https", "auto", "10.0.0.1:5000", "https", false, true},
		{"auto, trusted proxy reporting http", "auto", "10.0.0.1:5000", "http", false, false},
		{"auto, client claiming https", "auto", "203.0.113.9:5000", "HTTPS", false, true},
		{"true, plain http", "true", "127.0.0.1:5000", "", false, true},
		{"false, direct TLS", "false", "127.0.0.1:5000", "", true, false},
		{"false, proxy reporting https", "false", "10.0.0.1:5000", "https", false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := &Server{Config: &Config{SecureCookies: c.mode, TrustedProxies: proxies}}
			r := httptest.NewRequest("GET", "/api/session", nil)
			r.RemoteAddr = c.remote
			if c.proto != "" {
				r.Header.Set("X-Forwarded-Proto", c.proto)
			}
			if c.tls {
				r.TLS = &tls.ConnectionState{}
			}
			if got := s.secureCookie(r); got != c.want {
				t.Fatalf("secureCookie = %t, want %t", got, c.want)
			}
		})
	}
}
