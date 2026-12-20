// Package notify delivers alerts by email (SMTP), webhooks (generic JSON,
// Discord, Slack, ntfy, Microsoft Teams, Mattermost), push services
// (Telegram, Gotify, Matrix, Pushover), incident management services
// (PagerDuty, Opsgenie), issue trackers (GitHub Issues, GitLab Issues,
// Jira), Apprise API servers and web push to browsers.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/store"
)

// Message is an alert ready to send. Its JSON form is the generic
// webhook's default body.
type Message struct {
	Type     string    `json:"event"`
	Title    string    `json:"title"`
	Text     string    `json:"message"`
	Hostname string    `json:"host,omitempty"`
	Job      string    `json:"job,omitempty"` // the job's label
	URL      string    `json:"url,omitempty"`
	Time     time.Time `json:"time"`
	// Link is the page of the interface about the message (/jobs/12,
	// /hosts/3, /alerts), set even without a public URL: web push opens
	// it in the app.
	Link string `json:"-"`
	// The job and the run the alert is about, when there is one.
	JobID    int64  `json:"job_id,omitempty"`
	JobType  string `json:"job_type,omitempty"`
	Schedule string `json:"schedule,omitempty"`
	Status   string `json:"status,omitempty"` // of the run
	ExitCode *int   `json:"exit_code,omitempty"`
	// RunID: the run, for the output excerpt of a ticket.
	RunID      int64      `json:"-"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
	DurationMs *int64     `json:"duration_ms,omitempty"`
	// The incident a failure or a missed run belongs to: its page, a link
	// that acknowledges it and links that snooze its job, keyed "1h", "4h"
	// and "24h" (each channel gets its own set; one link of a set works,
	// once).
	IncidentID  int64             `json:"incident_id,omitempty"`
	IncidentURL string            `json:"incident_url,omitempty"`
	AckURL      string            `json:"ack_url,omitempty"`
	SnoozeURLs  map[string]string `json:"snooze_urls,omitempty"`
	// RunbookURL is the page of the job's runbook, when it has one (its
	// own or one of its tags').
	RunbookURL string `json:"runbook_url,omitempty"`
	// Escalated: sent by an escalation rule, the incident still not
	// acknowledged.
	Escalated bool `json:"escalated,omitempty"`
	// Resolve: the incident closed; only incident services get this
	// message, to resolve the alert they opened for it.
	Resolve bool `json:"-"`
	// SkipUsers: accounts whose notification preferences turn this
	// message down; web push leaves their browsers out.
	SkipUsers map[int64]bool `json:"-"`
	// OnlyUsers, when set: the only accounts that may see what the message
	// is about (the team's members and the server administrators); web
	// push leaves out every other browser.
	OnlyUsers map[int64]bool `json:"-"`
	// Changes: what changed, for a "schedule_changed" message (the values
	// of a command are left out).
	Changes []ScheduleChange `json:"changes,omitempty"`
	// Digest is set on the weekly digest only.
	Digest *store.Digest `json:"digest,omitempty"`
	// SLO is set on a reliability objective's alert only.
	SLO *SLOInfo `json:"slo,omitempty"`
	// DiskForecast is set on a disk forecast's "disk_space" alert only.
	DiskForecast *DiskForecastInfo `json:"disk_forecast,omitempty"`
	// ServerURL is the server's public URL, for body templates.
	ServerURL string `json:"-"`
}

// SLOInfo is the reliability objective an "slo" message is about, and
// where its objective that alerts stands.
type SLOInfo struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Target     string `json:"target"` // job, tag or team
	Tag        string `json:"tag,omitempty"`
	TeamID     int64  `json:"team_id"`
	WindowDays int    `json:"window_days"`
	// Reason: "budget" (little error budget left) or "burn_rate" (spent
	// too fast); Threshold is the percentage or the factor it crossed.
	Reason    string  `json:"reason"`
	Threshold float64 `json:"threshold"`
	// Objective: "success" or "punctuality", the one that alerts.
	Objective        string   `json:"objective"`
	ObjectivePercent float64  `json:"objective_percent"`
	SLI              *float64 `json:"sli"`
	RemainingPercent float64  `json:"remaining_percent"`
	BurnRate1h       float64  `json:"burn_rate_1h"`
	BurnRate24h      float64  `json:"burn_rate_24h"`
	// Resolved: the objective is back above the threshold.
	Resolved bool `json:"resolved"`
}

// DiskForecastInfo is the file system a disk forecast's alert is about,
// and its forecast.
type DiskForecastInfo struct {
	Mount       string  `json:"mount"`
	UsedPercent float64 `json:"used_percent"`
	// DaysLeft and FullAt: when it will be full (nil: not filling, or
	// not known any more).
	DaysLeft          *float64   `json:"days_left"`
	FullAt            *time.Time `json:"full_at"`
	GrowthBytesPerDay *int64     `json:"growth_bytes_per_day"`
	// ThresholdDays: the host's setting, in days.
	ThresholdDays int `json:"threshold_days"`
	// Resolved: the file system is no longer expected full that soon.
	Resolved bool `json:"resolved"`
}

// ScheduleChange is a change of a job's definition, in a
// "schedule_changed" message.
type ScheduleChange struct {
	JobID int64  `json:"job_id"`
	Job   string `json:"job"`
	URL   string `json:"url,omitempty"`
	// Kind: changed, appeared, removed or restored.
	Kind string `json:"kind"`
	// Fields: the changed fields, old and new values; a command's are
	// empty (it can hold secrets).
	Fields map[string]FieldChange `json:"fields,omitempty"`
}

// FieldChange is the old and the new value of a field.
type FieldChange struct {
	Old string `json:"old"`
	New string `json:"new"`
}

// Channel types.
const (
	TypeEmail    = "email"
	TypeWebhook  = "webhook" // generic JSON, optionally signed
	TypeDiscord  = "discord"
	TypeSlack    = "slack"
	TypeNtfy     = "ntfy"
	TypeTelegram = "telegram"
	TypeGotify   = "gotify"
	TypeMatrix   = "matrix"
	TypePushover = "pushover"
	TypeWebPush  = "webpush"
	// TypeTeams posts an Adaptive Card to a Teams Workflows webhook.
	TypeTeams = "teams"
	// TypeMattermost posts to a Mattermost incoming webhook.
	TypeMattermost = "mattermost"
)

// Types lists every channel type.
var Types = []string{TypeEmail, TypeWebhook, TypeDiscord, TypeSlack, TypeNtfy, TypeTelegram, TypeGotify, TypeMatrix, TypePushover, TypeWebPush,
	TypeTeams, TypeMattermost, TypePagerDuty, TypeOpsgenie, TypeApprise, TypeGitHubIssues, TypeGitLabIssues, TypeJira}

// SecretURL reports whether a channel type's whole URL is a secret (its
// webhook URL lets anyone post): the API never shows it and keeps it when
// an update leaves it out.
func SecretURL(typ string) bool { return typ == TypeTeams || typ == TypeMattermost }

// SecretKeys are config keys returned masked by the API (the values of
// a webhook's headers are masked too, see MaskHeaders).
var SecretKeys = []string{"secret", "token", "user_key", KeyRoutingKey, KeyAPIKey, KeyConfigKey, KeyAppriseURLs, KeyPassword}

// Default API addresses of the hosted services.
const (
	TelegramAPI = "https://api.telegram.org"
	PushoverAPI = "https://api.pushover.net"
)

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
	// TelegramAPI and PushoverAPI replace the services' addresses (tests).
	TelegramAPI string
	PushoverAPI string
	// WebPush holds the VAPID key and the browser subscriptions; nil: no
	// web push.
	WebPush *WebPush
	// PushHTTP sends web push messages, under PushPolicy.
	PushHTTP *http.Client
	// IncidentHTTP sends to PagerDuty and Opsgenie: public addresses only
	// when nil. PagerDutyAPI and OpsgenieAPI replace the services'
	// addresses, whatever the region (tests).
	IncidentHTTP *http.Client
	PagerDutyAPI string
	OpsgenieAPI  string
	// Store keeps the issues the ticket channels opened (nil: no tickets
	// but the test).
	Store *store.Store
	// TicketAllowPrivate lets the ticket channels of a type reach private
	// addresses (CRONCROW_GITHUB_ALLOW_PRIVATE, CRONCROW_GITLAB_ALLOW_PRIVATE,
	// CRONCROW_JIRA_ALLOW_PRIVATE); public addresses only otherwise.
	// TicketHTTP replaces their client (tests).
	TicketAllowPrivate map[string]bool
	TicketHTTP         *http.Client
	ticketMu           sync.Mutex
	ticketClients      map[bool]*http.Client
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
	return &Sender{HTTP: guardedClient(policy), PushHTTP: guardedClient(PushPolicy)}
}

func guardedClient(policy Policy) *http.Client {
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
	return &http.Client{
		Transport:     transport,
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// redact keeps only scheme and host: webhook URLs often carry their
// token in the path or query.
func redact(u *url.URL) string {
	if u == nil {
		return ""
	}
	return logsafe.String(u.Scheme + "://" + u.Host)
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
		for _, t := range Events() {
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
	case TypeWebhook, TypeDiscord, TypeSlack, TypeNtfy, TypeGotify, TypeMatrix, TypeTeams, TypeMattermost, TypeApprise:
		u, err := url.Parse(c.Config["url"])
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("url must be an http(s) URL")
		}
		if c.Type == TypeTeams || c.Type == TypeMattermost {
			if err := validateChat(c, u); err != nil {
				return err
			}
		}
		if c.Type == TypeApprise {
			if err := validateApprise(c, u); err != nil {
				return err
			}
		}
		if c.Type == TypeWebhook {
			if err := validateWebhookBody(c); err != nil {
				return err
			}
		}
		if c.Type == TypeNtfy && strings.TrimSpace(c.Config["topic"]) == "" && strings.Trim(u.Path, "/") == "" {
			return errors.New("topic is required")
		}
		if c.Type == TypeGotify && !gotifyToken.MatchString(c.Config["token"]) {
			return errors.New("token must be a Gotify application token")
		}
		if c.Type == TypeMatrix {
			if !matrixToken.MatchString(c.Config["token"]) {
				return errors.New("token must be a Matrix access token")
			}
			if !matrixRoom.MatchString(c.Config["room_id"]) {
				return errors.New("room_id must be a Matrix room id, like !abcdef:example.org")
			}
		}
	case TypeTelegram:
		if !telegramToken.MatchString(c.Config["token"]) {
			return errors.New("token must be a Telegram bot token, like 123456:ABC-DEF")
		}
		if !telegramChat.MatchString(c.Config["chat_id"]) {
			return errors.New("chat_id must be a chat id (a number) or a @channel name")
		}
	case TypePushover:
		if !pushoverKey.MatchString(c.Config["token"]) {
			return errors.New("token must be a Pushover application token (30 letters and digits)")
		}
		if !pushoverKey.MatchString(c.Config["user_key"]) {
			return errors.New("user_key must be a Pushover user or group key (30 letters and digits)")
		}
	case TypeWebPush:
		if _, err := ParseUserIDs(c.Config["users"]); err != nil {
			return err
		}
	case TypePagerDuty, TypeOpsgenie:
		return validateIncidentService(c)
	case TypeGitHubIssues, TypeGitLabIssues, TypeJira:
		return validateTicket(c)
	default:
		return errors.New("type must be one of email, webhook, discord, slack, ntfy, telegram, gotify, matrix, pushover, webpush, teams, mattermost, pagerduty, opsgenie, apprise, github_issues, gitlab_issues, jira")
	}
	return nil
}

var (
	telegramToken = regexp.MustCompile(`^[0-9]{1,20}:[A-Za-z0-9_-]{20,100}$`)
	telegramChat  = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z0-9_]{4,64})$`)
	gotifyToken   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,200}$`)
	matrixToken   = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{1,512}$`)
	matrixRoom    = regexp.MustCompile(`^![^:\s/]{1,200}:[A-Za-z0-9.:\[\]-]{1,255}$`)
	pushoverKey   = regexp.MustCompile(`^[A-Za-z0-9]{30}$`)
)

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
	case TypeTelegram, TypeGotify, TypeMatrix, TypePushover:
		req, err := s.PushRequest(ctx, c.Type, c.Config, m)
		if err != nil {
			return &DeliveryError{Public: "delivery failed (invalid configuration)", Detail: err}
		}
		return s.do(req, c.Type)
	case TypeWebPush:
		return s.sendWebPush(ctx, c, m)
	case TypeTeams, TypeMattermost:
		return s.sendChat(ctx, c, m)
	case TypePagerDuty, TypeOpsgenie:
		return s.sendIncident(ctx, c, m)
	case TypeApprise:
		return s.sendApprise(ctx, c, m)
	case TypeGitHubIssues, TypeGitLabIssues, TypeJira:
		return s.sendTicket(ctx, c, m)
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
	case store.AlertChain:
		return "🔗"
	case store.AlertScheduleChanged:
		return "📝"
	case store.AlertDiskSpace:
		return "💾"
	case store.AlertDurationAnomaly:
		return "📈"
	case store.AlertSLO:
		return "🎯"
	case store.AlertFreeze:
		return "🧊"
	case EventDigest:
		return "📊"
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
		color := map[string]int{store.AlertFailure: 0xdc2626, store.AlertMissed: 0xd97706, store.AlertOffline: 0x6b7280, store.AlertRecovered: 0x16a34a, store.AlertDuration: 0xd97706, store.AlertChain: 0xdc2626, store.AlertScheduleChanged: 0x2563eb, store.AlertDiskSpace: 0xd97706, store.AlertDurationAnomaly: 0xd97706, store.AlertSLO: 0xd97706, store.AlertFreeze: 0x0891b2, EventDigest: 0x2563eb}[m.Type]
		description := m.Text
		if m.Digest != nil {
			description = DigestText(m.Digest, markdownText)
		}
		b, err := json.Marshal(map[string]any{
			"username": "Croncrow",
			"embeds": []map[string]any{{
				"title": emoji(m.Type) + " " + m.Title, "description": description, "url": m.URL, "color": color,
				"timestamp": m.Time.UTC().Format(time.RFC3339),
			}},
		})
		return b, "application/json", err
	case TypeSlack:
		if m.Digest != nil {
			text = DigestText(m.Digest, slackMarkdown)
			if m.URL != "" {
				text += "\n" + m.URL
			}
		}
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
	var extra []Header
	if format == TypeWebhook {
		if src := cfg[KeyTemplate]; src != "" {
			ctype = cfg[KeyContentType]
			if ctype == "" {
				ctype = DefaultContentType
			}
			if body, err = RenderTemplate(src, ctype, m); err != nil {
				return &DeliveryError{Public: "delivery failed (body template: " + err.Error() + ")", Detail: err}
			}
		}
		if extra, err = ParseHeaders(cfg[KeyHeaders]); err != nil {
			return &DeliveryError{Public: "delivery failed (" + err.Error() + ")", Detail: err}
		}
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
		req.Header.Set("Tags", map[string]string{store.AlertFailure: "x", store.AlertMissed: "alarm_clock", store.AlertOffline: "electric_plug", store.AlertRecovered: "white_check_mark", store.AlertDuration: "stopwatch", store.AlertChain: "link", store.AlertScheduleChanged: "memo", store.AlertDiskSpace: "floppy_disk", store.AlertDurationAnomaly: "chart_with_upwards_trend", store.AlertSLO: "dart", store.AlertFreeze: "ice_cube", EventDigest: "bar_chart"}[m.Type])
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
	for _, h := range extra {
		req.Header.Set(h.Name, h.Value)
	}
	if secret := cfg["secret"]; secret != "" && format == TypeWebhook {
		req.Header.Set("X-Croncrow-Signature", Signature(secret, body))
	}
	return s.do(req, format)
}

// do sends a request through the guarded client. Errors keep the details
// for the log and say little to API clients; the URL is never logged
// beyond its scheme and host (tokens live in paths and queries).
func (s *Sender) do(req *http.Request, format string) error {
	return s.doWith(s.HTTP, req, format)
}

func (s *Sender) doWith(client *http.Client, req *http.Request, format string) error {
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		inner := innerError(err)
		s.logger().Warn("notification delivery failed", "type", format, "target", redact(req.URL), "err", logsafe.Err(inner))
		if errors.Is(err, ErrBlockedAddress) || errors.Is(err, netguard.ErrBlocked) {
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

// EmailBody renders the message as an RFC 5322 email. Header values lose
// their line breaks and other control characters, so nothing in a title or
// an address can add a header, and the body is quoted-printable: its lines
// stay short and a line break in the text never ends the headers. The body
// keeps its line breaks and tabs and loses every other control character
// (terminal escapes of a job's output, a lone carriage return).
func EmailBody(from string, to []string, m Message) []byte {
	var b bytes.Buffer
	rcpt := make([]string, len(to))
	for i, t := range to {
		rcpt[i] = headerValue(t)
	}
	subject := "[Croncrow] " + headerValue(m.Title)
	fmt.Fprintf(&b, "From: %s\r\n", headerValue(from))
	fmt.Fprintf(&b, "To: %s\r\n", strings.Join(rcpt, ", "))
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", subject))
	fmt.Fprintf(&b, "Date: %s\r\n", m.Time.UTC().Format(time.RFC1123Z))
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
	body := m.Text
	if m.URL != "" {
		body += "\n\n" + m.URL
	}
	body += "\n\n-- \nCroncrow\n"
	qp := quotedprintable.NewWriter(&b)
	_, _ = qp.Write(mapBytes(strings.ReplaceAll(body, "\r\n", "\n"), &emailBodyBytes))
	_ = qp.Close()
	return b.Bytes()
}

// headerValue makes s safe in an email header: valid UTF-8, without line
// breaks (which would start a new header) or other control characters.
func headerValue(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return string(mapBytes(s, &emailHeaderBytes))
}

// emailHeaderBytes and emailBodyBytes say what each byte of a header value
// or of the body becomes in an email: itself, or a space for an ASCII
// control character (the body keeps line feeds and tabs). Every byte
// written is read from these tables, so no CR or LF of the input can reach
// a header, whatever the code before them did.
var emailHeaderBytes, emailBodyBytes = emailByteTables()

func emailByteTables() (header, body [256]byte) {
	for i := range 256 {
		c := byte(i)
		header[i], body[i] = c, c
		if c < 0x20 || c == 0x7f {
			header[i], body[i] = ' ', ' '
			if c == '\n' || c == '\t' {
				body[i] = c
			}
		}
	}
	return header, body
}

// mapBytes rewrites s byte by byte through table. Multi-byte UTF-8
// sequences are left whole: their bytes are all 0x80 or more.
func mapBytes(s string, table *[256]byte) []byte {
	out := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		out[i] = table[s[i]]
	}
	return out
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

// pushoverMax is the longest message Pushover accepts, in characters.
const pushoverMax = 1024

// truncate cuts s to at most n characters, ending with an ellipsis.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// pushText is the plain text of a message for the push services.
func pushText(m Message) string {
	text := m.Text
	if m.URL != "" {
		text += "\n" + m.URL
	}
	return text
}

func pushPriority(m Message, high, normal int) int {
	if m.Type == store.AlertFailure || m.Type == store.AlertOffline {
		return high
	}
	return normal
}

// PushRequest builds the request that sends m to Telegram, Gotify, Matrix
// or Pushover.
func (s *Sender) PushRequest(ctx context.Context, typ string, cfg map[string]string, m Message) (*http.Request, error) {
	var (
		method = http.MethodPost
		target string
		body   []byte
		ctype  = "application/json"
		err    error
	)
	headers := map[string]string{}
	switch typ {
	case TypeTelegram:
		base := s.TelegramAPI
		if base == "" {
			base = TelegramAPI
		}
		target = base + "/bot" + cfg["token"] + "/sendMessage"
		body, err = json.Marshal(map[string]any{
			"chat_id": cfg["chat_id"], "text": emoji(m.Type) + " " + m.Title + "\n\n" + pushText(m), "disable_web_page_preview": true,
		})
	case TypeGotify:
		target = strings.TrimRight(cfg["url"], "/") + "/message"
		headers["X-Gotify-Key"] = cfg["token"]
		msg := map[string]any{"title": m.Title, "message": pushText(m), "priority": pushPriority(m, 8, 5)}
		if m.URL != "" {
			msg["extras"] = map[string]any{"client::notification": map[string]any{"click": map[string]string{"url": m.URL}}}
		}
		body, err = json.Marshal(msg)
	case TypeMatrix:
		method = http.MethodPut
		txn := make([]byte, 12)
		if _, err := rand.Read(txn); err != nil {
			return nil, err
		}
		target = strings.TrimRight(cfg["url"], "/") + "/_matrix/client/v3/rooms/" + url.PathEscape(cfg["room_id"]) +
			"/send/m.room.message/croncrow-" + hex.EncodeToString(txn)
		headers["Authorization"] = "Bearer " + cfg["token"]
		body, err = json.Marshal(map[string]string{"msgtype": "m.text", "body": emoji(m.Type) + " " + m.Title + "\n" + pushText(m)})
	case TypePushover:
		base := s.PushoverAPI
		if base == "" {
			base = PushoverAPI
		}
		target = base + "/1/messages.json"
		form := url.Values{"token": {cfg["token"]}, "user": {cfg["user_key"]}, "title": {m.Title}, "message": {truncate(m.Text, pushoverMax)},
			"priority": {strconv.Itoa(pushPriority(m, 1, 0))}}
		if m.URL != "" {
			form.Set("url", m.URL)
		}
		body, ctype = []byte(form.Encode()), "application/x-www-form-urlencoded"
	default:
		return nil, fmt.Errorf("not a push service: %q", typ)
	}
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", ctype)
	req.Header.Set("User-Agent", "Croncrow")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return req, nil
}
