package netguard

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestCheck(t *testing.T) {
	blockedAlways := []string{
		"0.0.0.0", "::", "169.254.169.254", "169.254.0.1", "fe80::1", "224.0.0.1", "ff02::1", "100.100.100.200", "fd00:ec2::254",
	}
	loopback := []string{"127.0.0.1", "127.8.9.10", "::1", "::ffff:127.0.0.1"}
	private := []string{"10.0.0.1", "172.16.5.4", "172.31.255.255", "192.168.1.10", "fc00::1", "fd12:3456::1", "100.64.0.1", "100.127.255.254", "::ffff:10.1.2.3"}
	public := []string{"1.1.1.1", "8.8.8.8", "172.32.0.1", "100.128.0.1", "2606:4700::1111", "192.0.2.10"}
	check := func(p Policy, addrs []string, blocked bool) {
		t.Helper()
		for _, a := range addrs {
			err := p.Check(netip.MustParseAddr(a))
			if blocked != errors.Is(err, ErrBlocked) {
				t.Errorf("%+v %s: %v", p, a, err)
			}
		}
	}
	for _, p := range []Policy{{}, {AllowPrivate: true}, {AllowLoopback: true}, {AllowPrivate: true, AllowLoopback: true}} {
		check(p, blockedAlways, true)
		check(p, public, false)
		check(p, loopback, !p.AllowLoopback)
		check(p, private, !p.AllowPrivate)
	}
	if !errors.Is(Policy{}.Check(netip.Addr{}), ErrBlocked) {
		t.Error("an invalid address passes")
	}
}

func TestClient(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "http://10.0.0.1/", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	// Public addresses only: the test server, on 127.0.0.1, is refused
	// before any byte is sent.
	_, err := Client(Policy{AllowPrivate: true}, 2*time.Second, nil).Get(srv.URL)
	if !errors.Is(err, ErrBlocked) || hits != 0 {
		t.Fatalf("loopback: %v, %d hits", err, hits)
	}
	c := Client(Policy{AllowLoopback: true}, 2*time.Second, nil)
	res, err := c.Get(srv.URL)
	if err != nil || res.StatusCode != http.StatusNoContent {
		t.Fatalf("%v %v", res, err)
	}
	res.Body.Close()
	// A redirect, here to a private address, is answered, not followed.
	res, err = c.Get(srv.URL + "/moved")
	if err != nil || res.StatusCode != http.StatusFound {
		t.Fatalf("%v %v", res, err)
	}
	res.Body.Close()
	// Link-local addresses, where metadata services answer, never.
	if _, err := c.Get("http://169.254.169.254/latest/meta-data/"); !errors.Is(err, ErrBlocked) {
		t.Fatalf("metadata: %v", err)
	}
}

func TestDialer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	if _, err := Dialer(Policy{AllowPrivate: true}, time.Second).Dial("tcp", ln.Addr().String()); !errors.Is(err, ErrBlocked) {
		t.Fatalf("loopback: %v", err)
	}
	if _, err := Dialer(Policy{AllowPrivate: true, AllowLoopback: true}, time.Second).Dial("tcp", "169.254.169.254:80"); !errors.Is(err, ErrBlocked) {
		t.Fatalf("metadata: %v", err)
	}
	c, err := Dialer(Policy{AllowLoopback: true}, time.Second).Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
}
