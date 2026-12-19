package ldap

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/netguard"
)

// Errors a caller tells apart.
var (
	// ErrInvalidCredentials: the server refused the DN and password
	// (result code 49).
	ErrInvalidCredentials = errors.New("ldap: invalid credentials")
	// ErrEmptyPassword: a simple bind with an empty password is an
	// unauthenticated bind (RFC 4513, section 5.1.2), which many servers
	// accept for any DN: it is never sent.
	ErrEmptyPassword = errors.New("ldap: empty password refused")
	// ErrSizeLimit: the search found more entries than its size limit.
	ErrSizeLimit = errors.New("ldap: more entries than the size limit")
	// ErrDisconnected: the server said it is closing the connection.
	ErrDisconnected = errors.New("ldap: the server closed the connection")
)

// ResultError is a result code other than success.
type ResultError struct {
	Code    int
	Message string
}

var resultNames = map[int]string{
	1: "operationsError", 2: "protocolError", 3: "timeLimitExceeded", 4: "sizeLimitExceeded",
	8: "strongerAuthRequired", 10: "referral", 11: "adminLimitExceeded", 13: "confidentialityRequired",
	32: "noSuchObject", 34: "invalidDNSyntax", 48: "inappropriateAuthentication", 49: "invalidCredentials",
	50: "insufficientAccessRights", 51: "busy", 52: "unavailable", 53: "unwillingToPerform", 80: "other",
}

func (e *ResultError) Error() string {
	s := fmt.Sprintf("ldap: result %d", e.Code)
	if n := resultNames[e.Code]; n != "" {
		s += " (" + n + ")"
	}
	if e.Message != "" {
		s += ": " + e.Message
	}
	return s
}

// Scope of a search.
type Scope int

// The scopes (RFC 4511, section 4.5.1.2).
const (
	ScopeBase Scope = 0
	ScopeOne  Scope = 1
	ScopeSub  Scope = 2
)

// MaxEntries bounds the entries a search keeps, whatever its size limit.
const MaxEntries = 1000

// Conn is a connection to a directory, always over TLS. It runs one
// operation at a time.
type Conn struct {
	conn    net.Conn
	br      *bufio.Reader
	timeout time.Duration
	msgID   int64
}

// Dial connects to an ldaps:// URL with TLS from the start, or to an
// ldap:// URL with StartTLS before anything else: a connection never
// carries a password in clear. Every address the host resolves to is
// checked against policy before connecting (netguard): link-local and
// metadata addresses are always refused, loopback and private ones as the
// policy says. timeout bounds the connection and then each operation.
// tlsConfig's ServerName defaults to the URL's host.
func Dial(ctx context.Context, rawURL string, tlsConfig *tls.Config, policy netguard.Policy, timeout time.Duration) (*Conn, error) {
	host, port, ldaps, err := ParseURL(rawURL)
	if err != nil {
		return nil, err
	}
	cfg := tlsConfig.Clone()
	if cfg == nil {
		cfg = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	if cfg.ServerName == "" {
		cfg.ServerName = host
	}
	dctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	addr := net.JoinHostPort(host, port)
	nd := netguard.Dialer(policy, timeout)
	var nc net.Conn
	if ldaps {
		d := tls.Dialer{NetDialer: nd, Config: cfg}
		nc, err = d.DialContext(dctx, "tcp", addr)
	} else {
		nc, err = nd.DialContext(dctx, "tcp", addr)
	}
	if err != nil {
		return nil, err
	}
	c := &Conn{conn: nc, br: bufio.NewReader(nc), timeout: timeout}
	if !ldaps {
		if err := c.startTLS(dctx, cfg); err != nil {
			_ = nc.Close()
			return nil, err
		}
	}
	return c, nil
}

// ParseURL reads an ldaps://host[:port] or ldap://host[:port] URL: its
// host, port (636 or 389 by default) and whether TLS starts at once.
func ParseURL(raw string) (host, port string, ldaps bool, err error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", "", false, errors.New("ldap: the URL must be ldaps://host[:port] or ldap://host[:port], without a path")
	}
	switch strings.ToLower(u.Scheme) {
	case "ldaps":
		ldaps, port = true, "636"
	case "ldap":
		port = "389"
	default:
		return "", "", false, errors.New("ldap: the URL must start with ldaps:// or ldap://")
	}
	if p := u.Port(); p != "" {
		port = p
	}
	return u.Hostname(), port, ldaps, nil
}

// Close sends an unbind request and closes the connection.
func (c *Conn) Close() error {
	_ = c.conn.SetDeadline(time.Now().Add(time.Second))
	c.msgID++
	_, _ = c.conn.Write(berSequence(berInteger(c.msgID), tlv(classApplication, false, 2)))
	return c.conn.Close()
}

// Bind does a simple bind. An empty DN or password is refused before
// anything is sent; wrong credentials are ErrInvalidCredentials.
func (c *Conn) Bind(ctx context.Context, dn, password string) error {
	if password == "" {
		return ErrEmptyPassword
	}
	if dn == "" {
		return ErrInvalidCredentials
	}
	op := tlv(classApplication, true, 0, berInteger(3), berString(dn), tlv(classContext, false, 0, []byte(password)))
	return c.roundTrip(ctx, op, func(p *packet) (bool, error) {
		if !p.is(classApplication, true, 1) {
			return false, ErrMalformed
		}
		err := resultOf(p)
		var re *ResultError
		if errors.As(err, &re) && re.Code == 49 {
			return true, ErrInvalidCredentials
		}
		return true, err
	})
}

// SearchRequest is a search. Aliases are never dereferenced.
type SearchRequest struct {
	BaseDN string
	Scope  Scope
	// Filter is a compiled filter (CompileFilter).
	Filter     []byte
	Attributes []string
	// SizeLimit is the most entries wanted (at most MaxEntries); one
	// more is ErrSizeLimit.
	SizeLimit int
	// TimeLimit asks the server to give up after this long.
	TimeLimit time.Duration
}

// Entry is a search result. Attribute names are lowercase.
type Entry struct {
	DN         string
	Attributes map[string][][]byte
}

// Values returns the values of an attribute (any case), including those
// of a ranged answer ("member;range=0-1499") with its first values.
func (e *Entry) Values(name string) [][]byte {
	name = strings.ToLower(name)
	if v, ok := e.Attributes[name]; ok {
		return v
	}
	for k, v := range e.Attributes {
		if strings.HasPrefix(k, name+";range=") {
			return v
		}
	}
	return nil
}

// Ranged reports whether the server sent only part of an attribute's
// values (Active Directory, past 1500 values).
func (e *Entry) Ranged(name string) bool {
	name = strings.ToLower(name)
	for k := range e.Attributes {
		if strings.HasPrefix(k, name+";range=") {
			return true
		}
	}
	return false
}

// Value returns the first value of an attribute, or "".
func (e *Entry) Value(name string) string {
	if v := e.Values(name); len(v) > 0 {
		return string(v[0])
	}
	return ""
}

// Search runs a search and returns its entries; references to other
// servers are ignored.
func (c *Conn) Search(ctx context.Context, req SearchRequest) ([]Entry, error) {
	limit := req.SizeLimit
	if limit <= 0 || limit > MaxEntries {
		limit = MaxEntries
	}
	attrs := make([][]byte, 0, len(req.Attributes))
	for _, a := range req.Attributes {
		attrs = append(attrs, berString(a))
	}
	// Asking one entry more than wanted tells "exactly the limit" from
	// "more".
	op := tlv(classApplication, true, 3,
		berString(req.BaseDN), berEnumerated(int64(req.Scope)), berEnumerated(0),
		berInteger(int64(limit+1)), berInteger(int64(req.TimeLimit/time.Second)), berBool(false),
		req.Filter, berSequence(attrs...))
	var out []Entry
	err := c.roundTrip(ctx, op, func(p *packet) (bool, error) {
		switch {
		case p.is(classApplication, true, 4):
			if len(out) >= limit {
				return true, ErrSizeLimit
			}
			e, err := parseEntry(p)
			if err != nil {
				return false, err
			}
			out = append(out, e)
			return false, nil
		case p.is(classApplication, true, 19), p.is(classApplication, true, 25):
			return false, nil
		case p.is(classApplication, true, 5):
			err := resultOf(p)
			var re *ResultError
			if errors.As(err, &re) && re.Code == 4 {
				return true, ErrSizeLimit
			}
			return true, err
		}
		return false, ErrMalformed
	})
	return out, err
}

func parseEntry(p *packet) (Entry, error) {
	if len(p.children) != 2 || !p.children[1].is(classUniversal, true, tagSequence) {
		return Entry{}, ErrMalformed
	}
	dn, err := p.children[0].str()
	if err != nil {
		return Entry{}, err
	}
	e := Entry{DN: dn, Attributes: map[string][][]byte{}}
	for _, a := range p.children[1].children {
		if !a.is(classUniversal, true, tagSequence) || len(a.children) != 2 || !a.children[1].is(classUniversal, true, tagSet) {
			return Entry{}, ErrMalformed
		}
		name, err := a.children[0].str()
		if err != nil {
			return Entry{}, err
		}
		name = strings.ToLower(name)
		for _, v := range a.children[1].children {
			if v.constructed {
				return Entry{}, ErrMalformed
			}
			e.Attributes[name] = append(e.Attributes[name], v.value)
		}
	}
	return e, nil
}

// startTLS runs the StartTLS extended operation (RFC 4511, section
// 4.14), then the TLS handshake.
func (c *Conn) startTLS(ctx context.Context, cfg *tls.Config) error {
	op := tlv(classApplication, true, 23, tlv(classContext, false, 0, []byte("1.3.6.1.4.1.1466.20037")))
	err := c.roundTrip(ctx, op, func(p *packet) (bool, error) {
		if !p.is(classApplication, true, 24) {
			return false, ErrMalformed
		}
		return true, resultOf(p)
	})
	if err != nil {
		return fmt.Errorf("ldap: StartTLS refused: %w", err)
	}
	// Anything the server sent after its answer, before TLS, would be
	// read as if it came through TLS.
	if c.br.Buffered() != 0 {
		return errors.New("ldap: data in clear after the StartTLS answer")
	}
	tc := tls.Client(c.conn, cfg)
	if err := c.deadline(ctx); err != nil {
		return err
	}
	if err := tc.HandshakeContext(ctx); err != nil {
		return err
	}
	c.conn, c.br = tc, bufio.NewReader(tc)
	return nil
}

// deadline sets the connection's deadline for one operation.
func (c *Conn) deadline(ctx context.Context) error {
	d := time.Now().Add(c.timeout)
	if cd, ok := ctx.Deadline(); ok && cd.Before(d) {
		d = cd
	}
	return c.conn.SetDeadline(d)
}

// roundTrip sends an operation and hands each answer to it to handle,
// until handle says it is the last one.
func (c *Conn) roundTrip(ctx context.Context, op []byte, handle func(*packet) (bool, error)) error {
	if err := c.deadline(ctx); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = c.conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	c.msgID++
	id := c.msgID
	if _, err := c.conn.Write(berSequence(berInteger(id), op)); err != nil {
		return err
	}
	for {
		raw, err := readMessage(c.br, MaxMessageSize)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		msg, err := decode(raw)
		if err != nil {
			return err
		}
		if !msg.is(classUniversal, true, tagSequence) || len(msg.children) < 2 {
			return ErrMalformed
		}
		got, err := msg.children[0].integer()
		if err != nil {
			return err
		}
		if got == 0 {
			return ErrDisconnected
		}
		if got != id {
			return ErrMalformed
		}
		done, err := handle(msg.children[1])
		if err != nil || done {
			return err
		}
	}
}

// resultOf reads an LDAPResult: nil for success, else a *ResultError.
func resultOf(p *packet) error {
	if len(p.children) < 3 {
		return ErrMalformed
	}
	code, err := p.children[0].integer()
	if err != nil || p.children[0].tag != tagEnumerated {
		return ErrMalformed
	}
	msg, err := p.children[2].str()
	if err != nil {
		return err
	}
	if code == 0 {
		return nil
	}
	return &ResultError{Code: int(code), Message: cleanMessage(msg)}
}

// cleanMessage keeps a server's diagnostic message short and printable.
func cleanMessage(s string) string {
	if len(s) > 200 {
		s = s[:200]
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "?")
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}
