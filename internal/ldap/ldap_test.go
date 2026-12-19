package ldap

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/ldap/ldaptest"
	"github.com/achedon12/croncrow/internal/netguard"
)

// loopback is the policy of the tests: the fake directory is on 127.0.0.1.
var loopback = netguard.Policy{AllowLoopback: true}

func TestBERRoundTrip(t *testing.T) {
	for _, v := range []int64{0, 1, 127, 128, 255, 256, 65535, 1 << 31, -1, -128, -129} {
		p, err := decode(berInteger(v))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := p.integer(); err != nil || got != v {
			t.Errorf("integer %d = %d %v", v, got, err)
		}
	}
	long := strings.Repeat("x", 70000)
	p, err := decode(berSequence(berString("a"), berString(long), berBool(true)))
	if err != nil || len(p.children) != 3 || string(p.children[1].value) != long {
		t.Fatalf("sequence = %+v %v", p, err)
	}
}

func TestBERMalformed(t *testing.T) {
	deep := []byte{}
	for range 40 {
		deep = tlv(classUniversal, true, tagSequence, deep)
	}
	for name, b := range map[string][]byte{
		"empty":             {},
		"one byte":          {0x30},
		"length past end":   {0x04, 0x05, 'a'},
		"indefinite length": {0x30, 0x80, 0x00, 0x00},
		"5-byte length":     {0x04, 0x85, 0, 0, 0, 0, 1},
		"huge length":       {0x04, 0x84, 0x7f, 0xff, 0xff, 0xff},
		"high tag number":   {0x1f, 0x81, 0x01, 0x00},
		"child past parent": {0x30, 0x03, 0x04, 0x05, 'a'},
		"trailing bytes":    {0x04, 0x01, 'a', 0x00},
		"too deep":          deep,
	} {
		if _, err := decode(b); err == nil {
			t.Errorf("%s: decoded", name)
		}
	}
	if _, err := (&packet{}).integer(); err == nil {
		t.Error("empty integer read")
	}
	if _, err := (&packet{value: make([]byte, 9)}).integer(); err == nil {
		t.Error("9-byte integer read")
	}
}

// TestBERFuzz decodes random and mutated input: errors, never a panic.
func TestBERFuzz(t *testing.T) {
	seed := berSequence(berInteger(7), tlv(classApplication, true, 4, berString("cn=a,dc=x"),
		berSequence(berSequence(berString("mail"), tlv(classUniversal, true, tagSet, berString("a@x"))))))
	r := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		b := bytes.Clone(seed)
		for range 1 + r.IntN(4) {
			switch r.IntN(3) {
			case 0:
				b[r.IntN(len(b))] = byte(r.IntN(256))
			case 1:
				b = b[:r.IntN(len(b))]
			case 2:
				i := r.IntN(len(b))
				b = append(b[:i], append([]byte{byte(r.IntN(256))}, b[i:]...)...)
			}
			if len(b) == 0 {
				break
			}
		}
		if p, err := decode(b); err == nil && len(p.children) > 1 {
			if e := p.children[1]; e.is(classApplication, true, 4) {
				_, _ = parseEntry(e)
			}
			_ = resultOf(p.children[1])
		}
		_, _ = readMessage(bufio.NewReader(bytes.NewReader(b)), MaxMessageSize)
	}
	for range 5000 {
		b := make([]byte, r.IntN(64))
		for i := range b {
			b[i] = byte(r.IntN(256))
		}
		_, _ = decode(b)
	}
}

func TestReadMessageBounded(t *testing.T) {
	// Announces 2 MB: refused before reading it.
	b := []byte{0x30, 0x83, 0x20, 0x00, 0x00}
	if _, err := readMessage(bufio.NewReader(bytes.NewReader(b)), MaxMessageSize); err == nil {
		t.Fatal("2 MB message accepted")
	}
	b = []byte{0x30, 0x02, 0x04}
	if _, err := readMessage(bufio.NewReader(bytes.NewReader(b)), MaxMessageSize); err == nil {
		t.Fatal("short message accepted")
	}
}

func TestCompileFilter(t *testing.T) {
	ok := map[string]string{
		"(uid=jane)":                          "a30b040375696404046a616e65",
		"(uid=*)":                             "870375696",
		"(cn=J*n\\2a*e)":                      "a4",
		"(&(objectClass=person)(uid=a\\29b))": "a0",
		"(|(a=1)(b>=2)(c<=3)(d~=4))":          "a1",
		"(!(uid=x))":                          "a2",
		"(member:1.2.840.113556.1.4.1941:=cn=a,dc=x)": "a9",
		"(:dn:2.5.13.5:=x)":                           "a9",
		"(uid=)":                                      "a3",
		"(cn;lang-fr=x)":                              "a3",
		"(2.5.4.3=x)":                                 "a3",
		"(uid=caf\\c3\\a9)":                           "a3",
	}
	for f, prefix := range ok {
		b, err := CompileFilter(f)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		if !strings.HasPrefix(hex.EncodeToString(b), prefix) {
			t.Errorf("%s = %x", f, b)
		}
	}
	for _, f := range []string{
		"", "uid=a", "(uid=a", "(uid=a))", "(uid=a)(uid=b)", "(&)", "(|)", "(!)", "(uid=a(b)", "(uid=a\\)", "(uid=a\\4)",
		"(uid=a\\zz)", "(=a)", "(1uid=a)", "(u id=a)", "(uid=a**b)", "(uid>=a*)", "(uid~=*)", "(uid=a\x00)",
		"(:=a)", "(uid:dn:rule:extra:=a)", "(uid:=a*)", "(cn;=x)", "(01.2=x)",
		strings.Repeat("(!", 20) + "(a=b)" + strings.Repeat(")", 20),
		"(uid=" + strings.Repeat("a", MaxFilterLength) + ")",
	} {
		if _, err := CompileFilter(f); err == nil {
			t.Errorf("%q compiled", f)
		}
	}
	// Equality with an escaped value: the value is the decoded bytes.
	b, _ := CompileFilter("(uid=a\\2a\\28)")
	if !bytes.Equal(b, tlv(classContext, true, filterEquality, berString("uid"), berString("a*("))) {
		t.Errorf("escaped value = %x", b)
	}
}

// TestEscapeFilterInjection substitutes hostile names into a template:
// the filter keeps its structure, an equality on the whole name.
func TestEscapeFilterInjection(t *testing.T) {
	tmpl := "(&(objectClass=person)(uid={username}))"
	for _, name := range []string{
		"*", "*)(uid=*", "admin)(|(uid=*", "admin)(&)", "a\\", "x\x00y", "\\2a", "jöhn", "(", ")",
		strings.Repeat("*)(", 1000), "a\x01b\x7f",
	} {
		f := strings.ReplaceAll(tmpl, "{username}", EscapeFilter(name))
		for _, c := range []string{"*", "(", ")"} {
			if strings.Count(EscapeFilter(name), c) != 0 {
				t.Errorf("%q escaped to %q, which holds %s", name, EscapeFilter(name), c)
			}
		}
		b, err := CompileFilter(f)
		if len(f) > MaxFilterLength {
			if err == nil {
				t.Errorf("%d bytes compiled", len(f))
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", name, err)
			continue
		}
		want := tlv(classContext, true, filterAnd,
			tlv(classContext, true, filterEquality, berString("objectClass"), berString("person")),
			tlv(classContext, true, filterEquality, berString("uid"), berString(name)))
		if !bytes.Equal(b, want) {
			t.Errorf("%q: filter %x, want %x", name, b, want)
		}
	}
}

func TestEscapeDN(t *testing.T) {
	for in, want := range map[string]string{
		"jane":           "jane",
		"a,b":            "a\\,b",
		"x+y=z":          "x\\+y\\=z",
		" lead":          "\\ lead",
		"#hash":          "\\#hash",
		"trail ":         "trail\\ ",
		`q"<>;\`:         `q\"\<\>\;\\`,
		"nul\x00":        "nul\\00",
		"é":              "\\c3\\a9",
		"admin,dc=other": "admin\\,dc\\=other",
	} {
		if got := EscapeDN(in); got != want {
			t.Errorf("EscapeDN(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeDN(t *testing.T) {
	a := NormalizeDN("CN=Ops Team, OU=Groups,DC=Example,DC=com")
	if a != "cn=ops team,ou=groups,dc=example,dc=com" {
		t.Fatalf("normalized = %q", a)
	}
	if NormalizeDN("cn=a\\,b,dc=x") != NormalizeDN("CN=A\\2cB, dc=X") {
		t.Errorf("escapes: %q vs %q", NormalizeDN("cn=a\\,b,dc=x"), NormalizeDN("CN=A\\2cB, dc=X"))
	}
	if NormalizeDN("cn=a,dc=x") == NormalizeDN("cn=a\\,dc=x") {
		t.Error("an escaped comma is a separator")
	}
}

func TestFormatID(t *testing.T) {
	g := []byte{0x33, 0x22, 0x11, 0x00, 0x55, 0x44, 0x77, 0x66, 0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	if got := FormatID("objectGUID", g); got != "00112233-4455-6677-8899-aabbccddeeff" {
		t.Errorf("guid = %s", got)
	}
	if got := FormatID("entryUUID", []byte("6f1e7b8a-1c2d-4e5f-8a9b-0c1d2e3f4a5b")); got != "6f1e7b8a-1c2d-4e5f-8a9b-0c1d2e3f4a5b" {
		t.Errorf("uuid = %s", got)
	}
	if got := FormatID("x", []byte{0, 1, 0xff}); got != "0001ff" {
		t.Errorf("binary = %s", got)
	}
}

func TestParseURL(t *testing.T) {
	for raw, want := range map[string]string{
		"ldaps://dc1.example.com":      "dc1.example.com 636 true",
		"ldap://ldap.example.com:1389": "ldap.example.com 1389 false",
		"LDAPS://[::1]:6360/":          "::1 6360 true",
	} {
		h, p, s, err := ParseURL(raw)
		if err != nil || strings.Join([]string{h, p, map[bool]string{true: "true", false: "false"}[s]}, " ") != want {
			t.Errorf("%s = %s %s %v %v", raw, h, p, s, err)
		}
	}
	for _, raw := range []string{"http://x", "ldap://", "ldaps://u:p@x", "ldap://x/dc=example", "ldap://x?a", "ldapi:///"} {
		if _, _, _, err := ParseURL(raw); err == nil {
			t.Errorf("%s parsed", raw)
		}
	}
}

func directory(t *testing.T, startTLS bool) *ldaptest.Server {
	srv := ldaptest.New(t, startTLS)
	srv.Service("cn=svc,dc=example,dc=com", "svc-secret")
	srv.Add(ldaptest.Entry{DN: "uid=jane,ou=people,dc=example,dc=com", Password: "jane-pass",
		Attrs: map[string][]string{"objectClass": {"person"}, "uid": {"jane"}, "mail": {"jane@example.com"},
			"memberOf": {"cn=ops,ou=groups,dc=example,dc=com"}}})
	srv.Add(ldaptest.Entry{DN: "uid=bob,ou=people,dc=example,dc=com", Password: "bob-pass",
		Attrs: map[string][]string{"objectClass": {"person"}, "uid": {"bob"}, "mail": {"bob@example.com"}}})
	return srv
}

// waitRequests returns the next n requests the server records: it
// records a connection's last unbind after the client has closed it.
func waitRequests(srv *ldaptest.Server, n int) []ldaptest.Request {
	var reqs []ldaptest.Request
	for deadline := time.Now().Add(2 * time.Second); len(reqs) < n && time.Now().Before(deadline); {
		reqs = append(reqs, srv.Requests()...)
		if len(reqs) < n {
			time.Sleep(10 * time.Millisecond)
		}
	}
	return reqs
}

func TestConnBindSearch(t *testing.T) {
	for _, startTLS := range []bool{false, true} {
		srv := directory(t, startTLS)
		ctx := t.Context()
		c, err := Dial(ctx, srv.URL, srv.TLS, loopback, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Bind(ctx, "cn=svc,dc=example,dc=com", "wrong"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("wrong password: %v", err)
		}
		if err := c.Bind(ctx, "cn=svc,dc=example,dc=com", "svc-secret"); err != nil {
			t.Fatal(err)
		}
		f, _ := CompileFilter("(&(objectClass=person)(uid=" + EscapeFilter("jane") + "))")
		got, err := c.Search(ctx, SearchRequest{BaseDN: "dc=example,dc=com", Scope: ScopeSub, Filter: f, Attributes: []string{"mail", "memberOf"}, SizeLimit: 1})
		if err != nil || len(got) != 1 || got[0].DN != "uid=jane,ou=people,dc=example,dc=com" || got[0].Value("MAIL") != "jane@example.com" ||
			len(got[0].Values("memberof")) != 1 || got[0].Value("uid") != "" {
			t.Fatalf("search = %+v %v", got, err)
		}
		f, _ = CompileFilter("(objectClass=person)")
		if got, err := c.Search(ctx, SearchRequest{BaseDN: "dc=example,dc=com", Scope: ScopeSub, Filter: f, SizeLimit: 1}); !errors.Is(err, ErrSizeLimit) {
			t.Fatalf("two entries, limit 1 = %v %v", got, err)
		}
		_ = c.Close()
		first := 5
		if startTLS {
			first = 6
		}
		reqs := waitRequests(srv, first)
		c, err = Dial(ctx, srv.URL, srv.TLS, loopback, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Bind(ctx, "uid=jane,ou=people,dc=example,dc=com", ""); !errors.Is(err, ErrEmptyPassword) {
			t.Fatalf("empty password: %v", err)
		}
		if err := c.Bind(ctx, "uid=jane,ou=people,dc=example,dc=com", "jane-pass"); err != nil {
			t.Fatal(err)
		}
		_ = c.Close()
		want := "bind bind search search unbind bind unbind"
		if startTLS {
			want = "starttls bind bind search search unbind starttls bind unbind"
		}
		reqs = append(reqs, waitRequests(srv, len(strings.Fields(want))-len(reqs))...)
		var ops []string
		for _, r := range reqs {
			if r.Op == "bind" && r.Password == "" {
				t.Errorf("an unauthenticated bind was sent: %+v", r)
			}
			if r.Op == "search" && r.Deref != 0 {
				t.Errorf("aliases dereferenced: %+v", r)
			}
			ops = append(ops, r.Op)
		}
		if strings.Join(ops, " ") != want {
			t.Errorf("startTLS=%v ops = %s", startTLS, strings.Join(ops, " "))
		}
	}
}

// Every address is checked before connecting: loopback only when the
// policy allows it, link-local (metadata services) never.
func TestDialPolicy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 4)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- struct{}{}
			_ = c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	for _, u := range []string{"ldaps://127.0.0.1:%d", "ldap://127.0.0.1:%d", "ldaps://localhost:%d"} {
		for _, p := range []netguard.Policy{{}, {AllowPrivate: true}} {
			_, err := Dial(t.Context(), fmt.Sprintf(u, port), nil, p, 2*time.Second)
			if !errors.Is(err, netguard.ErrBlocked) {
				t.Errorf("%s %+v: %v", u, p, err)
			}
		}
	}
	for _, u := range []string{"ldaps://169.254.169.254", "ldap://[fe80::1]:389", "ldaps://0.0.0.0:636"} {
		_, err := Dial(t.Context(), u, nil, netguard.Policy{AllowPrivate: true, AllowLoopback: true}, 2*time.Second)
		if !errors.Is(err, netguard.ErrBlocked) {
			t.Errorf("%s: %v", u, err)
		}
	}
	select {
	case <-accepted:
		t.Fatal("a refused address was connected to")
	default:
	}
	// Allowed, the connection is made (and fails at TLS here).
	if _, err := Dial(t.Context(), fmt.Sprintf("ldaps://127.0.0.1:%d", port), nil, loopback, 2*time.Second); err == nil || errors.Is(err, netguard.ErrBlocked) {
		t.Fatalf("allowed: %v", err)
	}
	select {
	case <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("the allowed address was not connected to")
	}
}

func TestConnTLSRequired(t *testing.T) {
	srv := directory(t, true)
	// StartTLS refused: no bind is ever sent in clear.
	srv.RefuseStartTLS()
	if _, err := Dial(t.Context(), srv.URL, srv.TLS, loopback, 5*time.Second); err == nil {
		t.Fatal("connected without StartTLS")
	}
	// A certificate nobody trusts.
	srv2 := directory(t, false)
	if _, err := Dial(t.Context(), srv2.URL, &tls.Config{MinVersion: tls.VersionTLS12}, loopback, 5*time.Second); err == nil {
		t.Fatal("connected to an untrusted certificate")
	}
	for _, r := range append(srv.Requests(), srv2.Requests()...) {
		if r.Op == "bind" {
			t.Errorf("bind sent: %+v", r)
		}
	}
}

// fakeConn answers each request with canned bytes, over a pipe.
func fakeConn(t *testing.T, answer []byte) *Conn {
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	go func() {
		buf := make([]byte, 4096)
		if _, err := b.Read(buf); err != nil {
			return
		}
		_, _ = b.Write(answer)
	}()
	return &Conn{conn: a, br: bufio.NewReader(a), timeout: time.Second}
}

func TestConnMalformedAnswers(t *testing.T) {
	ctx := t.Context()
	for name, answer := range map[string][]byte{
		"garbage":                 {0xff, 0xff, 0xff},
		"other message id":        berSequence(berInteger(9), tlv(classApplication, true, 1, berEnumerated(0), berString(""), berString(""))),
		"notice of disconnection": berSequence(berInteger(0), tlv(classApplication, true, 24, berEnumerated(52), berString(""), berString("bye"))),
		"wrong op":                berSequence(berInteger(1), tlv(classApplication, true, 5, berEnumerated(0), berString(""), berString(""))),
		"short result":            berSequence(berInteger(1), tlv(classApplication, true, 1, berEnumerated(0))),
		"integer code":            berSequence(berInteger(1), tlv(classApplication, true, 1, berInteger(0), berString(""), berString(""))),
		"truncated":               berSequence(berInteger(1), tlv(classApplication, true, 1, berEnumerated(0), berString(""), berString("")))[:6],
	} {
		c := fakeConn(t, answer)
		if err := c.Bind(ctx, "cn=a", "p"); err == nil {
			t.Errorf("%s: bind succeeded", name)
		}
	}
	c := fakeConn(t, berSequence(berInteger(1), tlv(classApplication, true, 1, berEnumerated(53), berString(""), berString("locked\x00\nout"))))
	var re *ResultError
	if err := c.Bind(ctx, "cn=a", "p"); !errors.As(err, &re) || re.Code != 53 || strings.ContainsAny(re.Message, "\x00\n") {
		t.Errorf("unwilling = %v", err)
	}
	// An entry that is not well formed.
	c = fakeConn(t, berSequence(berInteger(1), tlv(classApplication, true, 4, berString("cn=a"), berString("x"))))
	f, _ := CompileFilter("(a=b)")
	if _, err := c.Search(ctx, SearchRequest{Filter: f}); err == nil {
		t.Error("malformed entry accepted")
	}
}

func TestConnTimeout(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go func() { _, _ = b.Read(make([]byte, 4096)) }() // reads, never answers
	c := &Conn{conn: a, br: bufio.NewReader(a), timeout: 100 * time.Millisecond}
	start := time.Now()
	if err := c.Bind(t.Context(), "cn=a", "p"); err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("bind = %v after %s", err, time.Since(start))
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c2 := fakeConn(t, nil)
	c2.timeout = time.Minute
	if err := c2.Bind(ctx, "cn=a", "p"); err == nil {
		t.Fatal("bind with a cancelled context succeeded")
	}
}
