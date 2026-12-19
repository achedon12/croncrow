package stats

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

var ctx = context.Background()

func TestFromEnv(t *testing.T) {
	env := func(vars map[string]string) func(string) string { return func(k string) string { return vars[k] } }
	e, err := FromEnv(env(nil))
	if err != nil || e.FromEnv || e.Enabled || e.URL != DefaultURL {
		t.Fatalf("unset = %+v %v", e, err)
	}
	for raw, want := range map[string]bool{"true": true, "1": true, "YES": true, " on ": true, "false": false, "0": false, "no": false, "Off": false} {
		e, err := FromEnv(env(map[string]string{"CRONCROW_ANONYMOUS_STATS": raw}))
		if err != nil || !e.FromEnv || e.Enabled != want {
			t.Errorf("%q = %+v %v", raw, e, err)
		}
	}
	if _, err := FromEnv(env(map[string]string{"CRONCROW_ANONYMOUS_STATS": "yes please"})); err == nil {
		t.Error("an unclear flag was accepted")
	}
	e, err = FromEnv(env(map[string]string{"CRONCROW_STATS_URL": "https://Stats.Example.com/base/"}))
	if err != nil || e.URL != "https://stats.example.com/base" {
		t.Fatalf("url = %+v %v", e, err)
	}
	for _, bad := range []string{"http://stats.example.com", "https://user:pw@stats.example.com", "https://stats.example.com/?x=1", "https://stats.example.com/#f",
		"https://stats.example.com/a%2fb", "ftp://x", "https://", "https://exa mple.com", "https://stats.example.com/a/../b"} {
		if _, err := FromEnv(env(map[string]string{"CRONCROW_STATS_URL": bad})); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestBucketsAndSchedule(t *testing.T) {
	for n, want := range map[int]string{-1: "0", 0: "0", 1: "1", 2: "2-5", 5: "2-5", 6: "6-20", 20: "6-20", 21: "21-100", 100: "21-100", 101: "101+"} {
		if got := Bucket(n); got != want {
			t.Errorf("Bucket(%d) = %s", n, got)
		}
	}
	if Arch("amd64") != "amd64" || Arch("arm64") != "arm64" || Arch("riscv64") != "other" || OS("linux") != "linux" || OS("darwin") != "other" {
		t.Error("arch or os")
	}
	now := time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC)
	if first := FirstPingAt(now, 0.5); !first.Equal(now.Add(12 * time.Hour)) {
		t.Errorf("first = %s", first)
	}
	if next := NextPingAfter(now, 0.25); !next.Equal(time.Date(2026, 12, 19, 6, 0, 0, 0, time.UTC)) {
		t.Errorf("next = %s", next)
	}
	if Due(now.Add(time.Hour), now) || !Due(now, now) || !Due(now.Add(-time.Hour), now) || !Due(now.Add(72*time.Hour), now) {
		t.Error("due")
	}
}

type env struct {
	st       *store.Store
	r        *Reporter
	now      time.Time
	received []string
	srv      *httptest.Server
}

func setup(t *testing.T, e Env) *env {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	v := &env{st: st, now: time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC)}
	v.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.URL.Path != PingPath || r.Method != http.MethodPost || r.Header.Get("User-Agent") != "croncrow/dev" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("request = %s %s %v", r.Method, r.URL, r.Header)
		}
		v.received = append(v.received, string(b))
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(v.srv.Close)
	if e.URL == "" {
		e.URL = v.srv.URL
	}
	v.r = &Reporter{Store: st, Env: e, HTTP: v.srv.Client(), Now: func() time.Time { return v.now }, Random: func() float64 { return 0.5 }, ByDefault: true}
	return v
}

func TestPingsOnceADayWithoutIdentifyingData(t *testing.T) {
	v := setup(t, Env{})
	if _, err := v.st.CreateEnrollmentToken(ctx, "t", "tok", "ccen_ab", nil, 0, 0); err != nil {
		t.Fatal(err)
	}
	h, err := v.st.RegisterHost(ctx, "tok", protocol.HostInfo{Hostname: "secret-db-host.internal", Timezone: "UTC"}, "key", 60, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	_ = v.st.SyncInventory(ctx, h.ID, []protocol.Job{
		{Key: "a", Type: protocol.JobCron, Schedule: "* * * * *", Command: "/usr/bin/backup --password=hunter2"},
		{Key: "b", Type: protocol.JobTimer, Unit: "certbot.timer"},
	})
	_ = v.st.SaveChannel(ctx, &store.Channel{Name: "ops", Type: "email", Config: map[string]string{"to": "admin@example.com"}, Events: []string{"failure"}, Enabled: true})
	_, _ = v.st.CreatePushCheck(ctx, store.PushCheck{Name: "nightly", PeriodSeconds: 3600, GraceSeconds: 60})

	if v.r.Tick(ctx) {
		t.Fatal("sent before the first due time")
	}
	v.now = v.now.Add(12 * time.Hour)
	if !v.r.Tick(ctx) || len(v.received) != 1 {
		t.Fatalf("not sent: %v", v.received)
	}
	if v.r.Tick(ctx) || len(v.received) != 1 {
		t.Fatal("sent twice the same day")
	}
	body := v.received[0]
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	keys := []string{"project", "instance", "version", "arch", "os", "deploy", "hosts", "jobs", "cron", "timers", "anacron", "run_parts", "push",
		"mail", "webhook", "discord", "slack", "ntfy", "telegram", "gotify", "matrix", "pushover"}
	if len(got) != len(keys) {
		t.Errorf("keys = %v", got)
	}
	for _, k := range keys {
		if _, ok := got[k]; !ok {
			t.Errorf("missing %s", k)
		}
	}
	if got["project"] != "croncrow" || got["hosts"] != "1" || got["jobs"] != "2-5" || got["cron"] != "1" || got["timers"] != "1" || got["push"] != true || got["mail"] != true || got["slack"] != false {
		t.Errorf("body = %s", body)
	}
	for _, leak := range []string{"secret-db-host", "hunter2", "backup", "certbot", "example.com", "nightly", "ops", "127.0.0.1"} {
		if strings.Contains(body, leak) {
			t.Errorf("the body contains %q: %s", leak, body)
		}
	}
	if last := v.r.Last(ctx); last == nil || !last.OK || string(last.Body) != body {
		t.Errorf("last = %+v", last)
	}
	// The next day, again, with the same id.
	v.now = v.now.Add(36 * time.Hour)
	if !v.r.Tick(ctx) || !strings.Contains(v.received[1], got["instance"].(string)) {
		t.Fatalf("second day: %v", v.received)
	}
}

func TestOwnerChoiceAndNotice(t *testing.T) {
	v := setup(t, Env{})
	if v.r.Source(ctx) != "default" || !v.r.NoticeDue(ctx) {
		t.Fatal("default")
	}
	st, on, _ := v.r.Reconcile(ctx)
	if !on || !uuidV4.MatchString(st.Instance) {
		t.Fatalf("state = %+v", st)
	}
	if err := v.r.SetSharing(ctx, false); err != nil {
		t.Fatal(err)
	}
	if v.st.Setting(ctx, keyState, "") != "" || v.r.NoticeDue(ctx) || v.r.Source(ctx) != "owner" {
		t.Fatal("off kept the id or the notice")
	}
	v.now = v.now.Add(48 * time.Hour)
	if v.r.Tick(ctx) || len(v.received) != 0 {
		t.Fatal("sent while off")
	}
	// A new id when turned back on.
	_ = v.r.SetSharing(ctx, true)
	st2, on, _ := v.r.Reconcile(ctx)
	if !on || st2.Instance == st.Instance {
		t.Fatal("same id after turning back on")
	}
	// An unclear stored choice counts as off.
	_ = v.st.SetSetting(ctx, keyChoice, "maybe")
	if _, on, _ := v.r.Reconcile(ctx); on {
		t.Fatal("an unclear choice shares")
	}
	// A development build sends nothing until told to.
	_ = v.st.DeleteSetting(ctx, keyChoice)
	v.r.ByDefault = false
	if _, on, _ := v.r.Reconcile(ctx); on {
		t.Fatal("on by default in a development build")
	}
}

func TestEnvironmentWins(t *testing.T) {
	v := setup(t, Env{FromEnv: true, Enabled: false})
	_ = v.st.SetSetting(ctx, keyState, `{"instance":"0b7e3c1a-5d2f-4c8e-9a41-6f2d8b9e0c13","next_ping_at":1}`)
	_ = v.st.SetSetting(ctx, keyLast, `{"ok":true}`)
	v.r.Announce(ctx)
	if v.st.Setting(ctx, keyState, "") != "" || v.r.Last(ctx) != nil {
		t.Fatal("CRONCROW_ANONYMOUS_STATS=false kept the id")
	}
	if v.r.Tick(ctx) || v.r.NoticeDue(ctx) || v.r.Source(ctx) != "env" {
		t.Fatal("env off")
	}
	if err := v.r.SetSharing(ctx, true); err != ErrFromEnv {
		t.Fatalf("switch not read-only: %v", err)
	}
	on := setup(t, Env{FromEnv: true, Enabled: true})
	on.r.ByDefault = false
	_ = on.st.SetSetting(ctx, keyChoice, "off")
	if _, ok, _ := on.r.Reconcile(ctx); !ok {
		t.Fatal("CRONCROW_ANONYMOUS_STATS=true is off")
	}
}

func TestFailuresAreQuiet(t *testing.T) {
	v := setup(t, Env{})
	v.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.example.com/", http.StatusFound)
	})
	_, _, _ = v.r.Reconcile(ctx)
	v.now = v.now.Add(13 * time.Hour)
	if v.r.Tick(ctx) {
		t.Fatal("a redirect counted as sent")
	}
	if last := v.r.Last(ctx); last == nil || last.OK {
		t.Fatalf("last = %+v", last)
	}
	// Not retried the same day.
	v.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	if v.r.Tick(ctx) {
		t.Fatal("retried the same day")
	}
	// A malformed state is replaced.
	_ = v.st.SetSetting(ctx, keyState, `{"instance":"not-a-uuid"}`)
	if st, on, _ := v.r.Reconcile(ctx); !on || !uuidV4.MatchString(st.Instance) {
		t.Fatal("malformed state kept")
	}
}
