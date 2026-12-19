package github

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/github/githubtest"
	"github.com/achedon12/croncrow/internal/sshpoll"
	"github.com/achedon12/croncrow/internal/store"
)

const testToken = "github_pat_11AAAAAAA0secretsecretsecret_abcdefghijklmnopqrstuvwxyz0123456789"

const nightly = `name: Nightly
on:
  push:
  schedule:
    - cron: "0 3 * * *"
    - cron: '30 15 * * 1-5'
jobs:
  build:
    runs-on: ubuntu-latest
`

func newFake(t *testing.T) *githubtest.Server {
	f := githubtest.New(t, "acme", "ops", testToken)
	f.SetWorkflows(
		githubtest.Workflow{ID: 11, Name: "Nightly", Path: ".github/workflows/nightly.yml", File: nightly},
		githubtest.Workflow{ID: 12, Name: "CI", Path: ".github/workflows/ci.yml", File: "on: [push, pull_request]\n"},
		githubtest.Workflow{ID: 13, Name: "Old", Path: ".github/workflows/old.yml", State: "disabled_inactivity", File: "on:\n  schedule:\n    - cron: '0 0 * * 0'\n"},
		githubtest.Workflow{ID: 14, Name: "Broken", Path: ".github/workflows/broken.yml", File: "on:\n  schedule:\n    - cron: '@daily'\n"},
		githubtest.Workflow{ID: 15, Name: "Elsewhere", Path: ".github/workflows/feature.yml"},
		githubtest.Workflow{ID: 16, Name: "CodeQL", Path: "dynamic/github-code-scanning/codeql"},
	)
	day := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	f.SetRuns(
		githubtest.Run{ID: 903, WorkflowID: 11, Status: "in_progress", CreatedAt: day.Add(15*time.Hour + 41*time.Minute), UpdatedAt: day.Add(15*time.Hour + 42*time.Minute)},
		githubtest.Run{ID: 902, WorkflowID: 11, Event: "push", Status: "completed", Conclusion: "success", CreatedAt: day.Add(9 * time.Hour), UpdatedAt: day.Add(9*time.Hour + time.Minute)},
		githubtest.Run{ID: 901, WorkflowID: 11, Status: "completed", Conclusion: "failure", CreatedAt: day.Add(3*time.Hour + 12*time.Minute), UpdatedAt: day.Add(3*time.Hour + 20*time.Minute)},
	)
	return f
}

// loopbackOK is the address policy of tests: their fake GitHub listens on
// loopback, which CheckIP refuses.
func loopbackOK(ip net.IP) error {
	if ip.IsLoopback() {
		return nil
	}
	return CheckIP(ip, false)
}

func testClient(t *testing.T, f *githubtest.Server) *Client {
	u, err := url.Parse(f.URL)
	if err != nil {
		t.Fatal(err)
	}
	return NewClient(u, loopbackOK)
}

func TestParseAPIURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://api.github.com":                "https://api.github.com",
		"https://github.example.com/api/v3/":    "https://github.example.com/api/v3",
		"http://127.0.0.1:8080":                 "",
		"http://localhost:9000/api":             "",
		"http://api.github.com":                 "",
		"ftp://api.github.com":                  "",
		"https://user:pw@api.github.com":        "",
		"https://api.github.com/?x=1":           "",
		"api.github.com":                        "",
		"https://github.example.com/api/v3#top": "",
	} {
		u, err := ParseAPIURL(in)
		switch {
		case want == "" && err == nil:
			t.Errorf("%q: accepted", in)
		case want != "" && (err != nil || u.String() != want):
			t.Errorf("%q: %v %v", in, u, err)
		}
	}
	u, _ := url.Parse("https://api.github.com")
	if WebURL(u) != "https://github.com" {
		t.Error(WebURL(u))
	}
	u, _ = url.Parse("https://ghe.example.com/api/v3")
	if WebURL(u) != "https://ghe.example.com" {
		t.Error(WebURL(u))
	}
}

func TestCollect(t *testing.T) {
	f := newFake(t)
	c := testClient(t, f)
	g := &store.GitHubRepo{ID: 7, Owner: "acme", Name: "ops"}
	res, err := Collect(t.Context(), c.Session(testToken, NewCache(), Rate{}), g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.DefaultBranch != "main" {
		t.Errorf("branch %q", res.DefaultBranch)
	}
	var got []string
	for _, j := range res.Jobs {
		got = append(got, j.Key(g.ID)+"|"+j.Name+"|"+j.Path+"|"+boolText(j.Disabled))
	}
	want := []string{
		"gh:7:11:0 3 * * *|Nightly|.github/workflows/nightly.yml|on",
		"gh:7:11:30 15 * * 1-5|Nightly|.github/workflows/nightly.yml|on",
		"gh:7:13:0 0 * * 0|Old|.github/workflows/old.yml|off",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("jobs:\n%s", strings.Join(got, "\n"))
	}
	if res.Jobs[0].HTMLURL != "https://github.com/acme/ops/actions/workflows/nightly.yml" {
		t.Errorf("workflow url %q", res.Jobs[0].HTMLURL)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], `broken.yml: invalid cron "@daily"`) {
		t.Errorf("warnings %q", res.Warnings)
	}
	// The push run is left out; the others go to the cron that triggered
	// them, oldest first.
	if len(res.Runs) != 2 {
		t.Fatalf("runs %+v", res.Runs)
	}
	failed, running := res.Runs[0], res.Runs[1]
	if failed.ID != 901 || failed.JobKey != "gh:7:11:0 3 * * *" || failed.ExitCode == nil || *failed.ExitCode != 1 || failed.EndedAt == nil ||
		failed.URL != "https://github.com/acme/ops/actions/runs/901" {
		t.Errorf("failed run %+v", failed)
	}
	if running.ID != 903 || running.JobKey != "gh:7:11:30 15 * * 1-5" || running.EndedAt != nil || running.ExitCode != nil {
		t.Errorf("running run %+v", running)
	}
	for _, r := range f.Requests() {
		if r.Auth != "Bearer "+testToken {
			t.Errorf("%s: authorization %q", r.Path, r.Auth)
		}
		if strings.Contains(r.Path, "/contents/") && r.Accept != mediaRaw {
			t.Errorf("%s: accept %q", r.Path, r.Accept)
		}
	}
}

func boolText(b bool) string {
	if b {
		return "off"
	}
	return "on"
}

// TestConditionalRequests checks a second poll revalidates every answer
// with its ETag, and that 304 answers give the same result.
func TestConditionalRequests(t *testing.T) {
	f := newFake(t)
	c := testClient(t, f)
	g := &store.GitHubRepo{ID: 7, Owner: "acme", Name: "ops"}
	cache := NewCache()
	first, err := Collect(t.Context(), c.Session(testToken, cache, Rate{}), g, nil)
	if err != nil {
		t.Fatal(err)
	}
	reqs := f.Requests()
	for _, r := range reqs {
		if r.IfNoneMatch != "" {
			t.Errorf("first poll: %s sent If-None-Match", r.Path)
		}
	}
	sess := c.Session(testToken, cache, Rate{})
	second, err := Collect(t.Context(), sess, g, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Every answer but the 404 (feature.yml is not on the default
	// branch) is revalidated.
	again := f.Requests()
	if len(again) != len(reqs) || sess.NotModified != len(reqs)-1 {
		t.Fatalf("%d requests, %d not modified, want %d", len(again), sess.NotModified, len(reqs)-1)
	}
	for _, r := range again {
		if (r.IfNoneMatch == "") != strings.HasSuffix(r.Path, "feature.yml") {
			t.Errorf("second poll: %s If-None-Match %q", r.Path, r.IfNoneMatch)
		}
	}
	if len(first.Jobs) != len(second.Jobs) || len(first.Runs) != len(second.Runs) {
		t.Fatalf("304 answers changed the result: %+v %+v", first, second)
	}
	// 304 answers do not count: the rate limit is where it was.
	if sess.Rate.Remaining == nil || *sess.Rate.Remaining != 4999-len(reqs)-1 {
		t.Errorf("remaining %v", sess.Rate.Remaining)
	}
}

func TestRateLimits(t *testing.T) {
	f := newFake(t)
	c := testClient(t, f)
	g := &store.GitHubRepo{ID: 7, Owner: "acme", Name: "ops"}
	now := time.Now()
	collect := func(rate Rate) (*Session, error) {
		sess := c.Session(testToken, nil, rate)
		_, err := Collect(t.Context(), sess, g, nil)
		return sess, err
	}
	var rl *RateLimitError

	// A secondary limit: Retry-After in seconds.
	f.Fail(http.StatusForbidden, "120")
	_, err := collect(Rate{})
	if !errors.As(err, &rl) || rl.Until.Sub(now) < 115*time.Second || rl.Until.Sub(now) > 130*time.Second {
		t.Fatalf("403 Retry-After: %v", err)
	}
	if next := NextPoll(now, 5*time.Minute, 0, err, Rate{}); next.Sub(now) != 5*time.Minute {
		t.Errorf("a short Retry-After waits the interval: %v", next.Sub(now))
	}
	f.Fail(http.StatusTooManyRequests, "3600")
	_, err = collect(Rate{})
	if !errors.As(err, &rl) || rl.Until.Sub(now) < 59*time.Minute {
		t.Fatalf("429 Retry-After: %v", err)
	}
	if next := NextPoll(now, 5*time.Minute, 0, err, Rate{}); next.Sub(now) < 59*time.Minute {
		t.Errorf("a long Retry-After holds the poll back: %v", next.Sub(now))
	}
	// The primary limit: nothing left until the reset.
	reset := now.Add(40 * time.Minute).Truncate(time.Second)
	f.SetRate(1, reset)
	f.Fail(http.StatusForbidden, "")
	_, err = collect(Rate{})
	if !errors.As(err, &rl) || !rl.Until.Equal(reset) {
		t.Fatalf("403 at 0 remaining: %v", err)
	}
	// A plain refusal is not a rate limit.
	f.SetRate(100, reset)
	_, err = collect(Rate{})
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusForbidden || !strings.Contains(err.Error(), "Actions and Contents") {
		t.Fatalf("403: %v", err)
	}
	f.Fail(0, "")
	// With the reserve reached, no request is made before the reset.
	low := 3
	f.Requests()
	_, err = collect(Rate{Remaining: &low, Reset: &reset})
	if !errors.As(err, &rl) || !rl.Until.Equal(reset) || len(f.Requests()) != 0 {
		t.Fatalf("reserve: %v", err)
	}
	// And the next poll waits for it.
	if next := NextPoll(now, 5*time.Minute, 0, nil, Rate{Remaining: &low, Reset: &reset}); !next.Equal(reset) {
		t.Errorf("next poll at %v, want the reset", next)
	}
}

func TestNextPollBackoff(t *testing.T) {
	now := time.Now()
	fail := errors.New("down")
	for failures, want := range map[int]time.Duration{
		0: 5 * time.Minute, 1: 10 * time.Minute, 2: 20 * time.Minute, 3: 40 * time.Minute, 6: 320 * time.Minute, 7: MaxBackoff, 30: MaxBackoff,
	} {
		if got := NextPoll(now, 5*time.Minute, failures, fail, Rate{}).Sub(now); got != want {
			t.Errorf("%d failures: %v, want %v", failures, got, want)
		}
	}
}

// TestTokenStaysWithTheAPI checks a redirect is not followed: the token
// only ever goes to the configured API.
func TestTokenStaysWithTheAPI(t *testing.T) {
	var mu sync.Mutex
	var leaked []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		leaked = append(leaked, r.Header.Get("Authorization"))
		mu.Unlock()
	}))
	defer other.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusMovedPermanently)
	}))
	defer api.Close()
	u, _ := url.Parse(api.URL)
	c := NewClient(u, loopbackOK)
	_, err := CheckRepo(t.Context(), c.Session(testToken, nil, Rate{}), "acme", "ops")
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusMovedPermanently {
		t.Fatalf("redirect: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(leaked) != 0 {
		t.Fatalf("the redirect was followed: %q", leaked)
	}
}

// TestRedirectToPrivateAddress checks a redirect to a private address (a
// metadata service, the LAN) is not followed either.
func TestRedirectToPrivateAddress(t *testing.T) {
	for _, target := range []string{"http://169.254.169.254/latest/meta-data/", "http://10.0.0.1/", "http://[fd00::1]/"} {
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target, http.StatusFound)
		}))
		u, _ := url.Parse(api.URL)
		_, err := CheckRepo(t.Context(), NewClient(u, loopbackOK).Session(testToken, nil, Rate{}), "acme", "ops")
		api.Close()
		var se *StatusError
		if !errors.As(err, &se) || se.Status != http.StatusFound {
			t.Errorf("redirect to %s: %v", target, err)
		}
	}
}

func TestCheckIP(t *testing.T) {
	for addr, want := range map[string][2]bool{ // allowed without, with the opt-in
		"140.82.112.6":    {true, true},
		"2606:50c0::1":    {true, true},
		"127.0.0.1":       {false, false},
		"::1":             {false, false},
		"0.0.0.0":         {false, false},
		"::":              {false, false},
		"169.254.169.254": {false, false},
		"fe80::1":         {false, false},
		"224.0.0.1":       {false, false},
		"ff02::1":         {false, false},
		"100.100.100.200": {false, false},
		"10.1.2.3":        {false, true},
		"172.16.0.1":      {false, true},
		"172.31.255.254":  {false, true},
		"192.168.1.10":    {false, true},
		"fd12:3456::1":    {false, true},
		"100.64.0.1":      {false, true},
		"100.127.255.254": {false, true},
		"172.32.0.1":      {true, true},
	} {
		ip := net.ParseIP(addr)
		for i, allowPrivate := range []bool{false, true} {
			if got := CheckIP(ip, allowPrivate) == nil; got != want[i] {
				t.Errorf("%s (allow private %t): allowed %t", addr, allowPrivate, got)
			}
		}
	}
	if CheckIP(nil, true) == nil {
		t.Error("no address allowed")
	}
}

// TestDialGuard checks connections go through the outbound address policy
// when the API is not on a loopback address.
func TestDialGuard(t *testing.T) {
	f := newFake(t)
	public, _ := url.Parse("https://github.example.com")
	c := NewClient(public, func(ip net.IP) error { return CheckIP(ip, true) })
	c.Base, _ = url.Parse(f.URL) // what a DNS answer pointing to loopback would reach
	_, err := CheckRepo(t.Context(), c.Session(testToken, nil, Rate{}), "acme", "ops")
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("loopback reached: %v", err)
	}
	if len(f.Requests()) != 0 {
		t.Fatal("the request went through")
	}
	if strings.Contains(err.Error(), f.URL) {
		t.Errorf("error shows the URL: %v", err)
	}
}

func TestResponseCap(t *testing.T) {
	big := strings.Repeat("x", maxRepoBody+10)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"default_branch":"` + big + `"}`))
	}))
	defer api.Close()
	u, _ := url.Parse(api.URL)
	_, err := CheckRepo(t.Context(), NewClient(u, loopbackOK).Session(testToken, nil, Rate{}), "acme", "ops")
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("%v", err)
	}
}

// TestNetworkErrorsAreGeneric checks a failed connection says so and no
// more: no address, no URL.
func TestNetworkErrorsAreGeneric(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	u, _ := url.Parse("http://" + addr)
	_, err = CheckRepo(t.Context(), NewClient(u, loopbackOK).Session(testToken, nil, Rate{}), "acme", "ops")
	if err == nil || err.Error() != "GitHub cannot be reached" {
		t.Fatalf("%v", err)
	}
}

// syncBuffer is a log destination tests read while the poller writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type sinkFunc func(ctx context.Context, g *store.GitHubRepo, res *Result) error

func (f sinkFunc) Apply(ctx context.Context, g *store.GitHubRepo, res *Result) error {
	return f(ctx, g, res)
}

func TestPoller(t *testing.T) {
	f := newFake(t)
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sealer, _ := sshpoll.NewSealerFor(bytes.Repeat([]byte{7}, 32), SealPurpose)
	sealed, _ := sealer.Seal([]byte(testToken))
	g, err := st.CreateGitHubRepo(t.Context(), &store.GitHubRepo{Owner: "acme", Name: "ops", Token: sealed, TokenHint: "github_pat_…6789", IntervalSeconds: 300})
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	var applied []*Result
	p := &Poller{Store: st, Sealer: sealer, Client: testClient(t, f), Log: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Sink: sinkFunc(func(_ context.Context, _ *store.GitHubRepo, res *Result) error {
			applied = append(applied, res)
			return nil
		})}
	if !Due(g, time.Now()) {
		t.Fatal("a new repository is not due")
	}
	p.Poll(t.Context(), g.ID)
	g, _ = st.GitHubRepoByID(t.Context(), g.ID)
	if len(applied) != 1 || g.LastError != "" || g.LastSuccessAt == nil || g.DefaultBranch != "main" || g.Failures != 0 {
		t.Fatalf("after a poll: %+v", g)
	}
	if g.NextPollAt == nil || g.NextPollAt.Sub(*g.LastPollAt) < 299*time.Second || Due(g, time.Now()) {
		t.Errorf("next poll %v", g.NextPollAt)
	}
	if g.RateLimitRemaining == nil || *g.RateLimitRemaining >= 4999 || g.RateLimitResetAt == nil {
		t.Errorf("rate limit %v %v", g.RateLimitRemaining, g.RateLimitResetAt)
	}
	if !strings.Contains(g.LastWarning, "invalid cron") {
		t.Errorf("warning %q", g.LastWarning)
	}

	// Failures back off.
	f.Fail(http.StatusInternalServerError, "")
	p.Poll(t.Context(), g.ID)
	p.Poll(t.Context(), g.ID)
	g, _ = st.GitHubRepoByID(t.Context(), g.ID)
	if g.Failures != 2 || !strings.Contains(g.LastError, "500") || g.NextPollAt.Sub(*g.LastPollAt) < 19*time.Minute {
		t.Fatalf("after failures: %d %q next in %v", g.Failures, g.LastError, g.NextPollAt.Sub(*g.LastPollAt))
	}
	// A rate limit is not a failure.
	f.Fail(http.StatusTooManyRequests, "600")
	p.Poll(t.Context(), g.ID)
	g, _ = st.GitHubRepoByID(t.Context(), g.ID)
	if g.Failures != 2 || !strings.Contains(g.LastError, "rate limit") {
		t.Fatalf("after a rate limit: %d %q", g.Failures, g.LastError)
	}
	f.Fail(0, "")
	p.Poll(t.Context(), g.ID)
	g, _ = st.GitHubRepoByID(t.Context(), g.ID)
	if g.Failures != 0 || g.LastError != "" {
		t.Fatalf("after a success: %d %q", g.Failures, g.LastError)
	}

	// A test needs the repository free.
	if err := p.Test(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	p.acquire(g.ID)
	if err := p.Test(t.Context(), g); !errors.Is(err, ErrBusy) {
		t.Fatalf("busy: %v", err)
	}
	p.release(g.ID)

	// A token sealed with another key.
	other, _ := sshpoll.NewSealerFor(bytes.Repeat([]byte{8}, 32), SealPurpose)
	p.Sealer = other
	if err := p.Test(t.Context(), g); err == nil || !strings.Contains(err.Error(), "enter it again") {
		t.Fatalf("another key: %v", err)
	}
	// Nor does a sealed SSH key open as a token.
	sshSealer, _ := sshpoll.NewSealer(bytes.Repeat([]byte{7}, 32))
	sshSealed, _ := sshSealer.Seal([]byte(testToken))
	p.Sealer = sealer
	if _, err := p.OpenToken(&store.GitHubRepo{Token: sshSealed}); err == nil {
		t.Fatal("a value sealed for SSH opened as a token")
	}

	if strings.Contains(logs.String(), "secretsecret") {
		t.Fatalf("the token is in the log:\n%s", logs.String())
	}
}
