package notify

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

func mustB64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The example of RFC 8291 appendix A.
func TestEncryptRFC8291Vector(t *testing.T) {
	as, err := ecdh.P256().NewPrivateKey(mustB64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	if got := b64(as.PublicKey().Bytes()); got != "BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8" {
		t.Fatalf("as_public = %s", got)
	}
	uaPublic := mustB64(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4")
	auth := mustB64(t, "BTBZMqHH6r4Tts7J_aSIgg")
	salt := mustB64(t, "DGv6ra1nlYgDCS1FRnbzlw")
	body, err := encrypt(uaPublic, auth, []byte("When I grow up, I want to be a watermelon"), as, salt)
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if got := b64(body); got != want {
		t.Fatalf("body =\n%s\nwant\n%s", got, want)
	}
	// And the browser side of the example decrypts it.
	ua, err := ecdh.P256().NewPrivateKey(mustB64(t, "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94"))
	if err != nil {
		t.Fatal(err)
	}
	if got := decryptPush(t, ua, auth, body); string(got) != "When I grow up, I want to be a watermelon" {
		t.Fatalf("decrypted %q", got)
	}
}

// decryptPush is what a browser does with a message (RFC 8291 and 8188).
func decryptPush(t *testing.T, ua *ecdh.PrivateKey, auth, body []byte) []byte {
	t.Helper()
	if len(body) < 21 {
		t.Fatalf("body too short: %d", len(body))
	}
	salt, rs, idLen := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	keyID, ciphertext := body[21:21+idLen], body[21+idLen:]
	if rs != 4096 || idLen != 65 || len(ciphertext) > int(rs) {
		t.Fatalf("header: rs %d, idlen %d, ciphertext %d", rs, idLen, len(ciphertext))
	}
	as, err := ecdh.P256().NewPublicKey(keyID)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := ua.ECDH(as)
	if err != nil {
		t.Fatal(err)
	}
	cek, nonce, err := deriveKeys(shared, auth, ua.PublicKey().Bytes(), keyID, salt)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := newGCM(cek)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	plain = bytes.TrimRight(plain, "\x00")
	if len(plain) == 0 || plain[len(plain)-1] != 2 {
		t.Fatalf("missing last-record delimiter: %x", plain)
	}
	return plain[:len(plain)-1]
}

// browser is a subscribed browser: its keys as PushManager makes them.
type browser struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newBrowser(t *testing.T) browser {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return browser{k, auth}
}

func (b browser) p256dh() string { return b64(b.key.PublicKey().Bytes()) }

func TestEncryptRoundTrip(t *testing.T) {
	b := newBrowser(t)
	for _, msg := range []string{"", "x", strings.Repeat("é", 1000)} {
		body, err := Encrypt(b.p256dh(), b64(b.auth), []byte(msg))
		if err != nil {
			t.Fatal(err)
		}
		if got := decryptPush(t, b.key, b.auth, body); string(got) != msg {
			t.Fatalf("round trip: %q", got)
		}
	}
	// Two encryptions of one message differ (fresh key and salt).
	one, _ := Encrypt(b.p256dh(), b64(b.auth), []byte("same"))
	two, _ := Encrypt(b.p256dh(), b64(b.auth), []byte("same"))
	if bytes.Equal(one, two) {
		t.Fatal("encryption is not randomised")
	}
	if _, err := Encrypt(b.p256dh(), b64(b.auth), make([]byte, 5000)); err == nil {
		t.Fatal("an oversized payload was encrypted")
	}
}

// checkVAPID verifies an Authorization header the way a push service does
// and returns its claims.
func checkVAPID(t *testing.T, header string) map[string]any {
	t.Helper()
	rest, ok := strings.CutPrefix(header, "vapid t=")
	if !ok {
		t.Fatalf("authorization = %q", header)
	}
	token, k, ok := strings.Cut(rest, ", k=")
	if !ok {
		t.Fatalf("no key in %q", header)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt = %q", token)
	}
	var head map[string]string
	if err := json.Unmarshal(mustB64(t, parts[0]), &head); err != nil || head["alg"] != "ES256" || head["typ"] != "JWT" {
		t.Fatalf("jwt header = %s %v", mustB64(t, parts[0]), err)
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), mustB64(t, k))
	if err != nil {
		t.Fatal(err)
	}
	sig := mustB64(t, parts[2])
	if len(sig) != 64 {
		t.Fatalf("signature is %d bytes", len(sig))
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("bad VAPID signature")
	}
	var claims map[string]any
	if err := json.Unmarshal(mustB64(t, parts[1]), &claims); err != nil {
		t.Fatal(err)
	}
	return claims
}

func TestVAPIDAuthorization(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	h, err := VAPIDAuthorization(key, "https://fcm.googleapis.com:443/fcm/send/abc?x=1", "mailto:ops@example.com", now)
	if err != nil {
		t.Fatal(err)
	}
	claims := checkVAPID(t, h)
	exp := time.Unix(int64(claims["exp"].(float64)), 0)
	if claims["aud"] != "https://fcm.googleapis.com:443" || claims["sub"] != "mailto:ops@example.com" ||
		!exp.After(now) || exp.After(now.Add(24*time.Hour)) {
		t.Fatalf("claims = %v", claims)
	}
	if strings.Contains(h, "/fcm/send/abc") {
		t.Fatal("the endpoint path is in the token")
	}
}

func TestValidatePushSubscription(t *testing.T) {
	b := newBrowser(t)
	if err := ValidatePushKeys(b.p256dh(), b64(b.auth)); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePushKeys(b.p256dh()+"==", base64.URLEncoding.EncodeToString(b.auth)); err != nil {
		t.Fatalf("padded keys: %v", err)
	}
	bad := [][2]string{
		{"", b64(b.auth)},
		{b64(make([]byte, 65)), b64(b.auth)}, // not on the curve
		{b64(b.key.PublicKey().Bytes()[:33]), b64(b.auth)},
		{b.p256dh(), b64(make([]byte, 8))},
		{b.p256dh(), "not base64!"},
	}
	for _, k := range bad {
		if err := ValidatePushKeys(k[0], k[1]); err == nil {
			t.Errorf("accepted keys %q %q", k[0], k[1])
		}
	}
	for _, ok := range []string{
		"https://fcm.googleapis.com/fcm/send/abc:def",
		"https://web.push.apple.com/QGx",
		"https://updates.push.services.mozilla.com/wpush/v2/gAAAA",
		"https://8.8.8.8/push",
	} {
		if err := ValidatePushEndpoint(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"http://fcm.googleapis.com/fcm/send/abc",
		"https://user:pw@push.example.com/x",
		"https://localhost/x", "https://push.localhost/x",
		"https://127.0.0.1/x", "https://10.0.0.5/x", "https://[::1]/x", "https://169.254.169.254/x", "https://100.64.1.1/x",
		"https://", "javascript:alert(1)", "https://push.example.com/" + strings.Repeat("a", PushEndpointMax),
	} {
		if err := ValidatePushEndpoint(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestPayloadFor(t *testing.T) {
	p := PayloadFor(Message{Type: store.AlertFailure, Title: "backup failed on db-1", Text: "backup failed (exit 2) at 2026-12-18T03:00:00Z.\nHost: db-1\nSchedule: 0 3 * * *",
		URL: "https://cron.example.com/jobs/4", Link: "/jobs/4"})
	if p.Title != "backup failed on db-1" || p.Body != "backup failed (exit 2) at 2026-12-18T03:00:00Z." || p.URL != "/jobs/4" || p.Tag != "croncrow-jobs-4" || p.Event != "failure" {
		t.Fatalf("payload = %+v", p)
	}
	// Only paths of the interface: anything else opens the alerts.
	for _, link := range []string{"", "https://evil.example.com/jobs/4", "//evil.example.com", "/jobs/4?x=1", "/jobs/../settings", "/settings"} {
		if p := PayloadFor(Message{Link: link}); p.URL != "/alerts" {
			t.Errorf("link %q gives %q", link, p.URL)
		}
	}
	long := PayloadFor(Message{Title: strings.Repeat("t", 500), Text: strings.Repeat("ü", 500)})
	if n := len([]rune(long.Title)); n != 120 {
		t.Errorf("title of %d runes", n)
	}
	if n := len([]rune(long.Body)); n != 240 {
		t.Errorf("body of %d runes", n)
	}
}

func TestParseUserIDs(t *testing.T) {
	if ids, err := ParseUserIDs(" 1, 3 ,12"); err != nil || len(ids) != 3 || ids[2] != 12 {
		t.Fatalf("ids = %v %v", ids, err)
	}
	if ids, err := ParseUserIDs(""); err != nil || ids != nil {
		t.Fatalf("empty = %v %v", ids, err)
	}
	for _, bad := range []string{"a", "0", "-1", "1;DROP"} {
		if _, err := ParseUserIDs(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	c := &store.Channel{Name: "phones", Type: TypeWebPush, Config: map[string]string{"users": "x"}}
	if err := Validate(c); err == nil {
		t.Fatal("invalid users accepted")
	}
	c.Config = map[string]string{}
	if err := Validate(c); err != nil {
		t.Fatal(err)
	}
}

type pushRequest struct {
	path   string
	header http.Header
	body   []byte
}

// pushService fakes a browser vendor's push service.
type pushService struct {
	*httptest.Server
	mu       sync.Mutex
	requests []pushRequest
	status   map[string]int // by path; 201 otherwise
}

func newPushService(t *testing.T) *pushService {
	ps := &pushService{status: map[string]int{}}
	ps.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		ps.mu.Lock()
		ps.requests = append(ps.requests, pushRequest{r.URL.Path, r.Header.Clone(), body})
		code := ps.status[r.URL.Path]
		ps.mu.Unlock()
		if code == 0 {
			code = http.StatusCreated
		}
		w.WriteHeader(code)
	}))
	t.Cleanup(ps.Close)
	return ps
}

func TestSendWebPush(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenPath(filepath.Join(t.TempDir(), "push.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u1, err := st.CreateFirstUser(ctx, "admin@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	u2, err := st.CreateUser(ctx, "viewer@example.com", "hash", store.RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	ps := newPushService(t)
	var logs bytes.Buffer
	s := &Sender{PushHTTP: ps.Client(), Log: slog.New(slog.NewTextHandler(&logs, nil)),
		WebPush: NewWebPush(st, func(context.Context) string { return "mailto:ops@example.com" })}

	phone, laptop, old := newBrowser(t), newBrowser(t), newBrowser(t)
	add := func(user int64, path string, b browser) {
		t.Helper()
		p := &store.PushSubscription{UserID: user, Endpoint: ps.URL + path, P256dh: b.p256dh(), Auth: b64(b.auth)}
		if err := st.SavePushSubscription(ctx, p, PushPerUser, PushTotal); err != nil {
			t.Fatal(err)
		}
	}
	c := &store.Channel{Name: "phones", Type: TypeWebPush, Config: map[string]string{}}
	if err := s.Send(ctx, c, msg); err == nil || !strings.Contains(err.Error(), "no device") {
		t.Fatalf("no subscription: %v", err)
	}
	add(u1.ID, "/send/phone-secret-token", phone)
	add(u2.ID, "/send/laptop", laptop)
	add(u2.ID, "/send/old", old)
	ps.status["/send/old"] = http.StatusGone

	m := msg
	m.Text = "backup.sh failed (exit 2).\nHost: db-1"
	m.Link = "/jobs/4"
	if err := s.Send(ctx, c, m); err != nil {
		t.Fatal(err)
	}
	if len(ps.requests) != 3 {
		t.Fatalf("requests = %d", len(ps.requests))
	}
	pub, _ := s.WebPush.PublicKey(ctx)
	for _, r := range ps.requests {
		h := r.header
		if h.Get("Content-Encoding") != "aes128gcm" || h.Get("Content-Type") != "application/octet-stream" || h.Get("TTL") != "86400" || h.Get("Urgency") != "high" {
			t.Fatalf("headers = %v", h)
		}
		claims := checkVAPID(t, h.Get("Authorization"))
		if claims["aud"] != ps.URL || claims["sub"] != "mailto:ops@example.com" || !strings.HasSuffix(h.Get("Authorization"), "k="+pub) {
			t.Fatalf("claims = %v", claims)
		}
		if bytes.Contains(r.body, []byte("backup")) {
			t.Fatal("the payload is not encrypted")
		}
	}
	for _, r := range ps.requests {
		if r.path != "/send/phone-secret-token" {
			continue
		}
		var p PushPayload
		if err := json.Unmarshal(decryptPush(t, phone.key, phone.auth, r.body), &p); err != nil {
			t.Fatal(err)
		}
		if p.Title != m.Title || p.Body != "backup.sh failed (exit 2)." || p.URL != "/jobs/4" || p.Tag != "croncrow-jobs-4" {
			t.Fatalf("payload = %+v", p)
		}
	}
	// The expired subscription is gone; the others recorded a success.
	subs, _ := st.PushSubscriptions(ctx, 0)
	if len(subs) != 2 || subs[0].LastSuccessAt == nil || subs[1].LastSuccessAt == nil {
		t.Fatalf("subscriptions = %+v", subs)
	}
	if strings.Contains(logs.String(), "secret-token") || strings.Contains(logs.String(), "/send/") {
		t.Fatalf("an endpoint path was logged: %s", logs.String())
	}

	// Accounts whose preferences turn the message down are left out; when
	// that is everyone, nothing failed.
	ps.requests = nil
	skip := Message{Type: store.AlertRecovered, Title: "back", SkipUsers: map[int64]bool{u2.ID: true}}
	if err := s.Send(ctx, c, skip); err != nil || len(ps.requests) != 1 || ps.requests[0].path != "/send/phone-secret-token" {
		t.Fatalf("skip: %v %+v", err, ps.requests)
	}
	ps.requests = nil
	skip.SkipUsers[u1.ID] = true
	if err := s.Send(ctx, c, skip); err != nil || len(ps.requests) != 0 {
		t.Fatalf("everyone skipped: %v %+v", err, ps.requests)
	}

	// Chosen accounts only.
	ps.requests = nil
	c.Config["users"] = strconv.FormatInt(u2.ID, 10)
	if err := s.Send(ctx, c, Message{Type: store.AlertRecovered, Title: "back"}); err != nil {
		t.Fatal(err)
	}
	if len(ps.requests) != 1 || ps.requests[0].path != "/send/laptop" || ps.requests[0].header.Get("Urgency") != "normal" {
		t.Fatalf("requests = %+v", ps.requests)
	}

	// A failing service is reported and counted, and the subscription stays.
	ps.status["/send/laptop"] = http.StatusTooManyRequests
	err = s.Send(ctx, c, msg)
	var de *DeliveryError
	if !errors.As(err, &de) || de.Public != "delivery failed on 1 of 1 devices" {
		t.Fatalf("err = %v", err)
	}
	subs, _ = st.PushSubscriptions(ctx, u2.ID)
	if len(subs) != 1 || subs[0].Failures != 1 {
		t.Fatalf("subscriptions = %+v", subs)
	}

	// The key pair is made once and kept in the settings.
	again := NewWebPush(st, nil)
	if k, _ := again.PublicKey(ctx); k != pub || st.Setting(ctx, KeyVAPIDPrivate, "") == "" {
		t.Fatalf("key changed: %s %s", k, pub)
	}
}

func TestPushEndpointsOnPrivateAddressesAreRefused(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenPath(filepath.Join(t.TempDir(), "push.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, _ := st.CreateFirstUser(ctx, "admin@example.com", "hash")
	ps := newPushService(t)
	b := newBrowser(t)
	// Stored directly: the API refuses such endpoints already. The dialer
	// refuses them again whatever the channel policy allows.
	if err := st.SavePushSubscription(ctx, &store.PushSubscription{UserID: u.ID, Endpoint: ps.URL + "/x", P256dh: b.p256dh(), Auth: b64(b.auth)}, 10, 10); err != nil {
		t.Fatal(err)
	}
	s := NewSender(Policy{AllowLoopback: true})
	s.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	s.WebPush = NewWebPush(st, nil)
	err = s.Send(ctx, &store.Channel{Type: TypeWebPush, Config: map[string]string{}}, msg)
	if err == nil || len(ps.requests) != 0 {
		t.Fatalf("err = %v, requests = %d", err, len(ps.requests))
	}
}
