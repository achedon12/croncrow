package export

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
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/sshpoll"
	"github.com/achedon12/croncrow/internal/store"
	"github.com/achedon12/croncrow/internal/version"
)

// The audit log stream posts every audit entry, one per request and in
// order, to a webhook: the entry's JSON, signed with HMAC-SHA256 of the
// timestamp and the body. The stream's place in the audit log is a
// cursor in the database, moved past an entry only once the webhook
// answered 2xx: a failure is retried (the same entry, with a backoff of
// 1 s doubling to 5 minutes) and a restart resumes where it was, so an
// entry can arrive twice but never out of order and never not at all,
// as long as the audit log keeps it. The first start, and every pass
// while the stream is off, move the cursor to the end: what was
// recorded before is not sent.

// CursorAuditStream is the stream's reader name (store.EventCursor).
const CursorAuditStream = "audit.webhook"

// Bounds of the audit log stream.
const (
	// MaxWebhookURLLen bounds the webhook's URL.
	MaxWebhookURLLen = 2000
	// MinWebhookSecretLen is the shortest secret an administrator may
	// give; a generated one has 32 random bytes.
	MinWebhookSecretLen = 16
	// streamBatch is the most entries read from the audit log at a time.
	streamBatch = 100
	// TestEntryAction is the action of the test entry (id 0).
	TestEntryAction = "audit.webhook_test"
)

// Headers of a delivery.
const (
	HeaderSignature = "X-Croncrow-Signature"
	HeaderTimestamp = "X-Croncrow-Timestamp"
)

// Sign is the X-Croncrow-Signature value of a delivery: "sha256=" and
// the hex HMAC-SHA256, keyed with the secret, of the timestamp (Unix
// seconds, as in X-Croncrow-Timestamp), a dot and the body.
func Sign(secret string, timestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	mac.Write([]byte{'.'})
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// GenerateWebhookSecret returns a new signing secret: 32 random bytes,
// in hex.
func GenerateWebhookSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "whsec_" + hex.EncodeToString(b)
}

// ValidWebhookSecret checks a secret an administrator gives.
func ValidWebhookSecret(s string) error {
	if len(s) < MinWebhookSecretLen || len(s) > MaxSecretLen {
		return fmt.Errorf("secret: %d to %d characters", MinWebhookSecretLen, MaxSecretLen)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return errors.New("secret: no control characters")
		}
	}
	return nil
}

// ParseWebhookURL checks the stream's URL and returns it trimmed: https
// (http only with CRONCROW_EXPORT_ALLOW_PRIVATE), a host allowed by
// policy, no credentials or fragment (a query is kept).
func ParseWebhookURL(raw string, policy netguard.Policy) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > MaxWebhookURLLen {
		return "", fmt.Errorf("url: the webhook's URL, such as https://siem.example.com/hooks/croncrow, %d characters at most", MaxWebhookURLLen)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Opaque != "" || u.User != nil || u.Fragment != "" {
		return "", errors.New("url: an https URL without credentials or fragment, such as https://siem.example.com/hooks/croncrow")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !policy.AllowPrivate {
			return "", errors.New("url: https only; http needs CRONCROW_EXPORT_ALLOW_PRIVATE=true (a receiver on a private network)")
		}
	default:
		return "", errors.New("url: an https URL, such as https://siem.example.com/hooks/croncrow")
	}
	if err := checkHost(u.Hostname(), policy); err != nil {
		return "", fmt.Errorf("url: %w", err)
	}
	return u.String(), nil
}

// AuditStream delivers the audit log to the webhook.
type AuditStream struct {
	Store *store.Store
	// Sealer opens the signing secret; nil without CRONCROW_SECRET_KEY
	// (nothing is then delivered).
	Sealer *sshpoll.Sealer
	Policy netguard.Policy
	Log    *slog.Logger
	// PollInterval is how often the audit log is read (default 5 s).
	PollInterval time.Duration
	// HTTPTLS: tests only, the client's TLS configuration.
	HTTPTLS *tls.Config

	wake     chan struct{}
	failures int
	retryAt  time.Time
}

// NewAuditStream returns the stream; call Run to start it.
func NewAuditStream(st *store.Store, sealer *sshpoll.Sealer, policy netguard.Policy, log *slog.Logger) *AuditStream {
	if log == nil {
		log = slog.Default()
	}
	return &AuditStream{Store: st, Sealer: sealer, Policy: policy, Log: log, PollInterval: 5 * time.Second, wake: make(chan struct{}, 1)}
}

// Wake makes the stream read its settings and try now, past its backoff
// (after a change of the settings).
func (a *AuditStream) Wake() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// Run delivers until ctx ends. A delivery under way then is cancelled,
// and its entry sent again at the next start.
func (a *AuditStream) Run(ctx context.Context) {
	interval := a.PollInterval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if a.pass(ctx) && ctx.Err() == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-a.wake:
			a.failures, a.retryAt = 0, time.Time{}
		}
	}
}

// pass delivers the next entries; true when a full batch went and more
// may wait.
func (a *AuditStream) pass(ctx context.Context) bool {
	w, err := a.Store.AuditWebhook(ctx)
	if err != nil {
		a.Log.Error("audit stream: settings not read", "err", err)
		return false
	}
	cur, ok, err := a.Store.EventCursor(ctx, CursorAuditStream)
	if err != nil {
		a.Log.Error("audit stream: cursor not read", "err", err)
		return false
	}
	top, err := a.Store.MaxAuditID(ctx)
	if err != nil {
		a.Log.Error("audit stream: audit log not read", "err", err)
		return false
	}
	if !ok || !w.Enabled || w.URL == "" || cur > top {
		if !ok || cur != top {
			if err := a.Store.SetEventCursor(ctx, CursorAuditStream, top); err != nil {
				a.Log.Error("audit stream: cursor not saved", "err", err)
			}
		}
		return false
	}
	if cur == top || time.Now().Before(a.retryAt) {
		return false
	}
	list, err := a.Store.AuditAfter(ctx, cur, streamBatch)
	if err != nil || len(list) == 0 {
		return false
	}
	secret, err := a.target(w)
	if err != nil {
		a.failed(ctx, err)
		return false
	}
	client := netguard.Client(a.Policy, sendTimeout, a.HTTPTLS)
	defer client.CloseIdleConnections()
	for i := range list {
		e := &list[i]
		if err := a.send(ctx, client, w.URL, secret, e); err != nil {
			if ctx.Err() == nil {
				a.failed(ctx, err)
			}
			return false
		}
		bg := context.WithoutCancel(ctx)
		if err := a.Store.SetEventCursor(bg, CursorAuditStream, e.ID); err != nil {
			a.Log.Error("audit stream: cursor not saved", "err", err)
			return false
		}
		_ = a.Store.RecordAuditWebhookDelivery(bg, e.ID, time.Now())
		a.failures, a.retryAt = 0, time.Time{}
	}
	return len(list) == streamBatch
}

// target checks the saved URL under the policy and opens the secret.
func (a *AuditStream) target(w *store.AuditWebhook) (string, error) {
	if _, err := ParseWebhookURL(w.URL, a.Policy); err != nil {
		return "", err
	}
	if len(w.Secret) == 0 {
		return "", errors.New("no signing secret: generate or give one")
	}
	return OpenSealed(a.Sealer, w.Secret, w.URL)
}

func (a *AuditStream) failed(ctx context.Context, err error) {
	if a.failures == 0 {
		a.Log.Warn("audit stream: delivery failed, will retry", "err", logsafe.Err(err))
	}
	a.failures++
	a.retryAt = time.Now().Add(backoff(a.failures))
	_ = a.Store.RecordAuditWebhookError(context.WithoutCancel(ctx), logsafe.Err(err), time.Now())
}

// send posts an entry, signed; nil only for a 2xx answer.
func (a *AuditStream) send(ctx context.Context, client *http.Client, target, secret string, e *store.AuditEntry) error {
	body, err := json.Marshal(e)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	ts := time.Now().Unix()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "croncrow/"+version.Version)
	req.Header.Set(HeaderTimestamp, strconv.FormatInt(ts, 10))
	req.Header.Set(HeaderSignature, Sign(secret, ts, body))
	res, err := client.Do(req)
	if err != nil {
		if errors.Is(err, netguard.ErrBlocked) {
			return errors.New("the webhook's address is not allowed")
		}
		// Without the URL, which may hold a token in its query.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("the webhook could not be reached: %w", err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("the webhook answered %d", res.StatusCode)
	}
	return nil
}

// Test posts a test entry (id 0, action audit.webhook_test) with the
// saved settings, past the stream: the cursor does not move.
func (a *AuditStream) Test(ctx context.Context, w *store.AuditWebhook) error {
	secret, err := a.target(w)
	if err != nil {
		return err
	}
	client := netguard.Client(a.Policy, sendTimeout, a.HTTPTLS)
	defer client.CloseIdleConnections()
	return a.send(ctx, client, w.URL, secret, &store.AuditEntry{At: time.Now().UTC().Truncate(time.Second), Actor: appName,
		Action: TestEntryAction, Details: "A test delivery of the audit log stream."})
}
