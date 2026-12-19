// Package ldaptest is a fake LDAP directory for tests: a TLS listener
// that speaks the subset of LDAPv3 the ldap package uses (simple bind,
// search, StartTLS, unbind), with its own BER code, written apart from
// the client it tests.
package ldaptest

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// Entry is an entry of the directory. Password, when set, is what a bind
// as its DN needs.
type Entry struct {
	DN       string
	Password string
	Attrs    map[string][]string
}

// Request is what the server received, for tests to check.
type Request struct {
	// Op is "bind", "search", "starttls" or "unbind".
	Op string
	// DN is the bind DN or the search base.
	DN string
	// Password is the bind password.
	Password string
	// Filter is the search filter, written back in its string form with
	// every value escaped.
	Filter     string
	Scope      int
	SizeLimit  int
	Deref      int
	Attributes []string
}

// Server is a fake directory.
type Server struct {
	// URL is ldaps://127.0.0.1:port, or ldap:// for a StartTLS server.
	URL string
	// TLS trusts the server's certificate, made for 127.0.0.1 and
	// localhost.
	TLS *tls.Config

	ln       net.Listener
	cert     []byte
	startTLS bool
	tlsSrv   *tls.Config

	mu        sync.Mutex
	entries   []Entry
	requests  []Request
	refuseTLS bool
	// serviceDN and servicePW: the service account.
	serviceDN, servicePW string
	wg                   sync.WaitGroup
}

// New starts a server, LDAPS, or plain LDAP that requires StartTLS before
// anything else. It stops at the end of the test.
func New(t testing.TB, startTLS bool) *Server {
	t.Helper()
	cert, pool := selfSigned(t)
	s := &Server{startTLS: startTLS, tlsSrv: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		TLS: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, cert: cert.Certificate[0]}
	var err error
	if startTLS {
		s.ln, err = net.Listen("tcp", "127.0.0.1:0")
		s.URL = "ldap://" + s.ln.Addr().String()
	} else {
		s.ln, err = tls.Listen("tcp", "127.0.0.1:0", s.tlsSrv)
		s.URL = "ldaps://" + s.ln.Addr().String()
	}
	if err != nil {
		t.Fatal(err)
	}
	s.wg.Add(1)
	go s.serve()
	t.Cleanup(func() {
		_ = s.ln.Close()
		s.wg.Wait()
	})
	return s
}

// Service sets the service account.
func (s *Server) Service(dn, password string) {
	s.mu.Lock()
	s.serviceDN, s.servicePW = dn, password
	s.mu.Unlock()
}

// Add adds or replaces an entry.
func (s *Server) Add(e Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.entries {
		if strings.EqualFold(s.entries[i].DN, e.DN) {
			s.entries[i] = e
			return
		}
	}
	s.entries = append(s.entries, e)
}

// Update changes an entry's attribute.
func (s *Server) Update(dn, attr string, values ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.entries {
		if strings.EqualFold(s.entries[i].DN, dn) {
			s.entries[i].Attrs[attr] = values
		}
	}
}

// RefuseStartTLS makes StartTLS fail.
func (s *Server) RefuseStartTLS() {
	s.mu.Lock()
	s.refuseTLS = true
	s.mu.Unlock()
}

// Requests returns what the server received so far, and forgets it.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.requests
	s.requests = nil
	return out
}

func (s *Server) record(r Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r)
	s.mu.Unlock()
}

func (s *Server) serve() {
	defer s.wg.Done()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer c.Close()
			s.handle(c)
		}()
	}
}

func (s *Server) handle(c net.Conn) {
	var conn = c
	br := bufio.NewReader(conn)
	secure := !s.startTLS
	bound := ""
	for {
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		msg, err := read(br)
		if err != nil {
			return
		}
		if !msg.constructed || len(msg.children) < 2 {
			return
		}
		id := msg.children[0].num()
		op := msg.children[1]
		if !secure && op.tag != 23 {
			// Nothing in clear but StartTLS.
			s.write(conn, id, result(1, 13, "StartTLS first"))
			return
		}
		switch op.tag {
		case 0: // bind
			if len(op.children) < 3 {
				return
			}
			dn, pw := string(op.children[1].value), string(op.children[2].value)
			s.record(Request{Op: "bind", DN: dn, Password: pw})
			if s.checkBind(dn, pw) {
				bound = dn
				s.write(conn, id, result(1, 0, ""))
			} else {
				bound = ""
				s.write(conn, id, result(1, 49, "invalid credentials"))
			}
		case 2: // unbind
			s.record(Request{Op: "unbind"})
			return
		case 3: // search
			s.search(conn, id, op, bound)
		case 23: // extended: StartTLS only
			s.record(Request{Op: "starttls"})
			s.mu.Lock()
			refuse := s.refuseTLS
			s.mu.Unlock()
			if secure || refuse || len(op.children) < 1 || string(op.children[0].value) != "1.3.6.1.4.1.1466.20037" {
				s.write(conn, id, result(24, 2, "no"))
				continue
			}
			s.write(conn, id, result(24, 0, ""))
			tc := tls.Server(c, s.tlsSrv)
			if err := tc.Handshake(); err != nil {
				return
			}
			conn, br, secure = tc, bufio.NewReader(tc), true
		default:
			s.write(conn, id, result(1, 2, "unsupported"))
		}
	}
}

func (s *Server) checkBind(dn, pw string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pw == "" {
		// An unauthenticated bind, which real servers often accept.
		return true
	}
	if s.serviceDN != "" && strings.EqualFold(dn, s.serviceDN) {
		return pw == s.servicePW
	}
	for _, e := range s.entries {
		if strings.EqualFold(e.DN, dn) {
			return e.Password != "" && e.Password == pw
		}
	}
	return false
}

func (s *Server) search(conn net.Conn, id int64, op *node, bound string) {
	if len(op.children) < 8 {
		s.write(conn, id, result(5, 2, "bad search"))
		return
	}
	base := string(op.children[0].value)
	req := Request{Op: "search", DN: base, Scope: int(op.children[1].num()), Deref: int(op.children[2].num()),
		SizeLimit: int(op.children[3].num()), Filter: filterString(op.children[6])}
	for _, a := range op.children[7].children {
		req.Attributes = append(req.Attributes, string(a.value))
	}
	s.record(req)
	if bound == "" {
		s.write(conn, id, result(5, 50, "bind first"))
		return
	}
	s.mu.Lock()
	var found []Entry
	for _, e := range s.entries {
		if inScope(e.DN, base, req.Scope) && match(op.children[6], e) {
			found = append(found, e)
		}
	}
	s.mu.Unlock()
	for i, e := range found {
		if req.SizeLimit > 0 && i >= req.SizeLimit {
			s.write(conn, id, result(5, 4, "size limit"))
			return
		}
		var attrs [][]byte
		for name, vals := range e.Attrs {
			if !wanted(name, req.Attributes) {
				continue
			}
			var vs [][]byte
			for _, v := range vals {
				vs = append(vs, tlv(0x04, []byte(v)))
			}
			attrs = append(attrs, tlv(0x30, tlv(0x04, []byte(name)), tlv(0x31, vs...)))
		}
		s.write(conn, id, tlv(0x64, tlv(0x04, []byte(e.DN)), tlv(0x30, attrs...)))
	}
	s.write(conn, id, result(5, 0, ""))
}

func wanted(name string, attrs []string) bool {
	if len(attrs) == 0 {
		return true
	}
	for _, a := range attrs {
		if a == "*" || strings.EqualFold(a, name) {
			return true
		}
	}
	return false
}

func inScope(dn, base string, scope int) bool {
	dn, base = strings.ToLower(dn), strings.ToLower(base)
	switch scope {
	case 0:
		return dn == base
	case 1:
		_, parent, ok := strings.Cut(dn, ",")
		return ok && parent == base
	}
	return dn == base || strings.HasSuffix(dn, ","+base)
}

func (s *Server) write(conn net.Conn, id int64, op []byte) {
	_, _ = conn.Write(tlv(0x30, integer(id), op))
}

// --- BER ------------------------------------------------------------------------

type node struct {
	tag         int
	constructed bool
	value       []byte
	children    []*node
}

func (n *node) num() int64 {
	if n == nil || len(n.value) == 0 {
		return 0
	}
	v := int64(int8(n.value[0]))
	for _, c := range n.value[1:] {
		v = v<<8 | int64(c)
	}
	return v
}

func read(r *bufio.Reader) (*node, error) {
	id, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	l, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	n := int(l)
	if l&0x80 != 0 {
		k := int(l & 0x7f)
		if k == 0 || k > 3 {
			return nil, errors.New("bad length")
		}
		n = 0
		for range k {
			c, err := r.ReadByte()
			if err != nil {
				return nil, err
			}
			n = n<<8 | int(c)
		}
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	return parse(id, body)
}

func parse(id byte, body []byte) (*node, error) {
	n := &node{tag: int(id & 0x1f), constructed: id&0x20 != 0}
	if !n.constructed {
		n.value = body
		return n, nil
	}
	br := bufio.NewReader(strings.NewReader(string(body)))
	for {
		c, err := read(br)
		if errors.Is(err, io.EOF) {
			return n, nil
		}
		if err != nil {
			return nil, err
		}
		n.children = append(n.children, c)
	}
}

func tlv(id byte, content ...[]byte) []byte {
	var body []byte
	for _, c := range content {
		body = append(body, c...)
	}
	n := len(body)
	b := []byte{id}
	switch {
	case n < 0x80:
		b = append(b, byte(n))
	case n < 0x100:
		b = append(b, 0x81, byte(n))
	case n < 0x10000:
		b = append(b, 0x82, byte(n>>8), byte(n))
	default:
		b = append(b, 0x83, byte(n>>16), byte(n>>8), byte(n))
	}
	return append(b, body...)
}

func integer(v int64) []byte {
	if v >= 0 && v < 0x80 {
		return tlv(0x02, []byte{byte(v)})
	}
	return tlv(0x02, []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

// result is an LDAPResult of the application tag tag.
func result(tag byte, code int, msg string) []byte {
	return tlv(0x60|tag, tlv(0x0a, []byte{byte(code)}), tlv(0x04, nil), tlv(0x04, []byte(msg)))
}

// --- filters --------------------------------------------------------------------

func escape(v []byte) string {
	var b strings.Builder
	for _, c := range v {
		if c == '*' || c == '(' || c == ')' || c == '\\' || c < 0x20 || c >= 0x7f {
			fmt.Fprintf(&b, "\\%02x", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func filterString(f *node) string {
	switch f.tag {
	case 0, 1:
		op := "&"
		if f.tag == 1 {
			op = "|"
		}
		var b strings.Builder
		b.WriteString("(" + op)
		for _, c := range f.children {
			b.WriteString(filterString(c))
		}
		return b.String() + ")"
	case 2:
		if len(f.children) == 1 {
			return "(!" + filterString(f.children[0]) + ")"
		}
	case 3, 5, 6, 8:
		if len(f.children) == 2 {
			op := map[int]string{3: "=", 5: ">=", 6: "<=", 8: "~="}[f.tag]
			return "(" + string(f.children[0].value) + op + escape(f.children[1].value) + ")"
		}
	case 4:
		if len(f.children) == 2 {
			var initial, final string
			mid := "*"
			for _, p := range f.children[1].children {
				switch p.tag {
				case 0:
					initial = escape(p.value)
				case 1:
					mid += escape(p.value) + "*"
				case 2:
					final = escape(p.value)
				}
			}
			return "(" + string(f.children[0].value) + "=" + initial + mid + final + ")"
		}
	case 7:
		return "(" + string(f.value) + "=*)"
	case 9:
		var attr, rule, val string
		dn := false
		for _, c := range f.children {
			switch c.tag {
			case 1:
				rule = string(c.value)
			case 2:
				attr = string(c.value)
			case 3:
				val = escape(c.value)
			case 4:
				dn = true
			}
		}
		s := "(" + attr
		if dn {
			s += ":dn"
		}
		if rule != "" {
			s += ":" + rule
		}
		return s + ":=" + val + ")"
	}
	return "(?)"
}

func values(e Entry, attr string) []string {
	for k, v := range e.Attrs {
		if strings.EqualFold(k, attr) {
			return v
		}
	}
	return nil
}

func match(f *node, e Entry) bool {
	switch f.tag {
	case 0:
		for _, c := range f.children {
			if !match(c, e) {
				return false
			}
		}
		return true
	case 1:
		for _, c := range f.children {
			if match(c, e) {
				return true
			}
		}
		return false
	case 2:
		return len(f.children) == 1 && !match(f.children[0], e)
	case 3, 8:
		for _, v := range values(e, string(f.children[0].value)) {
			if strings.EqualFold(v, string(f.children[1].value)) {
				return true
			}
		}
	case 4:
		for _, v := range values(e, string(f.children[0].value)) {
			if substring(strings.ToLower(v), f.children[1].children) {
				return true
			}
		}
	case 5, 6:
		for _, v := range values(e, string(f.children[0].value)) {
			c := strings.Compare(strings.ToLower(v), strings.ToLower(string(f.children[1].value)))
			if (f.tag == 5 && c >= 0) || (f.tag == 6 && c <= 0) {
				return true
			}
		}
	case 7:
		return len(values(e, string(f.value))) > 0
	case 9:
		// Matching rules are taken as equality: enough for the
		// in-chain rule of Active Directory on a flat directory.
		var attr, val string
		for _, c := range f.children {
			switch c.tag {
			case 2:
				attr = string(c.value)
			case 3:
				val = string(c.value)
			}
		}
		for _, v := range values(e, attr) {
			if strings.EqualFold(v, val) {
				return true
			}
		}
	}
	return false
}

func substring(v string, parts []*node) bool {
	for _, p := range parts {
		s := strings.ToLower(string(p.value))
		switch p.tag {
		case 0:
			if !strings.HasPrefix(v, s) {
				return false
			}
			v = v[len(s):]
		case 1:
			i := strings.Index(v, s)
			if i < 0 {
				return false
			}
			v = v[i+len(s):]
		case 2:
			if !strings.HasSuffix(v, s) {
				return false
			}
		}
	}
	return true
}

// --- certificate ----------------------------------------------------------------

func selfSigned(t testing.TB) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "ldaptest"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, DNSNames: []string{"localhost"},
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(c)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: c}, pool
}

// CAPEM returns the server's certificate in PEM, for a CA file.
func (s *Server) CAPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.cert})
}
