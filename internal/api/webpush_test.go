package api

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/store"
)

// fakeSubscription is what a browser's PushManager gives.
func fakeSubscription(t *testing.T, endpoint string) map[string]any {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return map[string]any{"endpoint": endpoint, "keys": map[string]string{
		"p256dh": base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()),
		"auth":   base64.RawURLEncoding.EncodeToString(auth),
	}}
}

func TestPushSubscriptionsAPI(t *testing.T) {
	e := newEnv(t)
	e.setup()
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer", "password": "long enough pw"}), 201)
	v := e.as("v@example.com", "long enough pw")

	// Any signed-in user gets the public key; the private one stays in.
	var key struct {
		PublicKey  string `json:"public_key"`
		SubjectSet bool   `json:"subject_set"`
	}
	r := v.do("GET", "/api/push/key", nil)
	expect(t, r, 200)
	r.json(t, &key)
	if raw, err := base64.RawURLEncoding.DecodeString(key.PublicKey); err != nil || len(raw) != 65 || raw[0] != 4 || key.SubjectSet {
		t.Fatalf("key = %+v %v", key, err)
	}
	private := e.server.Store.Setting(t.Context(), notify.KeyVAPIDPrivate, "")
	if private == "" {
		t.Fatal("no private key stored")
	}
	for _, path := range []string{"/api/push/key", "/api/settings", "/api/channels", "/api/push/all-subscriptions"} {
		if strings.Contains(string(e.do("GET", path, nil).body), private) {
			t.Fatalf("%s returns the private key", path)
		}
	}
	// The key is stable, and an https public URL becomes the contact.
	expect(t, e.do("PUT", "/api/settings", map[string]string{"public_url": "https://cron.example.com"}), 200)
	var again struct {
		PublicKey  string `json:"public_key"`
		SubjectSet bool   `json:"subject_set"`
	}
	e.do("GET", "/api/push/key", nil).json(t, &again)
	if again.PublicKey != key.PublicKey || !again.SubjectSet {
		t.Fatalf("key again = %+v", again)
	}

	// Validation.
	good := fakeSubscription(t, "https://fcm.googleapis.com/fcm/send/viewer-phone")
	for _, bad := range []map[string]any{
		fakeSubscription(t, "http://fcm.googleapis.com/fcm/send/x"),
		fakeSubscription(t, "https://10.0.0.8/push"),
		fakeSubscription(t, "https://localhost/push"),
		{"endpoint": "https://fcm.googleapis.com/x", "keys": map[string]string{"p256dh": "short", "auth": "AAAAAAAAAAAAAAAAAAAAAA"}},
		{"endpoint": "https://fcm.googleapis.com/x"},
	} {
		if r := v.do("POST", "/api/push/subscriptions", bad); r.status != 400 {
			t.Errorf("%v: %d %s", bad["endpoint"], r.status, r.body)
		}
	}
	huge := fakeSubscription(t, "https://fcm.googleapis.com/x")
	huge["label"] = strings.Repeat("x", 9000)
	expect(t, v.do("POST", "/api/push/subscriptions", huge), 413)

	android := "Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0 Mobile Safari/537.36"
	r = v.do("POST", "/api/push/subscriptions", good, "User-Agent", android)
	expect(t, r, 201)
	var mine pushSubscriptionDTO
	r.json(t, &mine)
	if mine.Label != "Chrome on Android" || mine.Endpoint != good["endpoint"] || mine.Service != "fcm.googleapis.com" || mine.UserEmail != "" {
		t.Fatalf("created = %+v", mine)
	}
	// Sending it again updates the same device, with a label of its own.
	good["label"] = "  Léa's\tphone \x00 "
	r = v.do("POST", "/api/push/subscriptions", good)
	expect(t, r, 201)
	var updated pushSubscriptionDTO
	r.json(t, &updated)
	if updated.ID != mine.ID || updated.Label != "Léa's phone" {
		t.Fatalf("updated = %+v", updated)
	}

	r = e.do("POST", "/api/push/subscriptions", fakeSubscription(t, "https://web.push.apple.com/admin-mac"),
		"User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15")
	expect(t, r, 201)
	var adminMac pushSubscriptionDTO
	r.json(t, &adminMac)
	if adminMac.Label != "Safari on macOS" {
		t.Fatalf("admin = %+v", adminMac)
	}

	// Each one lists their own devices, with the endpoint.
	var list []pushSubscriptionDTO
	v.do("GET", "/api/push/subscriptions", nil).json(t, &list)
	if len(list) != 1 || list[0].ID != mine.ID || list[0].Endpoint == "" {
		t.Fatalf("viewer list = %+v", list)
	}
	// Admins see everyone's, without the endpoints.
	expect(t, v.do("GET", "/api/push/all-subscriptions", nil), 403)
	r = e.do("GET", "/api/push/all-subscriptions", nil)
	expect(t, r, 200)
	r.json(t, &list)
	if len(list) != 2 || list[0].UserEmail != "v@example.com" || strings.Contains(string(r.body), "endpoint") || strings.Contains(string(r.body), "viewer-phone") {
		t.Fatalf("all = %s", r.body)
	}

	// A viewer removes their own device only.
	expect(t, v.do("DELETE", "/api/push/subscriptions/"+itoa(adminMac.ID), nil), 404)
	expect(t, v.do("DELETE", "/api/push/all-subscriptions/"+itoa(adminMac.ID), nil), 403)
	expect(t, v.do("DELETE", "/api/push/subscriptions/"+itoa(mine.ID), nil), 204)
	expect(t, v.do("DELETE", "/api/push/subscriptions/"+itoa(mine.ID), nil), 404)
	// An admin removes anyone's.
	expect(t, e.do("DELETE", "/api/push/all-subscriptions/"+itoa(adminMac.ID), nil), 204)

	// At most 20 devices per account.
	for i := range notify.PushPerUser {
		expect(t, v.do("POST", "/api/push/subscriptions", fakeSubscription(t, "https://fcm.googleapis.com/fcm/send/"+strconv.Itoa(i))), 201)
	}
	expect(t, v.do("POST", "/api/push/subscriptions", fakeSubscription(t, "https://fcm.googleapis.com/fcm/send/more")), 409)
}

func TestWebPushChannel(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var (
		mu       sync.Mutex
		requests []*http.Request
	)
	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	defer service.Close()
	e.server.Monitor.Sender.PushHTTP = service.Client()

	expect(t, e.do("POST", "/api/channels", map[string]any{"name": "phones", "type": "webpush", "config": map[string]string{"users": "me"}, "events": []string{"failure"}}), 400)
	r := e.do("POST", "/api/channels", map[string]any{"name": "phones", "type": "webpush", "config": map[string]string{}, "events": []string{"failure"}})
	expect(t, r, 201)
	var ch channelJSON
	r.json(t, &ch)
	path := "/api/channels/" + itoa(ch.ID)
	// Nobody subscribed yet: the test says so.
	r = e.do("POST", path+"/test", nil)
	if r.status != 502 || !strings.Contains(string(r.body), "no device") {
		t.Fatalf("test without devices: %d %s", r.status, r.body)
	}

	// The fake service is on loopback, which the API refuses: stored directly.
	sub := fakeSubscription(t, service.URL+"/push/abc")
	keys := sub["keys"].(map[string]string)
	if err := e.server.Store.SavePushSubscription(t.Context(), &store.PushSubscription{UserID: 1, Endpoint: service.URL + "/push/abc",
		P256dh: keys["p256dh"], Auth: keys["auth"]}, notify.PushPerUser, notify.PushTotal); err != nil {
		t.Fatal(err)
	}
	expect(t, e.do("POST", path+"/test", nil), 204)
	if len(requests) != 1 || requests[0].URL.Path != "/push/abc" || requests[0].Header.Get("Content-Encoding") != "aes128gcm" ||
		!strings.HasPrefix(requests[0].Header.Get("Authorization"), "vapid t=") {
		t.Fatalf("requests = %+v", requests)
	}
	var list []pushSubscriptionDTO
	e.do("GET", "/api/push/subscriptions", nil).json(t, &list)
	if len(list) != 1 || list[0].LastSuccessAt == nil {
		t.Fatalf("list = %+v", list)
	}
}

func TestPWAFilesAndHeaders(t *testing.T) {
	e := newEnv(t)
	e.server.UI = fstest.MapFS{
		"index.html":           {Data: []byte("<html>app</html>")},
		"sw.js":                {Data: []byte("self.addEventListener('push', () => {})")},
		"manifest.webmanifest": {Data: []byte(`{"name":"Croncrow"}`)},
		"icons/icon-192.png":   {Data: []byte("png")},
	}
	r := e.do("GET", "/sw.js", nil)
	if r.status != 200 || r.header.Get("Cache-Control") != "no-cache" || !strings.HasPrefix(r.header.Get("Content-Type"), "text/javascript") {
		t.Fatalf("sw.js: %d %v", r.status, r.header)
	}
	r = e.do("GET", "/manifest.webmanifest", nil)
	if r.status != 200 || r.header.Get("Cache-Control") != "no-cache" || r.header.Get("Content-Type") != "application/manifest+json" {
		t.Fatalf("manifest: %d %v", r.status, r.header)
	}
	csp := r.header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "worker-src 'self'") || !strings.Contains(csp, "manifest-src 'self'") {
		t.Fatalf("csp = %s", csp)
	}
	expect(t, e.do("GET", "/icons/missing.png", nil), 404)
}

func TestVAPIDSubject(t *testing.T) {
	if s := VAPIDSubject("mailto:ops@example.com", "https://cron.example.com"); s != "mailto:ops@example.com" {
		t.Fatal(s)
	}
	if s := VAPIDSubject("", "https://cron.example.com"); s != "https://cron.example.com" {
		t.Fatal(s)
	}
	if s := VAPIDSubject("", "http://cron.lan:8080"); s != fallbackVAPIDSubject {
		t.Fatal(s)
	}
	for _, ok := range []string{"mailto:ops@example.com", "https://cron.example.com/contact"} {
		if _, err := ConfigFromEnv(func(k string) string { return map[string]string{"CRONCROW_WEBPUSH_SUBJECT": ok}[k] }); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"ops@example.com", "http://cron.example.com", "mailto:", "mailto:a@", "mailto:a b@example.com"} {
		if _, err := ConfigFromEnv(func(k string) string { return map[string]string{"CRONCROW_WEBPUSH_SUBJECT": bad}[k] }); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
