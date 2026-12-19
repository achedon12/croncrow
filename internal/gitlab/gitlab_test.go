package gitlab

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/gitlab/gitlabtest"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/sshpoll"
	"github.com/achedon12/croncrow/internal/store"
)

const testToken = "glpat-secretsecretsecret0123456789"

var day = time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)

func newFake(t *testing.T) *gitlabtest.Server {
	f := gitlabtest.New(t, "acme/infra/ops", testToken)
	f.SetSchedules(
		gitlabtest.Schedule{ID: 11, Description: "Nightly backup", Ref: "main", Cron: "0 3 * * *", Timezone: "Europe/Paris"},
		gitlabtest.Schedule{ID: 12, Description: "Weekday report", Ref: "refs/heads/main", Cron: "30 15 * * 1-5"},
		gitlabtest.Schedule{ID: 13, Description: "Old", Ref: "legacy", Cron: "0 0 * * 0", Inactive: true},
		gitlabtest.Schedule{ID: 14, Description: "Broken", Ref: "main", Cron: "not a cron"},
		gitlabtest.Schedule{ID: 15, Description: "Mars", Ref: "main", Cron: "0 1 * * *", Timezone: "Mars/Olympus"},
	)
	f.SetPipelines(
		gitlabtest.Pipeline{ID: 903, Ref: "main", Status: "running", CreatedAt: day.Add(15*time.Hour + 31*time.Minute), UpdatedAt: day.Add(15*time.Hour + 32*time.Minute)},
		gitlabtest.Pipeline{ID: 902, Ref: "main", Status: "success", Source: "push", CreatedAt: day.Add(9 * time.Hour), UpdatedAt: day.Add(9*time.Hour + time.Minute)},
		gitlabtest.Pipeline{ID: 901, Ref: "main", Status: "failed", CreatedAt: day.Add(2*time.Hour + 2*time.Minute), UpdatedAt: day.Add(2*time.Hour + 9*time.Minute)},
		gitlabtest.Pipeline{ID: 900, Ref: "feature", Status: "success", CreatedAt: day.Add(time.Hour), UpdatedAt: day.Add(time.Hour)},
	)
	return f
}

// testClient reaches the fake on loopback and trusts its certificate.
func testClient(f *gitlabtest.Server) *Client {
	return NewClient(netguard.Policy{AllowLoopback: true}, f.TLSConfig())
}

func session(t *testing.T, c *Client, base, token string, cache *Cache, rate Rate) *Session {
	t.Helper()
	u, err := ParseBaseURL(base)
	if err != nil {
		t.Fatal(err)
	}
	return c.Session(u, token, cache, rate)
}

func TestParseBaseURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://gitlab.com":                                    "https://gitlab.com",
		"https://GitLab.Example.com/":                           "https://gitlab.example.com",
		"https://git.example.com:8443/gitlab":                   "https://git.example.com:8443/gitlab",
		"http://gitlab.com":                                     "",
		"gitlab.com":                                            "",
		"https://user:pw@gitlab.com":                            "",
		"https://gitlab.com/?x=1":                               "",
		"https://gitlab.com/#top":                               "",
		"https://gitlab.com/api/v4":                             "",
		"https://gitlab.com/a/../b":                             "",
		"https://":                                              "",
		"ftp://gitlab.com":                                      "",
		"https://gitlab.com/" + strings.Repeat("x", MaxBaseURL): "",
	} {
		u, err := ParseBaseURL(in)
		switch {
		case want == "" && err == nil:
			t.Errorf("%q: accepted", in)
		case want != "" && (err != nil || u.String() != want):
			t.Errorf("%q: %v %v", in, u, err)
		}
	}
}

func TestValidPath(t *testing.T) {
	for in, want := range map[string]bool{
		"acme/ops":                          true,
		"acme/infra/ops":                    true,
		"a_b/c.d-e":                         true,
		"ops":                               false,
		"/acme/ops":                         false,
		"acme/ops/":                         false,
		"acme/../ops":                       false,
		"acme/ops.git":                      false,
		"acme/ops?x":                        false,
		"acme/-ops":                         false,
		strings.Repeat("a/", 200):           false,
		"acme/" + "xé":                      false,
		"acme/ops%2F..%2Fother":             false,
		"acme//ops":                         false,
		"acme/ops\n":                        false,
		"acme/.hidden":                      false,
		"acme/x" + strings.Repeat("y", 300): false,
	} {
		if got := ValidPath(in); got != want {
			t.Errorf("%q: %t, want %t", in, got, want)
		}
	}
}

func TestCollect(t *testing.T) {
	f := newFake(t)
	c := testClient(f)
	g := &store.GitLabProject{ID: 7, BaseURL: f.BaseURL(), Path: "acme/infra/ops"}
	res, err := Collect(t.Context(), session(t, c, f.BaseURL(), testToken, NewCache(), Rate{}), g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.WebURL != f.URL+"/acme/infra/ops" {
		t.Errorf("web url %q", res.WebURL)
	}
	var got []string
	for _, j := range res.Jobs {
		state := "on"
		if j.Inactive {
			state = "off"
		}
		got = append(got, j.Key(g.ID)+"|"+j.Description+"|"+j.Ref+"|"+j.Cron+"|"+j.Timezone+"|"+state)
	}
	want := []string{
		"gl:7:11|Nightly backup|main|0 3 * * *|Europe/Paris|on",
		"gl:7:12|Weekday report|main|30 15 * * 1-5|UTC|on",
		"gl:7:13|Old|legacy|0 0 * * 0|UTC|off",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("jobs:\n%s", strings.Join(got, "\n"))
	}
	if res.Jobs[0].WebURL != f.URL+"/acme/infra/ops/-/pipeline_schedules" {
		t.Errorf("schedule url %q", res.Jobs[0].WebURL)
	}
	if len(res.Warnings) != 2 || !strings.Contains(res.Warnings[0], `Broken: invalid cron "not a cron"`) ||
		!strings.Contains(res.Warnings[1], `Mars: unknown time zone "Mars/Olympus"`) {
		t.Errorf("warnings %q", res.Warnings)
	}
	// The push pipeline and the one of a ref without a schedule are left
	// out; the others go to the schedule that started them, oldest first:
	// 02:02 UTC is 03:02 in Paris.
	if len(res.Runs) != 2 {
		t.Fatalf("runs %+v", res.Runs)
	}
	failed, running := res.Runs[0], res.Runs[1]
	if failed.ID != 901 || failed.JobKey != "gl:7:11" || failed.ExitCode == nil || *failed.ExitCode != 1 || failed.EndedAt == nil ||
		!failed.EndedAt.Equal(day.Add(2*time.Hour+9*time.Minute)) || failed.URL != f.URL+"/acme/infra/ops/-/pipelines/901" {
		t.Errorf("failed run %+v", failed)
	}
	if running.ID != 903 || running.JobKey != "gl:7:12" || running.EndedAt != nil || running.ExitCode != nil {
		t.Errorf("running run %+v", running)
	}
	// The token went in the PRIVATE-TOKEN header, the path as one segment.
	reqs := f.Requests()
	if len(reqs) == 0 || reqs[0].Path != "/api/v4/projects/acme%2Finfra%2Fops" {
		t.Fatalf("requests %+v", reqs)
	}
	for _, r := range reqs {
		if r.PrivateToken != testToken {
			t.Errorf("%s: token %q", r.Path, r.PrivateToken)
		}
	}
}

func TestCollectUnderAPath(t *testing.T) {
	f := newFake(t)
	f.Prefix = "/gitlab"
	c := testClient(f)
	g := &store.GitLabProject{ID: 7, BaseURL: f.BaseURL(), Path: "acme/infra/ops"}
	res, err := Collect(t.Context(), session(t, c, f.BaseURL(), testToken, nil, Rate{}), g, nil)
	if err != nil || len(res.Jobs) != 3 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestOutcome(t *testing.T) {
	for status, want := range map[string]string{
		"success": "0", "skipped": "0", "failed": "1", "canceled": "end", "running": "", "pending": "", "created": "",
		"manual": "", "scheduled": "", "waiting_for_resource": "", "preparing": "",
	} {
		ended, exit := Outcome(status)
		got := ""
		switch {
		case ended && exit != nil:
			got = string(rune('0' + *exit))
		case ended:
			got = "end"
		}
		if got != want {
			t.Errorf("%s: %q, want %q", status, got, want)
		}
	}
}

func TestSchedulePages(t *testing.T) {
	f := newFake(t)
	var many []gitlabtest.Schedule
	for i := range MaxSchedules + 30 {
		many = append(many, gitlabtest.Schedule{ID: int64(i + 1), Description: "s", Ref: "main", Cron: "0 3 * * *"})
	}
	f.SetSchedules(many...)
	g := &store.GitLabProject{ID: 7, BaseURL: f.BaseURL(), Path: "acme/infra/ops"}
	res, err := Collect(t.Context(), session(t, testClient(f), f.BaseURL(), testToken, nil, Rate{}), g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Jobs) != MaxSchedules || len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "only the first") {
		t.Fatalf("%d jobs, warnings %q", len(res.Jobs), res.Warnings)
	}
}

// TestConditionalRequests checks a second poll revalidates the answers
// with their ETag, and that 304 answers give the same result.
func TestConditionalRequests(t *testing.T) {
	f := newFake(t)
	c := testClient(f)
	g := &store.GitLabProject{ID: 7, BaseURL: f.BaseURL(), Path: "acme/infra/ops"}
	cache := NewCache()
	first, err := Collect(t.Context(), session(t, c, f.BaseURL(), testToken, cache, Rate{}), g, nil)
	if err != nil {
		t.Fatal(err)
	}
	reqs := f.Requests()
	sess := session(t, c, f.BaseURL(), testToken, cache, Rate{})
	second, err := Collect(t.Context(), sess, g, nil)
	if err != nil {
		t.Fatal(err)
	}
	again := f.Requests()
	if len(again) != len(reqs) || sess.NotModified != len(reqs) {
		t.Fatalf("%d requests, %d not modified, want %d", len(again), sess.NotModified, len(reqs))
	}
	if len(first.Jobs) != len(second.Jobs) || len(first.Runs) != len(second.Runs) {
		t.Fatalf("304 answers changed the result: %+v %+v", first, second)
	}
}

func TestRateLimits(t *testing.T) {
	f := newFake(t)
	c := testClient(f)
	g := &store.GitLabProject{ID: 7, BaseURL: f.BaseURL(), Path: "acme/infra/ops"}
	now := time.Now()
	collect := func(rate Rate) error {
		_, err := Collect(t.Context(), session(t, c, f.BaseURL(), testToken, nil, rate), g, nil)
		return err
	}
	var rl *RateLimitError
	f.Fail(http.StatusTooManyRequests, "3600")
	err := collect(Rate{})
	if !errors.As(err, &rl) || rl.Until.Sub(now) < 59*time.Minute {
		t.Fatalf("429 Retry-After: %v", err)
	}
	if next := NextPoll(now, 5*time.Minute, 0, err, Rate{}); next.Sub(now) < 59*time.Minute {
		t.Errorf("a long Retry-After holds the poll back: %v", next.Sub(now))
	}
	// Without Retry-After, the reset time.
	reset := now.Add(40 * time.Minute).Truncate(time.Second)
	f.SetRate(0, reset)
	f.Fail(http.StatusTooManyRequests, "")
	if err := collect(Rate{}); !errors.As(err, &rl) || !rl.Until.Equal(reset) {
		t.Fatalf("429 without Retry-After: %v", err)
	}
	// A 403 is a refusal, not a rate limit.
	f.SetRate(100, reset)
	f.Fail(http.StatusForbidden, "")
	var se *StatusError
	if err := collect(Rate{}); !errors.As(err, &se) || !strings.Contains(err.Error(), "read_api") {
		t.Fatalf("403: %v", err)
	}
	f.Fail(0, "")
	// With the reserve reached, no request is made before the reset.
	low := 3
	f.Requests()
	if err := collect(Rate{Remaining: &low, Reset: &reset}); !errors.As(err, &rl) || !rl.Until.Equal(reset) || len(f.Requests()) != 0 {
		t.Fatalf("reserve: %v", err)
	}
	if next := NextPoll(now, 5*time.Minute, 0, nil, Rate{Remaining: &low, Reset: &reset}); !next.Equal(reset) {
		t.Errorf("next poll at %v, want the reset", next)
	}
}

func TestNextPollBackoff(t *testing.T) {
	now := time.Now()
	fail := errors.New("down")
	for failures, want := range map[int]time.Duration{
		0: 5 * time.Minute, 1: 10 * time.Minute, 3: 40 * time.Minute, 7: MaxBackoff, 30: MaxBackoff,
	} {
		if got := NextPoll(now, 5*time.Minute, failures, fail, Rate{}).Sub(now); got != want {
			t.Errorf("%d failures: %v, want %v", failures, got, want)
		}
	}
}

// TestTokenStaysWithTheGitLab checks a redirect is not followed: the
// token only ever goes to the project's GitLab.
func TestTokenStaysWithTheGitLab(t *testing.T) {
	var mu sync.Mutex
	var leaked []string
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		leaked = append(leaked, r.Header.Get("PRIVATE-TOKEN"))
		mu.Unlock()
	}))
	defer other.Close()
	f := newFake(t)
	f.Redirect(other.URL + "/api/v4/projects/1")
	err := CheckAccess(t.Context(), session(t, testClient(f), f.BaseURL(), testToken, nil, Rate{}), "acme/infra/ops")
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusFound || !strings.Contains(err.Error(), "not followed") {
		t.Fatalf("redirect: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(leaked) != 0 {
		t.Fatalf("the redirect was followed: %q", leaked)
	}
}

// TestPrivateAddressRefused checks connections go through netguard: a
// GitLab on this machine or the local network is refused without the
// opt-in, and the error does not show the address.
func TestPrivateAddressRefused(t *testing.T) {
	f := newFake(t)
	for _, policy := range []netguard.Policy{{}, {AllowPrivate: true}} {
		c := NewClient(policy, f.TLSConfig())
		err := CheckAccess(t.Context(), session(t, c, f.BaseURL(), testToken, nil, Rate{}), "acme/infra/ops")
		if !errors.Is(err, ErrBlockedAddress) {
			t.Fatalf("loopback reached with %+v: %v", policy, err)
		}
		if strings.Contains(err.Error(), "127.0.0.1") {
			t.Errorf("error shows the address: %v", err)
		}
	}
	if len(f.Requests()) != 0 {
		t.Fatal("a request went through")
	}
	if (netguard.Policy{}).Check(mustAddr("10.0.0.8")) == nil || (netguard.Policy{AllowPrivate: true}).Check(mustAddr("10.0.0.8")) != nil {
		t.Error("the private network policy")
	}
}

func TestResponseCap(t *testing.T) {
	big := strings.Repeat("x", maxProjectBody+10)
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":1,"web_url":"` + big + `"}`))
	}))
	defer api.Close()
	c := NewClient(netguard.Policy{AllowLoopback: true}, nil)
	c.HTTP = api.Client()
	err := CheckAccess(t.Context(), session(t, c, api.URL, testToken, nil, Rate{}), "acme/ops")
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
	c := NewClient(netguard.Policy{AllowLoopback: true}, nil)
	err = CheckAccess(t.Context(), session(t, c, "https://"+addr, testToken, nil, Rate{}), "acme/ops")
	if err == nil || err.Error() != "GitLab cannot be reached" {
		t.Fatalf("%v", err)
	}
	// An untrusted certificate says so.
	f := newFake(t)
	err = CheckAccess(t.Context(), session(t, NewClient(netguard.Policy{AllowLoopback: true}, nil), f.BaseURL(), testToken, nil, Rate{}), "acme/ops")
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("untrusted certificate: %v", err)
	}
}

func TestSealedTokenIsBoundToItsGitLab(t *testing.T) {
	sealer, _ := sshpoll.NewSealerFor(bytes.Repeat([]byte{7}, 32), SealPurpose)
	sealed, err := SealToken(sealer, "https://gitlab.example.com", testToken)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("secretsecret")) {
		t.Fatal("the token is in clear")
	}
	if tok, err := OpenToken(sealer, &store.GitLabProject{BaseURL: "https://GitLab.example.com", Token: sealed}); err != nil || tok != testToken {
		t.Fatalf("open: %q %v", tok, err)
	}
	if _, err := OpenToken(sealer, &store.GitLabProject{BaseURL: "https://evil.example.com", Token: sealed}); err == nil ||
		!strings.Contains(err.Error(), "another GitLab") {
		t.Fatalf("another GitLab: %v", err)
	}
	other, _ := sshpoll.NewSealerFor(bytes.Repeat([]byte{8}, 32), SealPurpose)
	if _, err := OpenToken(other, &store.GitLabProject{BaseURL: "https://gitlab.example.com", Token: sealed}); err == nil {
		t.Fatal("opened with another key")
	}
	// A GitHub token sealed with the same key does not open as a GitLab one.
	gh, _ := sshpoll.NewSealerFor(bytes.Repeat([]byte{7}, 32), "croncrow github token")
	ghSealed, _ := gh.Seal([]byte("https://gitlab.example.com\n" + testToken))
	if _, err := OpenToken(sealer, &store.GitLabProject{BaseURL: "https://gitlab.example.com", Token: ghSealed}); err == nil {
		t.Fatal("a value sealed for GitHub opened")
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

type sinkFunc func(ctx context.Context, g *store.GitLabProject, res *Result) error

func (f sinkFunc) Apply(ctx context.Context, g *store.GitLabProject, res *Result) error {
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
	sealed, _ := SealToken(sealer, f.BaseURL(), testToken)
	g, err := st.CreateGitLabProject(t.Context(), &store.GitLabProject{BaseURL: f.BaseURL(), Path: "acme/infra/ops", Token: sealed,
		TokenHint: "glpat-…6789", IntervalSeconds: 300})
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	var applied []*Result
	p := &Poller{Store: st, Sealer: sealer, Client: testClient(f), Log: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Sink: sinkFunc(func(_ context.Context, _ *store.GitLabProject, res *Result) error {
			applied = append(applied, res)
			return nil
		})}
	if !Due(g, time.Now()) {
		t.Fatal("a new project is not due")
	}
	p.Poll(t.Context(), g.ID)
	g, _ = st.GitLabProjectByID(t.Context(), g.ID)
	if len(applied) != 1 || g.LastError != "" || g.LastSuccessAt == nil || g.WebURL != f.URL+"/acme/infra/ops" || g.Failures != 0 {
		t.Fatalf("after a poll: %+v", g)
	}
	if g.NextPollAt == nil || g.NextPollAt.Sub(*g.LastPollAt) < 299*time.Second || Due(g, time.Now()) {
		t.Errorf("next poll %v", g.NextPollAt)
	}
	if g.RateLimitRemaining == nil || *g.RateLimitRemaining >= 1999 || g.RateLimitResetAt == nil {
		t.Errorf("rate limit %v %v", g.RateLimitRemaining, g.RateLimitResetAt)
	}
	if !strings.Contains(g.LastWarning, "invalid cron") {
		t.Errorf("warning %q", g.LastWarning)
	}

	// Failures back off; a rate limit is not a failure.
	f.Fail(http.StatusInternalServerError, "")
	p.Poll(t.Context(), g.ID)
	p.Poll(t.Context(), g.ID)
	g, _ = st.GitLabProjectByID(t.Context(), g.ID)
	if g.Failures != 2 || !strings.Contains(g.LastError, "500") || g.NextPollAt.Sub(*g.LastPollAt) < 19*time.Minute {
		t.Fatalf("after failures: %d %q", g.Failures, g.LastError)
	}
	f.Fail(http.StatusTooManyRequests, "600")
	p.Poll(t.Context(), g.ID)
	g, _ = st.GitLabProjectByID(t.Context(), g.ID)
	if g.Failures != 2 || !strings.Contains(g.LastError, "rate limit") {
		t.Fatalf("after a rate limit: %d %q", g.Failures, g.LastError)
	}
	f.Fail(0, "")
	p.Poll(t.Context(), g.ID)
	g, _ = st.GitLabProjectByID(t.Context(), g.ID)
	if g.Failures != 0 || g.LastError != "" {
		t.Fatalf("after a success: %d %q", g.Failures, g.LastError)
	}

	// A test needs the project free.
	if err := p.Test(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	p.acquire(g.ID)
	if err := p.Test(t.Context(), g); !errors.Is(err, ErrBusy) {
		t.Fatalf("busy: %v", err)
	}
	p.release(g.ID)

	// The token never follows the project to another GitLab, even if the
	// address changed in the database without a new token.
	moved := *g
	moved.BaseURL = "https://gitlab.com"
	f.Requests()
	if err := p.Test(t.Context(), &moved); err == nil || !strings.Contains(err.Error(), "another GitLab") {
		t.Fatalf("moved: %v", err)
	}
	if len(f.Requests()) != 0 {
		t.Fatal("a request was made")
	}
	if strings.Contains(logs.String(), "secretsecret") {
		t.Fatalf("the token is in the log:\n%s", logs.String())
	}
}

func TestProjectURL(t *testing.T) {
	if got := ProjectURL("https://gitlab.com", "acme/infra/ops"); got != "https://gitlab.com/acme/infra/ops" {
		t.Error(got)
	}
	if got := ProjectURL("http://gitlab.com", "acme/ops"); got != "" {
		t.Error(got)
	}
}

func mustAddr(s string) netip.Addr { return netip.MustParseAddr(s) }
