package export

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/netguard"
)

// Syslog transports.
const (
	TransportTCP = "tcp"
	TransportTLS = "tls"
	TransportUDP = "udp"
)

// Bounds of a syslog message, header and structured data included.
const (
	// MaxUDPMessage: one datagram, which most collectors take whole.
	MaxUDPMessage = 8 << 10
	// MaxTCPMessage: room for MaxOutput and the fields.
	MaxTCPMessage = 128 << 10
)

// sdID is the structured data element of every message: a name of the
// documentation's private enterprise number (RFC 5612), as Croncrow has
// none of its own.
const sdID = "croncrow@32473"

// appName is the APP-NAME of every message.
const appName = "croncrow"

// printUSASCII keeps the characters RFC 5424 allows in a header field
// (33 to 126), at most n of them; "-" (the nil value) when none is left.
func printUSASCII(s string, n int) string {
	var b strings.Builder
	for i := 0; i < len(s) && b.Len() < n; i++ {
		if s[i] >= 33 && s[i] <= 126 {
			b.WriteByte(s[i])
		}
	}
	if b.Len() == 0 {
		return "-"
	}
	return b.String()
}

// escapeParam escapes a structured data parameter's value: '"', '\' and
// ']' get a backslash (RFC 5424, 6.3.3).
func escapeParam(v string) string {
	v = strings.ToValidUTF8(v, "�")
	var b strings.Builder
	for _, r := range v {
		if r == '"' || r == '\\' || r == ']' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// sdName keeps the characters of a parameter name (RFC 5424: printable
// US-ASCII but '=', ' ', ']' and '"', 32 at most).
func sdName(s string) string {
	var b strings.Builder
	for i := 0; i < len(s) && b.Len() < 32; i++ {
		if c := s[i]; c >= 33 && c <= 126 && c != '=' && c != ']' && c != '"' {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// FormatSyslog formats e as an RFC 5424 message, at most max bytes: the
// message (MSG, UTF-8 without a byte order mark) is cut to fit.
func FormatSyslog(e *Event, facility int, hostname string, max int) []byte {
	pri := facility*8 + e.Severity
	head := fmt.Sprintf("<%d>1 %s %s %s - %s ", pri, e.Time.UTC().Format("2006-01-02T15:04:05.000000Z07:00"),
		printUSASCII(hostname, 255), appName, printUSASCII(e.Kind, 32))
	var sd strings.Builder
	keys := make([]string, 0, len(e.Fields))
	for k := range e.Fields {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if name := sdName(k); name != "" {
			sd.WriteString(" " + name + `="` + escapeParam(e.Fields[k]) + `"`)
		}
	}
	data := "-"
	if sd.Len() > 0 {
		data = "[" + sdID + sd.String() + "]"
	}
	if len(head)+len(data) > max/2 {
		// Fields never take the room of the message.
		data = "-"
	}
	msg := strings.ToValidUTF8(e.Message, "�")
	if e.Output != "" {
		msg += "\n" + e.Output
	}
	out := head + data + " " + msg
	if len(out) > max {
		out = out[:max]
		for len(out) > 0 && !utf8.ValidString(out) {
			out = out[:len(out)-1]
		}
	}
	return []byte(out)
}

// frame is a message as sent over TCP: its length in octets, a space,
// then the message (RFC 6587, 3.4.1).
func frame(msg []byte) []byte {
	return append([]byte(strconv.Itoa(len(msg))+" "), msg...)
}

// syslogSender sends to a syslog collector over one connection, opened
// again after an error.
type syslogSender struct {
	address   string
	transport string
	facility  int
	hostname  string
	tls       *tls.Config
	dialer    *net.Dialer
	conn      net.Conn
}

func newSyslogSender(address, transport string, facility int, hostname string, tlsConfig *tls.Config, policy netguard.Policy) *syslogSender {
	return &syslogSender{address: address, transport: transport, facility: facility, hostname: hostname, tls: tlsConfig,
		dialer: netguard.Dialer(policy, 5*time.Second)}
}

func (s *syslogSender) connect(ctx context.Context) (net.Conn, error) {
	if s.conn != nil {
		return s.conn, nil
	}
	network := "tcp"
	if s.transport == TransportUDP {
		network = "udp"
	}
	conn, err := s.dialer.DialContext(ctx, network, s.address)
	if err != nil {
		return nil, err
	}
	if s.transport == TransportTLS {
		tc := tls.Client(conn, s.tls)
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, err
		}
		conn = tc
	}
	s.conn = conn
	return conn, nil
}

// Send writes the events, one message each; after an error the
// connection is closed (a batch can then be sent twice in part: delivery
// is at least once).
func (s *syslogSender) Send(ctx context.Context, events []Event) error {
	conn, err := s.connect(ctx)
	if err != nil {
		return err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(sendTimeout)
	}
	_ = conn.SetWriteDeadline(deadline)
	for i := range events {
		var b []byte
		if s.transport == TransportUDP {
			b = FormatSyslog(&events[i], s.facility, s.hostname, MaxUDPMessage)
		} else {
			b = frame(FormatSyslog(&events[i], s.facility, s.hostname, MaxTCPMessage))
		}
		if _, err := conn.Write(b); err != nil {
			s.Close()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
	}
	return nil
}

func (s *syslogSender) Close() {
	if s.conn != nil {
		s.conn.Close()
		s.conn = nil
	}
}

// ValidAddress checks a syslog collector's host:port: a DNS name or an
// IP address, and a port. An IP address is checked against policy at
// once; a name is checked once resolved, when connecting.
func ValidAddress(address string, policy netguard.Policy) error {
	host, port, err := net.SplitHostPort(strings.TrimSpace(address))
	if err != nil || host == "" {
		return errors.New("address: the collector's host:port, such as syslog.example.com:6514")
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return errors.New("address: the port is a number from 1 to 65535")
	}
	return checkHost(host, policy)
}
