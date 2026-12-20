package export

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/store"
)

// verify checks a delivery the way docs/audit-log.md tells receivers to:
// hex HMAC-SHA256 of the timestamp, a dot and the raw body, compared in
// constant time, with the timestamp in a five minute window.
func verify(secret string, h http.Header, body []byte) bool {
	ts := h.Get("X-Croncrow-Timestamp")
	n, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || time.Since(time.Unix(n, 0)).Abs() > 5*time.Minute {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "." + string(body)))
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), []byte(h.Get("X-Croncrow-Signature")))
}

func TestSignature(t *testing.T) {
	// A fixed vector, also in the documentation's examples.
	got := Sign("whsec_test", 1767225600, []byte(`{"id":1}`))
	mac := hmac.New(sha256.New, []byte("whsec_test"))
	mac.Write([]byte(`1767225600.{"id":1}`))
	if want := "sha256=" + hex.EncodeToString(mac.Sum(nil)); got != want || got != "sha256=c288d7ec0b1747de22e35fbdbabba9772c8e0d64b7db67e546bc92b86c005ab8" {
		t.Fatalf("Sign = %s, want %s", got, want)
	}
	if Sign("other", 1767225600, []byte(`{"id":1}`)) == got || Sign("whsec_test", 1767225601, []byte(`{"id":1}`)) == got {
		t.Fatal("the signature does not depend on the secret or the timestamp")
	}
	a, b := GenerateWebhookSecret(), GenerateWebhookSecret()
	if a == b || len(a) != len("whsec_")+64 || ValidWebhookSecret(a) != nil {
		t.Fatalf("generated %q %q", a, b)
	}
	for _, bad := range []string{"", "short", "sixteen chars\n!!", strings.Repeat("x", MaxSecretLen+1)} {
		if ValidWebhookSecret(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

type delivery struct {
	header http.Header
	body   []byte
	entry  store.AuditEntry
}

type fakeReceiver struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	got    []delivery
}

func newFakeReceiver(t *testing.T) *fakeReceiver {
	f := &fakeReceiver{status: http.StatusOK}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		d := delivery{header: r.Header.Clone(), body: body}
		_ = json.Unmarshal(body, &d.entry)
		f.mu.Lock()
		f.got = append(f.got, d)
		status := f.status
		f.mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeReceiver) set(status int) {
	f.mu.Lock()
	f.status = status
	f.mu.Unlock()
}

func (f *fakeReceiver) take() []delivery {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.got
	f.got = nil
	return out
}

func saveWebhook(t *testing.T, st *store.Store, a *AuditStream, sealedFor, rawURL, secret string, enabled bool) {
	t.Helper()
	sealed, err := SealSecret(a.Sealer, sealedFor, secret)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAuditWebhook(t.Context(), &store.AuditWebhook{Enabled: enabled, URL: rawURL, Secret: sealed}, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func addAudit(t *testing.T, st *store.Store, actions ...string) {
	t.Helper()
	for _, action := range actions {
		if err := st.AddAudit(t.Context(), &store.AuditEntry{Action: action, Actor: "admin@example.com", Details: "a=1"}); err != nil {
			t.Fatal(err)
		}
	}
}

func cursorOf(t *testing.T, st *store.Store) int64 {
	t.Helper()
	cur, ok, err := st.EventCursor(t.Context(), CursorAuditStream)
	if err != nil || !ok {
		t.Fatalf("cursor %d %t %v", cur, ok, err)
	}
	return cur
}

func TestAuditStreamOrderRetryAndResume(t *testing.T) {
	st := newStore(t)
	ctx := t.Context()
	f := newFakeReceiver(t)
	const secret = "a-signing-secret-of-the-receiver"
	a := NewAuditStream(st, newSealer(t), local, quiet())
	saveWebhook(t, st, a, f.URL, f.URL, secret, true)

	// The history is not replayed: the first pass starts at the end.
	addAudit(t, st, "user.create")
	a.pass(ctx)
	if got := f.take(); len(got) != 0 || cursorOf(t, st) != 1 {
		t.Fatalf("history sent: %d", len(got))
	}

	addAudit(t, st, "channel.create", "channel.update", "channel.delete")
	a.pass(ctx)
	got := f.take()
	if len(got) != 3 {
		t.Fatalf("delivered %d", len(got))
	}
	for i, d := range got {
		if d.entry.ID != int64(i+2) || !verify(secret, d.header, d.body) || d.header.Get("Content-Type") != "application/json" {
			t.Fatalf("delivery %d: %+v %v", i, d.entry, d.header)
		}
		if verify("another secret!!", d.header, d.body) {
			t.Fatal("verified with another secret")
		}
	}
	if got[0].entry.Action != "channel.create" || got[2].entry.Action != "channel.delete" || got[1].entry.Details != "a=1" {
		t.Fatalf("entries %+v", got)
	}
	wh, _ := st.AuditWebhook(ctx)
	if cursorOf(t, st) != 4 || wh.LastDeliveredID == nil || *wh.LastDeliveredID != 4 || wh.LastDeliveredAt == nil {
		t.Fatalf("after delivery %+v", wh)
	}

	// A failure keeps the cursor on the entry, which waits for the
	// backoff.
	f.set(http.StatusServiceUnavailable)
	addAudit(t, st, "job.update", "job.delete")
	a.pass(ctx)
	if got := f.take(); len(got) != 1 || got[0].entry.ID != 5 {
		t.Fatalf("attempts %d", len(got))
	}
	wh, _ = st.AuditWebhook(ctx)
	if cursorOf(t, st) != 4 || !strings.Contains(wh.LastError, "503") || wh.LastErrorAt == nil {
		t.Fatalf("after a failure: cursor %d, %+v", cursorOf(t, st), wh)
	}
	a.pass(ctx)
	if got := f.take(); len(got) != 0 {
		t.Fatalf("retried before the backoff: %d", len(got))
	}
	if n, _ := st.CountAuditAfter(ctx, cursorOf(t, st)); n != 2 {
		t.Fatalf("pending %d", n)
	}

	// After a restart, the stream resumes at its cursor, in order.
	f.set(http.StatusNoContent)
	b := NewAuditStream(st, a.Sealer, local, quiet())
	b.pass(ctx)
	got = f.take()
	if len(got) != 2 || got[0].entry.ID != 5 || got[1].entry.ID != 6 || cursorOf(t, st) != 6 {
		t.Fatalf("after the restart %d deliveries, cursor %d", len(got), cursorOf(t, st))
	}

	// Off, the cursor follows the end: nothing is sent later.
	saveWebhook(t, st, b, f.URL, f.URL, secret, false)
	addAudit(t, st, "user.delete")
	b.pass(ctx)
	saveWebhook(t, st, b, f.URL, f.URL, secret, true)
	b.pass(ctx)
	if got := f.take(); len(got) != 0 || cursorOf(t, st) != 7 {
		t.Fatalf("sent while off: %d", len(got))
	}
}

func TestAuditStreamRunWakes(t *testing.T) {
	st := newStore(t)
	f := newFakeReceiver(t)
	a := NewAuditStream(st, newSealer(t), local, quiet())
	a.PollInterval = time.Hour
	saveWebhook(t, st, a, f.URL, f.URL, "a-signing-secret-of-the-receiver", true)
	addAudit(t, st, "user.create")
	ctx := t.Context()
	done := make(chan struct{})
	runCtx, stop := context.WithCancel(ctx)
	go func() {
		a.Run(runCtx)
		close(done)
	}()
	defer func() {
		stop()
		<-done
	}()
	// The first pass moved the cursor to the end; a full batch and
	// more then go without waiting for the next tick.
	deadline := time.Now().Add(5 * time.Second)
	for cur, ok, _ := st.EventCursor(ctx, CursorAuditStream); !ok || cur != 1; cur, ok, _ = st.EventCursor(ctx, CursorAuditStream) {
		if time.Now().After(deadline) {
			t.Fatal("no first pass")
		}
		time.Sleep(5 * time.Millisecond)
	}
	for i := 0; i < streamBatch+5; i++ {
		addAudit(t, st, "job.update")
	}
	a.Wake()
	for cursorOf(t, st) != streamBatch+6 {
		if time.Now().After(deadline) {
			t.Fatalf("cursor %d", cursorOf(t, st))
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := f.take(); len(got) != streamBatch+5 || got[0].entry.ID != 2 || got[len(got)-1].entry.ID != streamBatch+6 {
		t.Fatalf("delivered %d", len(got))
	}
}

func TestAuditStreamTargets(t *testing.T) {
	public := netguard.Policy{}
	for _, bad := range []string{
		"", "ftp://siem.example.com", "http://siem.example.com/hook", "https://user:pw@siem.example.com",
		"https://siem.example.com/#frag", "https://10.0.0.5/hook", "https://127.0.0.1/hook", "https://localhost/hook",
		"https://169.254.169.254/latest", "https://[fd00::1]/hook", "https://" + strings.Repeat("a", MaxWebhookURLLen) + ".com",
	} {
		if _, err := ParseWebhookURL(bad, public); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if u, err := ParseWebhookURL(" https://siem.example.com/hooks/croncrow?token=abc ", public); err != nil || u != "https://siem.example.com/hooks/croncrow?token=abc" {
		t.Fatalf("%q %v", u, err)
	}
	private := netguard.Policy{AllowPrivate: true}
	if _, err := ParseWebhookURL("http://10.0.0.5:8080/hook", private); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseWebhookURL("http://169.254.169.254/", private); err == nil {
		t.Fatal("link-local accepted with private networks allowed")
	}

	// A saved URL the policy refuses (the variable was turned off
	// since) gets nothing, and says why.
	st := newStore(t)
	ctx := t.Context()
	f := newFakeReceiver(t)
	a := NewAuditStream(st, newSealer(t), public, quiet())
	saveWebhook(t, st, a, f.URL, f.URL, "a-signing-secret-of-the-receiver", true)
	a.pass(ctx)
	addAudit(t, st, "user.create")
	a.pass(ctx)
	wh, _ := st.AuditWebhook(ctx)
	if got := f.take(); len(got) != 0 || cursorOf(t, st) != 0 || !strings.Contains(wh.LastError, "CRONCROW_EXPORT_ALLOW_PRIVATE") {
		t.Fatalf("private URL: %d deliveries, %+v", len(got), wh)
	}
	if err := a.Test(ctx, wh); err == nil {
		t.Fatal("test sent to a refused address")
	}
}

func TestAuditStreamSecretIsForItsURLOnly(t *testing.T) {
	st := newStore(t)
	ctx := t.Context()
	f := newFakeReceiver(t)
	a := NewAuditStream(st, newSealer(t), local, quiet())
	// A secret sealed for another URL (a database edited by hand) is
	// never sent: nothing is delivered.
	saveWebhook(t, st, a, "https://siem.example.com/hook", f.URL, "a-signing-secret-of-the-receiver", true)
	a.pass(ctx)
	addAudit(t, st, "user.create")
	a.pass(ctx)
	wh, _ := st.AuditWebhook(ctx)
	if got := f.take(); len(got) != 0 || !strings.Contains(wh.LastError, "another URL") {
		t.Fatalf("%d deliveries, %+v", len(got), wh)
	}
	// Without the secret key, nothing either.
	b := NewAuditStream(st, nil, local, quiet())
	if err := b.Test(ctx, wh); err == nil || !strings.Contains(err.Error(), "CRONCROW_SECRET_KEY") {
		t.Fatalf("test without the key: %v", err)
	}
	// The test entry is signed and moves nothing.
	saveWebhook(t, st, a, f.URL, f.URL, "a-signing-secret-of-the-receiver", true)
	wh, _ = st.AuditWebhook(ctx)
	if err := a.Test(ctx, wh); err != nil {
		t.Fatal(err)
	}
	got := f.take()
	if len(got) != 1 || got[0].entry.ID != 0 || got[0].entry.Action != TestEntryAction || !verify("a-signing-secret-of-the-receiver", got[0].header, got[0].body) {
		t.Fatalf("test %+v", got)
	}
	if cursorOf(t, st) != 0 {
		t.Fatal("the test moved the cursor")
	}
}
