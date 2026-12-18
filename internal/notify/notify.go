// Package notify delivers alerts by email (SMTP) and webhooks (generic
// JSON, Discord, Slack, ntfy).
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// Message is an alert ready to send.
type Message struct {
	Type     string    `json:"event"`
	Title    string    `json:"title"`
	Text     string    `json:"message"`
	Hostname string    `json:"host,omitempty"`
	Job      string    `json:"job,omitempty"`
	URL      string    `json:"url,omitempty"`
	Time     time.Time `json:"time"`
}

// Channel types.
const (
	TypeEmail   = "email"
	TypeWebhook = "webhook" // generic JSON, optionally signed
	TypeDiscord = "discord"
	TypeSlack   = "slack"
	TypeNtfy    = "ntfy"
)

// Types lists every channel type.
var Types = []string{TypeEmail, TypeWebhook, TypeDiscord, TypeSlack, TypeNtfy}

// SecretKeys are config keys returned masked by the API.
var SecretKeys = []string{"secret", "token"}

// SMTPConfig is the server-wide mail configuration (CRONCROW_SMTP_*).
type SMTPConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
	TLS      string // starttls (default), tls, none
}

// Enabled reports whether email can be sent.
func (c SMTPConfig) Enabled() bool { return c.Host != "" && c.From != "" }

// Sender delivers messages.
type Sender struct {
	HTTP *http.Client
	SMTP SMTPConfig
	Log  *slog.Logger
	// Dial opens SMTP connections; tests replace it.
	Dial func(ctx context.Context, addr string) (net.Conn, error)
}

// ErrBlockedAddress is returned when a webhook resolves to a refused IP.
var ErrBlockedAddress = errors.New("destination address not allowed")

// Policy decides which resolved addresses webhooks may reach.
type Policy struct {
	// AllowLoopback lets channels reach 127.0.0.0/8 and ::1. Off by
	// default: loopback is the Croncrow container or host itself, and a
	// channel could otherwise call its own API.
	AllowLoopback bool
	// BlockPrivate refuses RFC 1918, fc00::/7 and 100.64.0.0/10 (CGNAT,
	// used by Tailscale). Off by default: self-hosters notify ntfy or
	// webhooks on their LAN or tailnet.
	BlockPrivate bool
}

var (
	cgnat    = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}
	metadata = []net.IP{net.ParseIP("100.100.100.200"), net.ParseIP("fd00:ec2::254")}
)

// CheckIP applies the policy. Unspecified, multicast and link-local
// addresses (169.254.0.0/16 and fe80::/10, where cloud metadata services
// live) and the known metadata addresses are always refused.
func (p Policy) CheckIP(ip net.IP) error {
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return ErrBlockedAddress
	}
	for _, m := range metadata {
		if ip.Equal(m) {
			return ErrBlockedAddress
		}
	}
	if ip.IsLoopback() && !p.AllowLoopback {
		return ErrBlockedAddress
	}
	if p.BlockPrivate && (ip.IsPrivate() || cgnat.Contains(ip)) {
		return ErrBlockedAddress
	}
	return nil
}

// NewSender returns a sender whose HTTP client checks every resolved IP
// at connect time (so DNS answers cannot sneak past the check), never
// follows redirects and times out quickly.
func NewSender(policy Policy) *Sender {
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
		Control: func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			return policy.CheckIP(net.ParseIP(host))
		},
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
	}
	return &Sender{HTTP: &http.Client{
		Transport:     transport,
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// redact keeps only scheme and host: webhook URLs often carry their
// token in the path or query.
func redact(u *url.URL) string {
	if u == nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// innerError strips the *url.Error wrapper, whose message contains the
// full URL.
func innerError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// DeliveryError keeps the details for the server log and shows a generic
// message to API clients: remote bodies and network errors are not echoed.
type DeliveryError struct {
	Public string
	Detail error
}

func (e *DeliveryError) Error() string { return e.Public }

// Unwrap returns the detailed error.
func (e *DeliveryError) Unwrap() error { return e.Detail }

func (s *Sender) logger() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// Validate checks a channel's configuration.
func Validate(c *store.Channel) error {
	if strings.TrimSpace(c.Name) == "" {
		return errors.New("name is required")
	}
	for _, e := range c.Events {
		known := false
		for _, t := range store.AlertTypes {
			known = known || e == t
		}
		if !known {
			return fmt.Errorf("unknown event %q", e)
		}
	}
	switch c.Type {
	case TypeEmail:
		to := splitList(c.Config["to"])
		if len(to) == 0 {
			return errors.New("to is required")
		}
		for _, addr := range to {
			if !strings.Contains(addr, "@") || strings.ContainsAny(addr, "\r\n<>") {
				return fmt.Errorf("invalid address %q", addr)
			}
		}
	case TypeWebhook, TypeDiscord, TypeSlack, TypeNtfy:
		u, err := url.Parse(c.Config["url"])
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("url must be an http(s) URL")
		}
		if c.Type == TypeNtfy && strings.TrimSpace(c.Config["topic"]) == "" && strings.Trim(u.Path, "/") == "" {
			return errors.New("topic is required")
		}
	default:
		return errors.New("type must be one of email, webhook, discord, slack, ntfy")
	}
	return nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Send delivers m to channel c.
func (s *Sender) Send(ctx context.Context, c *store.Channel, m Message) error {
	switch c.Type {
	case TypeEmail:
		return s.sendEmail(ctx, splitList(c.Config["to"]), m)
	case TypeWebhook, TypeDiscord, TypeSlack, TypeNtfy:
		return s.sendWebhook(ctx, c.Type, c.Config, m)
	}
	return fmt.Errorf("unknown channel type %q", c.Type)
}

func emoji(t string) string {
	switch t {
	case store.AlertFailure:
		return "❌"
	case store.AlertMissed:
		return "⏰"
	case store.AlertOffline:
		return "🔌"
	case store.AlertRecovered:
		return "✅"
	case store.AlertDuration:
		return "⏱️"
	}
	return "ℹ️"
}

// WebhookBody renders the request body and content type for a channel
// type (generic JSON for "webhook").
func WebhookBody(format string, m Message) ([]byte, string, error) {
	text := m.Text
	if m.URL != "" {
		text += "\n" + m.URL
	}
	switch format {
	case TypeDiscord:
		color := map[string]int{store.AlertFailure: 0xdc2626, store.AlertMissed: 0xd97706, store.AlertOffline: 0x6b7280, store.AlertRecovered: 0x16a34a, store.AlertDuration: 0xd97706}[m.Type]
		b, err := json.Marshal(map[string]any{
			"username": "Croncrow",
			"embeds": []map[string]any{{
				"title": emoji(m.Type) + " " + m.Title, "description": m.Text, "url": m.URL, "color": color,
				"timestamp": m.Time.UTC().Format(time.RFC3339),
			}},
		})
		return b, "application/json", err
	case TypeSlack:
		b, err := json.Marshal(map[string]any{"text": emoji(m.Type) + " *" + m.Title + "*\n" + text})
		return b, "application/json", err
	case TypeNtfy:
		return []byte(text), "text/plain; charset=utf-8", nil
	default:
		b, err := json.Marshal(m)
		return b, "application/json", err
	}
}

// NtfyURL returns the URL to post to: the server URL plus the topic.
func NtfyURL(base, topic string) string {
	if topic == "" {
		return base
	}
	return strings.TrimRight(base, "/") + "/" + url.PathEscape(strings.Trim(topic, "/"))
}

// Signature returns the X-Croncrow-Signature value for a signed webhook.
func Signature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (s *Sender) sendWebhook(ctx context.Context, format string, cfg map[string]string, m Message) error {
	body, ctype, err := WebhookBody(format, m)
	if err != nil {
		return err
	}
	target := cfg["url"]
	if format == TypeNtfy {
		target = NtfyURL(target, cfg["topic"])
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return &DeliveryError{Public: "delivery failed (invalid URL)", Detail: err}
	}
	req.Header.Set("Content-Type", ctype)
	req.Header.Set("User-Agent", "Croncrow")
	if format == TypeNtfy {
		req.Header.Set("Title", m.Title)
		req.Header.Set("Tags", map[string]string{store.AlertFailure: "x", store.AlertMissed: "alarm_clock", store.AlertOffline: "electric_plug", store.AlertRecovered: "white_check_mark", store.AlertDuration: "stopwatch"}[m.Type])
		if m.Type == store.AlertFailure || m.Type == store.AlertOffline {
			req.Header.Set("Priority", "high")
		}
		if m.URL != "" {
			req.Header.Set("Click", m.URL)
		}
	}
	if tok := cfg["token"]; tok != "" && format == TypeNtfy {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if secret := cfg["secret"]; secret != "" && format == TypeWebhook {
		req.Header.Set("X-Croncrow-Signature", Signature(secret, body))
	}
	client := s.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		inner := innerError(err)
		s.logger().Warn("notification delivery failed", "type", format, "target", redact(req.URL), "err", inner)
		if errors.Is(err, ErrBlockedAddress) {
			return &DeliveryError{Public: "delivery failed (destination address not allowed)", Detail: inner}
		}
		return &DeliveryError{Public: "delivery failed (connection error)", Detail: inner}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4*1024))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		s.logger().Warn("notification delivery failed", "type", format, "target", redact(req.URL), "status", resp.StatusCode)
		return &DeliveryError{Public: fmt.Sprintf("delivery failed (HTTP %d)", resp.StatusCode), Detail: fmt.Errorf("status %s", resp.Status)}
	}
	return nil
}

// EmailBody renders the message as an RFC 5322 email.
func EmailBody(from string, to []string, m Message) []byte {
	var b strings.Builder
	subject := "[Croncrow] " + m.Title
	fmt.Fprintf(&b, "From: %s\r\n", from)
	fmt.Fprintf(&b, "To: %s\r\n", strings.Join(to, ", "))
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", subject))
	fmt.Fprintf(&b, "Date: %s\r\n", m.Time.UTC().Format(time.RFC1123Z))
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n")
	body := m.Text
	if m.URL != "" {
		body += "\n\n" + m.URL
	}
	body += "\n\n-- \nCroncrow\n"
	b.WriteString(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n"))
	return []byte(b.String())
}

// ErrSMTPNotConfigured is returned when email is used without SMTP settings.
var ErrSMTPNotConfigured = errors.New("email is not configured on the server (CRONCROW_SMTP_HOST and CRONCROW_SMTP_FROM)")

func (s *Sender) sendEmail(ctx context.Context, to []string, m Message) error {
	cfg := s.SMTP
	if !cfg.Enabled() {
		return ErrSMTPNotConfigured
	}
	mode := cfg.TLS
	if mode == "" {
		mode = "starttls"
	}
	port := strconv.Itoa(cfg.Port)
	if cfg.Port == 0 {
		port = map[string]string{"tls": "465", "starttls": "587", "none": "25"}[mode]
	}
	addr := net.JoinHostPort(cfg.Host, port)
	dial := s.Dial
	if dial == nil {
		d := &net.Dialer{Timeout: 15 * time.Second}
		dial = func(ctx context.Context, addr string) (net.Conn, error) { return d.DialContext(ctx, "tcp", addr) }
	}
	conn, err := dial(ctx, addr)
	if err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	}
	tlsCfg := &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}
	if mode == "tls" {
		conn = tls.Client(conn, tlsCfg)
	}
	c, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if mode == "starttls" {
		if err := c.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("starttls: %w", err)
		}
	}
	if cfg.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)); err != nil {
			return fmt.Errorf("auth: %w", err)
		}
	}
	if err := c.Mail(cfg.From); err != nil {
		return err
	}
	for _, rcpt := range to {
		if err := c.Rcpt(rcpt); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(EmailBody(cfg.From, to, m)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
