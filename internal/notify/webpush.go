package notify

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/store"
)

// Web push: messages to browsers through their vendor's push service
// (RFC 8030), signed with the server's VAPID key (RFC 8292) and encrypted
// for each browser (RFC 8291, aes128gcm content coding from RFC 8188).

// KeyVAPIDPrivate is the settings key of the VAPID private key (the P-256
// scalar, base64url). It is created on first need and never leaves the
// server.
const KeyVAPIDPrivate = "webpush_vapid_private_key"

// Web push limits.
const (
	// PushPerUser and PushTotal bound the subscriptions of one account
	// and of the server.
	PushPerUser = 20
	PushTotal   = 1000
	// PushEndpointMax is the longest endpoint URL accepted.
	PushEndpointMax = 2048
	// PushTTL is how long a push service keeps a message for a browser
	// that is offline.
	PushTTL = 24 * time.Hour
	// pushWorkers deliver to that many browsers at once.
	pushWorkers = 4
	// recordSize is the aes128gcm record size: one record holds the
	// whole payload (at most maxPayload bytes).
	recordSize = 4096
	maxPayload = 3072
)

// PushPolicy is the address policy of push endpoints, whatever the
// CRONCROW_NOTIFY_* settings say: push services are on the internet, and
// any signed-in user, viewers included, can register an endpoint.
var PushPolicy = Policy{BlockPrivate: true}

// WebPush holds the VAPID key and the subscriptions.
type WebPush struct {
	Store *store.Store
	// Subject returns the contact sent to push services in the VAPID
	// token (a mailto: or https: URL).
	Subject func(ctx context.Context) string

	mu  sync.Mutex
	key *ecdsa.PrivateKey
}

// NewWebPush returns the web push backend of a store.
func NewWebPush(st *store.Store, subject func(ctx context.Context) string) *WebPush {
	return &WebPush{Store: st, Subject: subject}
}

// privateKey loads the VAPID key, creating it on first use.
func (w *WebPush) privateKey(ctx context.Context) (*ecdsa.PrivateKey, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.key != nil {
		return w.key, nil
	}
	enc := w.Store.Setting(ctx, KeyVAPIDPrivate, "")
	if enc == "" {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		raw, err := k.Bytes()
		if err != nil {
			return nil, err
		}
		if enc, err = w.Store.InitSetting(ctx, KeyVAPIDPrivate, b64(raw)); err != nil {
			return nil, err
		}
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return nil, errors.New("stored VAPID key is not valid base64url")
	}
	k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return nil, errors.New("stored VAPID key is not a P-256 key")
	}
	w.key = k
	return k, nil
}

// PublicKey returns the VAPID public key, the applicationServerKey that
// browsers subscribe with (an uncompressed P-256 point, base64url).
func (w *WebPush) PublicKey(ctx context.Context) (string, error) {
	k, err := w.privateKey(ctx)
	if err != nil {
		return "", err
	}
	pub, err := k.PublicKey.Bytes()
	if err != nil {
		return "", err
	}
	return b64(pub), nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// decodeB64 reads base64url with or without padding (browsers send it
// without, some libraries with).
func decodeB64(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

// ValidatePushKeys checks a subscription's keys: p256dh must be a P-256
// public key (65 bytes, uncompressed) and auth a 16-byte secret.
func ValidatePushKeys(p256dh, auth string) error {
	pub, err := decodeB64(p256dh)
	if err != nil || len(pub) != 65 {
		return errors.New("keys.p256dh must be a P-256 public key (65 bytes, base64url)")
	}
	if _, err := ecdh.P256().NewPublicKey(pub); err != nil {
		return errors.New("keys.p256dh is not a point of P-256")
	}
	if a, err := decodeB64(auth); err != nil || len(a) != 16 {
		return errors.New("keys.auth must be 16 bytes, base64url")
	}
	return nil
}

// ValidatePushEndpoint checks an endpoint URL: https, a host name or an
// address the push policy allows, no user info, bounded length. Names are
// checked again at connect time, like every channel.
func ValidatePushEndpoint(raw string) error {
	if len(raw) > PushEndpointMax {
		return fmt.Errorf("endpoint is longer than %d characters", PushEndpointMax)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return errors.New("endpoint must be an https URL")
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return ErrBlockedAddress
	}
	if ip := net.ParseIP(host); ip != nil {
		if err := PushPolicy.CheckIP(ip); err != nil {
			return err
		}
	}
	return nil
}

// Encrypt encrypts a push message for a browser's keys (RFC 8291), as a
// single aes128gcm record (RFC 8188) with a fresh key pair and salt.
func Encrypt(p256dh, auth string, plaintext []byte) ([]byte, error) {
	ua, err := decodeB64(p256dh)
	if err != nil {
		return nil, err
	}
	secret, err := decodeB64(auth)
	if err != nil {
		return nil, err
	}
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return encrypt(ua, secret, plaintext, as, salt)
}

// encrypt is Encrypt with the application server's key pair and the salt
// given (the RFC's test vector fixes both).
func encrypt(uaPublic, authSecret, plaintext []byte, as *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(plaintext) > recordSize-17 {
		return nil, errors.New("push payload too large")
	}
	ua, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, err
	}
	shared, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPublic := as.PublicKey().Bytes()
	cek, nonce, err := deriveKeys(shared, authSecret, uaPublic, asPublic, salt)
	if err != nil {
		return nil, err
	}
	gcm, err := newGCM(cek)
	if err != nil {
		return nil, err
	}
	// Header: salt, record size, key id (the server's public key).
	header := make([]byte, 0, 16+4+1+len(asPublic))
	header = append(header, salt...)
	header = binary.BigEndian.AppendUint32(header, recordSize)
	header = append(header, byte(len(asPublic)))
	header = append(header, asPublic...)
	// One record, the last: the plaintext then the 0x02 delimiter.
	record := append(append(make([]byte, 0, len(plaintext)+1), plaintext...), 2)
	return gcm.Seal(header, nonce, record, nil), nil
}

// deriveKeys derives the content encryption key and the nonce (RFC 8291
// section 3.4, RFC 8188 section 2.2).
func deriveKeys(shared, authSecret, uaPublic, asPublic, salt []byte) (cek, nonce []byte, err error) {
	prkKey, err := hkdf.Extract(sha256.New, shared, authSecret)
	if err != nil {
		return nil, nil, err
	}
	info := "WebPush: info\x00" + string(uaPublic) + string(asPublic)
	ikm, err := hkdf.Expand(sha256.New, prkKey, info, 32)
	if err != nil {
		return nil, nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, nil, err
	}
	if cek, err = hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16); err != nil {
		return nil, nil, err
	}
	nonce, err = hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	return cek, nonce, err
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// vapidLifetime is how long a VAPID token is valid (RFC 8292 allows 24
// hours at most).
const vapidLifetime = 12 * time.Hour

// VAPIDAuthorization returns the Authorization header for a request to a
// push endpoint: an ES256 JWT for the endpoint's origin, and the public key.
func VAPIDAuthorization(key *ecdsa.PrivateKey, endpoint, subject string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return "", errors.New("invalid endpoint")
	}
	claims, err := json.Marshal(map[string]any{
		"aud": u.Scheme + "://" + u.Host,
		"exp": now.Add(vapidLifetime).Unix(),
		"sub": subject,
	})
	if err != nil {
		return "", err
	}
	input := b64([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64(claims)
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	pub, err := key.PublicKey.Bytes()
	if err != nil {
		return "", err
	}
	return "vapid t=" + input + "." + b64(sig) + ", k=" + b64(pub), nil
}

// PushPayload is what a browser receives, decrypted by its service
// worker: no run output, no command line, nothing secret.
type PushPayload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	// URL is a path of the interface to open on a tap.
	URL string `json:"url"`
	// Tag groups notifications: a new one replaces the previous one with
	// the same tag.
	Tag   string `json:"tag"`
	Event string `json:"event"`
}

// pushLink matches the interface paths a notification may open.
var pushLink = regexp.MustCompile(`^/(jobs/[0-9]{1,19}|hosts/[0-9]{1,19}|alerts)$`)

// PayloadFor builds the push payload of a message: its title, the first
// line of its text, both shortened, and the page to open.
func PayloadFor(m Message) PushPayload {
	link := m.Link
	if !pushLink.MatchString(link) {
		link = "/alerts"
	}
	body, _, _ := strings.Cut(m.Text, "\n")
	tag := "croncrow" + strings.ReplaceAll(link, "/", "-")
	if m.Type == "test" {
		tag = "croncrow-test"
	}
	return PushPayload{Title: shorten(m.Title, 120), Body: shorten(body, 240), URL: link, Tag: tag, Event: m.Type}
}

func shorten(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max-1]) + "…"
}

// pushUrgency is the Urgency header (RFC 8030 section 5.3): high for a
// failure or a host going offline, so a phone in power saving shows it.
func pushUrgency(m Message) string {
	if m.Type == store.AlertFailure || m.Type == store.AlertOffline {
		return "high"
	}
	return "normal"
}

// ParseUserIDs reads a web push channel's "users" setting: account ids
// separated by commas; empty means every subscribed browser.
func ParseUserIDs(s string) ([]int64, error) {
	var ids []int64
	for _, p := range splitList(s) {
		id, err := strconv.ParseInt(p, 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("users must be account ids separated by commas, got %q", p)
		}
		ids = append(ids, id)
	}
	if len(ids) > 100 {
		return nil, errors.New("users lists more than 100 accounts")
	}
	return ids, nil
}

// errGone marks a subscription the push service no longer knows.
var errGone = errors.New("subscription expired")

func (s *Sender) pushClient() *http.Client {
	if s.PushHTTP != nil {
		return s.PushHTTP
	}
	if s.HTTP != nil {
		return s.HTTP
	}
	return http.DefaultClient
}

// sendWebPush delivers m to the browsers of a web push channel. Expired
// subscriptions (404 or 410 from the push service) are deleted.
func (s *Sender) sendWebPush(ctx context.Context, c *store.Channel, m Message) error {
	w := s.WebPush
	if w == nil {
		return &DeliveryError{Public: "delivery failed (web push is not available)", Detail: errors.New("no web push backend")}
	}
	ids, err := ParseUserIDs(c.Config["users"])
	if err != nil {
		return &DeliveryError{Public: "delivery failed (invalid configuration)", Detail: err}
	}
	all, err := w.Store.PushTargets(ctx, ids)
	if err != nil {
		return err
	}
	subs := all[:0]
	for _, sub := range all {
		if !m.SkipUsers[sub.UserID] && (m.OnlyUsers == nil || m.OnlyUsers[sub.UserID]) {
			subs = append(subs, sub)
		}
	}
	if len(subs) == 0 && len(all) > 0 {
		// Everyone's preferences turned it down: nothing failed.
		return nil
	}
	if len(subs) == 0 {
		return &DeliveryError{Public: "no device has turned notifications on for this channel", Detail: errors.New("no subscription")}
	}
	key, err := w.privateKey(ctx)
	if err != nil {
		return err
	}
	subject := ""
	if w.Subject != nil {
		subject = w.Subject(ctx)
	}
	payload, err := json.Marshal(PayloadFor(m))
	if err != nil {
		return err
	}
	if len(payload) > maxPayload {
		return errors.New("push payload too large")
	}
	var (
		mu                      sync.Mutex
		wg                      sync.WaitGroup
		delivered, failed, gone int
		sem                     = make(chan struct{}, pushWorkers)
	)
	for i := range subs {
		sub := &subs[i]
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			err := s.pushOne(ctx, key, subject, sub, payload, pushUrgency(m))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				delivered++
				_ = w.Store.PushDelivered(ctx, sub.ID, true)
			case errors.Is(err, errGone):
				gone++
				_ = w.Store.DeletePushSubscription(ctx, sub.ID, 0)
			default:
				failed++
				_ = w.Store.PushDelivered(ctx, sub.ID, false)
			}
		}()
	}
	wg.Wait()
	switch {
	case failed > 0:
		return &DeliveryError{Public: fmt.Sprintf("delivery failed on %d of %d devices", failed, len(subs)), Detail: fmt.Errorf("%d failed, %d expired", failed, gone)}
	case delivered == 0:
		return &DeliveryError{Public: "no device left: the subscriptions had expired and were removed", Detail: errGone}
	}
	return nil
}

// pushOne sends one encrypted message. The endpoint is a capability URL:
// only its scheme and host are ever logged.
func (s *Sender) pushOne(ctx context.Context, key *ecdsa.PrivateKey, subject string, sub *store.PushSubscription, payload []byte, urgency string) error {
	body, err := Encrypt(sub.P256dh, sub.Auth, payload)
	if err != nil {
		return err
	}
	authz, err := VAPIDAuthorization(key, sub.Endpoint, subject, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", authz)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(PushTTL/time.Second)))
	req.Header.Set("Urgency", urgency)
	req.Header.Set("User-Agent", "Croncrow")
	resp, err := s.pushClient().Do(req)
	if err != nil {
		s.logger().Warn("web push delivery failed", "target", redact(req.URL), "err", logsafe.Err(innerError(err)))
		return innerError(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4*1024))
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		s.logger().Info("web push subscription expired: removed", "target", redact(req.URL), "subscription", sub.ID)
		return errGone
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		s.logger().Warn("web push delivery failed", "target", redact(req.URL), "status", resp.StatusCode)
		return fmt.Errorf("status %s", resp.Status)
	}
	return nil
}
