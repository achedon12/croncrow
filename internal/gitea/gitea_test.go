package gitea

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

	"github.com/achedon12/croncrow/internal/gitea/giteatest"
	"github.com/achedon12/croncrow/internal/github"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/sshpoll"
	"github.com/achedon12/croncrow/internal/store"
)

const testToken = "0123456789abcdef0123456789abcdefsecretse"

var day = time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)

const nightly = `name: Nightly backup
on:
  schedule:
    - cron: '0 3 * * *'
    - cron: '30 15 * * 1-5'
    - cron: '0 3 * * *'
  workflow_dispatch:
jobs: {}
`

func newFake(t *testing.T, forgejo bool) *giteatest.Server {
	f := giteatest.New(t, "acme", "ops", testToken)
	f.Forgejo = forgejo
	f.SetWorkflows(
		giteatest.Workflow{Name: "nightly.yml", File: nightly},
		giteatest.Workflow{Name: "zoned.yaml", File: "on:\n  schedule:\n    - cron: 'TZ=Europe/Paris 0 4 * * *'\n    - cron: '@daily'\n    - cron: '@every 1h'\n    - cron: '0 1 * * *'\n      timezone: Asia/Tokyo\n"},
		giteatest.Workflow{Name: "broken.yml", File: "on:\n  schedule:\n    - cron: 'not a cron'\n    - cron: 'TZ=Mars/Olympus 0 1 * * *'\n"},
		giteatest.Workflow{Name: "push.yml", File: "on: push\n"},
		giteatest.Workflow{Name: "README.md", File: "not a workflow"},
		// Not read: Gitea uses .gitea/workflows when it exists.
		giteatest.Workflow{Dir: ".github/workflows", Name: "other.yml", File: "on:\n  schedule:\n    - cron: '0 0 * * *'\n"},
	)
	f.SetRuns(
		giteatest.Run{ID: 903, File: "nightly.yml", Status: "in_progress", CreatedAt: day.Add(15*time.Hour + 31*time.Minute), StartedAt: day.Add(15*time.Hour + 32*time.Minute)},
		giteatest.Run{ID: 902, File: "nightly.yml", Status: "completed", Conclusion: "success", Event: "push", CreatedAt: day.Add(9 * time.Hour), EndedAt: day.Add(9*time.Hour + time.Minute)},
		giteatest.Run{ID: 901, File: "nightly.yml", Status: "completed", Conclusion: "failure", CreatedAt: day.Add(3*time.Hour + 2*time.Minute),
			StartedAt: day.Add(3*time.Hour + 3*time.Minute), EndedAt: day.Add(3*time.Hour + 9*time.Minute)},
		giteatest.Run{ID: 900, File: "zoned.yaml", Status: "completed", Conclusion: "cancelled", CreatedAt: day.Add(3*time.Hour + time.Minute)},
		giteatest.Run{ID: 899, File: "gone.yml", Status: "completed", Conclusion: "success", CreatedAt: day.Add(time.Hour)},
	)
	return f
}

// testClient reaches the fake on loopback and trusts its certificate.
func testClient(f *giteatest.Server) *Client {
	return NewClient(netguard.Policy{AllowLoopback: true}, f.TLSConfig())
}

func session(t *testing.T, c *Client, base, token string, cache *Cache) *Session {
	t.Helper()
	u, err := ParseBaseURL(base)
	if err != nil {
		t.Fatal(err)
	}
	return c.Session(u, token, cache)
}

func repo(f *giteatest.Server, flavour string) *store.GiteaRepo {
	return &store.GiteaRepo{ID: 7, BaseURL: f.BaseURL(), Flavour: flavour, Owner: "acme", Name: "ops"}
}

func TestParseBaseURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://codeberg.org":                                    "https://codeberg.org",
		"https://Git.Example.com/":                                "https://git.example.com",
		"https://git.example.com:8443/gitea":                      "https://git.example.com:8443/gitea",
		"http://codeberg.org":                                     "",
		"codeberg.org":                                            "",
		"https://user:pw@codeberg.org":                            "",
		"https://codeberg.org/?x=1":                               "",
		"https://codeberg.org/#top":                               "",
		"https://codeberg.org/api/v1":                             "",
		"https://codeberg.org/a/../b":                             "",
		"https://":                                                "",
		"https://codeberg.org/" + strings.Repeat("x", MaxBaseURL): "",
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

func TestValidNames(t *testing.T) {
	for in, want := range map[string]bool{
		"acme": true, "a_b.c-d": true, "-x": true, ".hidden": false, "a..b": false, "a/b": false, "": false,
		"é": false, strings.Repeat("a", 101): false, "x\n": false,
	} {
		if got := ValidOwner(in); got != want {
			t.Errorf("owner %q: %t, want %t", in, got, want)
		}
	}
	if ValidName("ops.git") || ValidName("ops.GIT") || !ValidName("ops.github") {
		t.Error(".git suffix")
	}
}

func TestValidCron(t *testing.T) {
	for in, want := range map[string]bool{
		"0 3 * * *": true, "@daily": true, "@hourly": true, "@reboot": false, "@every 1h": false, "0 0 * * * *": false,
		"61 * * * *": false, "": false, strings.Repeat("1", 101): false,
	} {
		if got := ValidCron(in); got != want {
			t.Errorf("%q: %t, want %t", in, got, want)
		}
	}
}

func TestOutcome(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"completed", "success"}: "0", {"completed", "skipped"}: "0", {"completed", "failure"}: "1", {"completed", "cancelled"}: "end",
		{"completed", ""}: "end", {"in_progress", ""}: "", {"queued", ""}: "", {"pending", ""}: "",
		{"success", ""}: "0", {"skipped", ""}: "0", {"failure", ""}: "1", {"cancelled", ""}: "end", {"running", ""}: "",
		{"waiting", ""}: "", {"blocked", ""}: "", {"unknown", ""}: "",
	} {
		ended, exit := Outcome(in[0], in[1])
		got := ""
		switch {
		case ended && exit != nil:
			got = string(rune('0' + *exit))
		case ended:
			got = "end"
		}
		if got != want {
			t.Errorf("%v: %q, want %q", in, got, want)
		}
	}
}

func TestWorkflowDirs(t *testing.T) {
	if got := WorkflowDirs(store.FlavourForgejo); strings.Join(got, ",") != ".forgejo/workflows,.gitea/workflows,.github/workflows" {
		t.Error(got)
	}
	if got := WorkflowDirs(store.FlavourGitea); strings.Join(got, ",") != ".gitea/workflows,.github/workflows" {
		t.Error(got)
	}
}

func TestCollect(t *testing.T) {
	for _, forgejo := range []bool{false, true} {
		flavour := store.FlavourGitea
		if forgejo {
			flavour = store.FlavourForgejo
		}
		t.Run(flavour, func(t *testing.T) {
			f := newFake(t, forgejo)
			g := repo(f, flavour)
			res, err := Collect(t.Context(), session(t, testClient(f), f.BaseURL(), testToken, NewCache()), g, nil)
			if err != nil {
				t.Fatal(err)
			}
			if res.DefaultBranch != "main" || res.WebURL != f.URL+"/acme/ops" {
				t.Errorf("repo %q %q", res.DefaultBranch, res.WebURL)
			}
			var got []string
			for _, j := range res.Jobs {
				got = append(got, j.Key(g.ID)+"|"+j.Name+"|"+j.Path+"|"+j.Cron+"|"+j.Timezone)
			}
			// The timezone key is Forgejo's only.
			tokyo := "gt:7:zoned.yaml:0 1 * * *|zoned.yaml|.gitea/workflows/zoned.yaml|0 1 * * *|UTC"
			if forgejo {
				tokyo = "gt:7:zoned.yaml:0 1 * * *@Asia/Tokyo|zoned.yaml|.gitea/workflows/zoned.yaml|0 1 * * *|Asia/Tokyo"
			}
			want := []string{
				"gt:7:nightly.yml:0 3 * * *|Nightly backup|.gitea/workflows/nightly.yml|0 3 * * *|UTC",
				"gt:7:nightly.yml:30 15 * * 1-5|Nightly backup|.gitea/workflows/nightly.yml|30 15 * * 1-5|UTC",
				"gt:7:zoned.yaml:0 4 * * *@Europe/Paris|zoned.yaml|.gitea/workflows/zoned.yaml|0 4 * * *|Europe/Paris",
				"gt:7:zoned.yaml:@daily|zoned.yaml|.gitea/workflows/zoned.yaml|@daily|UTC",
				tokyo,
			}
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Fatalf("jobs:\n%s", strings.Join(got, "\n"))
			}
			if res.Jobs[0].HTMLURL != f.URL+"/acme/ops/src/branch/main/.gitea/workflows/nightly.yml" || res.Jobs[0].Disabled {
				t.Errorf("job %+v", res.Jobs[0])
			}
			warnings := strings.Join(res.Warnings, "\n")
			for _, w := range []string{`broken.yml: invalid cron "not a cron"`, `broken.yml: unknown time zone "Mars/Olympus"`, `zoned.yaml: invalid cron "@every 1h"`} {
				if !strings.Contains(warnings, w) {
					t.Errorf("warnings lack %q:\n%s", w, warnings)
				}
			}
			// The push run and the run of a workflow that is gone are left
			// out; the others go to the cron that started them, oldest
			// first: 03:01 UTC is 04:01 in Paris.
			if len(res.Runs) != 3 {
				t.Fatalf("runs %+v", res.Runs)
			}
			cancelled, failed, running := res.Runs[0], res.Runs[1], res.Runs[2]
			if cancelled.ID != 900 || cancelled.JobKey != "gt:7:zoned.yaml:0 4 * * *@Europe/Paris" || cancelled.EndedAt == nil || cancelled.ExitCode != nil {
				t.Errorf("cancelled run %+v", cancelled)
			}
			if failed.ID != 901 || failed.JobKey != "gt:7:nightly.yml:0 3 * * *" || failed.ExitCode == nil || *failed.ExitCode != 1 ||
				!failed.StartedAt.Equal(day.Add(3*time.Hour+3*time.Minute)) || failed.EndedAt == nil || !failed.EndedAt.Equal(day.Add(3*time.Hour+9*time.Minute)) ||
				failed.URL != f.URL+"/acme/ops/actions/runs/901" {
				t.Errorf("failed run %+v", failed)
			}
			if running.ID != 903 || running.JobKey != "gt:7:nightly.yml:30 15 * * 1-5" || running.EndedAt != nil || running.ExitCode != nil {
				t.Errorf("running run %+v", running)
			}
			// The token went in the Authorization header, the runs were
			// asked for scheduled ones only.
			reqs := f.Requests()
			if len(reqs) == 0 || reqs[0].Path != "/api/v1/repos/acme/ops" {
				t.Fatalf("requests %+v", reqs)
			}
			sawRuns := false
			for _, r := range reqs {
				if r.Authorization != "token "+testToken {
					t.Errorf("%s: authorization %q", r.Path, r.Authorization)
				}
				if strings.HasSuffix(r.Path, "/actions/runs") {
					sawRuns = true
					if !strings.Contains(r.Query, "event=schedule") {
						t.Errorf("runs query %q", r.Query)
					}
				}
			}
			if !sawRuns {
				t.Error("no runs request")
			}
		})
	}
}

// TestWorkflowFolders checks the forge's folder order: Forgejo reads
// .forgejo/workflows first, and a forge falls back to .github/workflows
// only when its own folder does not exist.
func TestWorkflowFolders(t *testing.T) {
	f := newFake(t, true)
	f.SetWorkflows(
		giteatest.Workflow{Dir: ".forgejo/workflows", Name: "a.yml", File: "on:\n  schedule:\n    - cron: '0 1 * * *'\n"},
		giteatest.Workflow{Dir: ".github/workflows", Name: "b.yml", File: "on:\n  schedule:\n    - cron: '0 2 * * *'\n"},
	)
	c := testClient(f)
	res, err := Collect(t.Context(), session(t, c, f.BaseURL(), testToken, nil), repo(f, store.FlavourForgejo), nil)
	if err != nil || len(res.Jobs) != 1 || res.Jobs[0].Path != ".forgejo/workflows/a.yml" {
		t.Fatalf("forgejo: %+v %v", res, err)
	}
	res, err = Collect(t.Context(), session(t, c, f.BaseURL(), testToken, nil), repo(f, store.FlavourGitea), nil)
	if err != nil || len(res.Jobs) != 1 || res.Jobs[0].Path != ".github/workflows/b.yml" {
		t.Fatalf("gitea: %+v %v", res, err)
	}
}

func TestCollectUnderAPath(t *testing.T) {
	f := newFake(t, false)
	f.Prefix = "/gitea"
	res, err := Collect(t.Context(), session(t, testClient(f), f.BaseURL(), testToken, nil), repo(f, store.FlavourGitea), nil)
	if err != nil || len(res.Jobs) != 5 {
		t.Fatalf("%+v %v", res, err)
	}
}

// TestOldForge checks a forge without the runs API fails the poll with a
// message that says what is needed, and that a repository with Actions
// turned off has its jobs disabled without reading runs.
func TestOldForge(t *testing.T) {
	f := newFake(t, false)
	f.NoRunsAPI(true)
	g := repo(f, store.FlavourGitea)
	_, err := Collect(t.Context(), session(t, testClient(f), f.BaseURL(), testToken, nil), g, nil)
	if !errors.Is(err, ErrRunsUnsupported) || !strings.Contains(err.Error(), "Gitea 1.24") {
		t.Fatalf("old forge: %v", err)
	}
	if err := CheckAccess(t.Context(), session(t, testClient(f), f.BaseURL(), testToken, nil), g); !errors.Is(err, ErrRunsUnsupported) {
		t.Fatalf("test on an old forge: %v", err)
	}
	f.NoRunsAPI(false)
	f.ActionsOff(true)
	res, err := Collect(t.Context(), session(t, testClient(f), f.BaseURL(), testToken, nil), g, nil)
	if err != nil || len(res.Jobs) != 5 || !res.Jobs[0].Disabled || len(res.Runs) != 0 ||
		!strings.Contains(strings.Join(res.Warnings, ";"), "Actions are turned off") {
		t.Fatalf("actions off: %+v %v", res, err)
	}
}

func TestRunPages(t *testing.T) {
	f := newFake(t, false)
	var runs []giteatest.Run
	for i := range 3 * RunsPerPage {
		at := day.Add(-time.Duration(i) * time.Hour)
		runs = append(runs, giteatest.Run{ID: int64(5000 - i), File: "nightly.yml", Status: "completed", Conclusion: "success", CreatedAt: at, EndedAt: at.Add(time.Minute)})
	}
	f.SetRuns(runs...)
	g := repo(f, store.FlavourGitea)
	c := testClient(f)
	// The first poll reads one page; one far behind catches up.
	res, err := Collect(t.Context(), session(t, c, f.BaseURL(), testToken, nil), g, nil)
	if err != nil || len(res.Runs) != RunsPerPage {
		t.Fatalf("first poll: %d %v", len(res.Runs), err)
	}
	since := day.Add(-100 * time.Hour)
	res, err = Collect(t.Context(), session(t, c, f.BaseURL(), testToken, nil), g, &since)
	if err != nil || len(res.Runs) != 3*RunsPerPage {
		t.Fatalf("catching up: %d %v", len(res.Runs), err)
	}
}

// TestConditionalRequests checks a second poll revalidates the answers
// with their ETag, and that 304 answers give the same result.
func TestConditionalRequests(t *testing.T) {
	f := newFake(t, false)
	c := testClient(f)
	g := repo(f, store.FlavourGitea)
	cache := NewCache()
	first, err := Collect(t.Context(), session(t, c, f.BaseURL(), testToken, cache), g, nil)
	if err != nil {
		t.Fatal(err)
	}
	reqs := f.Requests()
	sess := session(t, c, f.BaseURL(), testToken, cache)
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
	f := newFake(t, false)
	c := testClient(f)
	g := repo(f, store.FlavourGitea)
	now := time.Now()
	collect := func() error {
		_, err := Collect(t.Context(), session(t, c, f.BaseURL(), testToken, nil), g, nil)
		return err
	}
	var rl *RateLimitError
	f.Fail(http.StatusTooManyRequests, "3600")
	err := collect()
	if !errors.As(err, &rl) || rl.Until.Sub(now) < 59*time.Minute {
		t.Fatalf("429 Retry-After: %v", err)
	}
	if next := NextPoll(now, 5*time.Minute, 0, err); next.Sub(now) < 59*time.Minute {
		t.Errorf("a long Retry-After holds the poll back: %v", next.Sub(now))
	}
	f.Fail(http.StatusTooManyRequests, "")
	if err := collect(); !errors.As(err, &rl) || rl.Until.Sub(now) > 2*time.Minute {
		t.Fatalf("429 without Retry-After: %v", err)
	}
	f.Fail(http.StatusTooManyRequests, "99999999")
	if err := collect(); !errors.As(err, &rl) || rl.Until.Sub(now) > MaxRateWait+time.Minute {
		t.Fatalf("429 with a huge Retry-After: %v", err)
	}
	f.Fail(http.StatusForbidden, "")
	var se *StatusError
	if err := collect(); !errors.As(err, &se) || !strings.Contains(err.Error(), "read:repository") {
		t.Fatalf("403: %v", err)
	}
}

func TestNextPollBackoff(t *testing.T) {
	now := time.Now()
	fail := errors.New("down")
	for failures, want := range map[int]time.Duration{
		0: 5 * time.Minute, 1: 10 * time.Minute, 3: 40 * time.Minute, 7: MaxBackoff, 30: MaxBackoff,
	} {
		if got := NextPoll(now, 5*time.Minute, failures, fail).Sub(now); got != want {
			t.Errorf("%d failures: %v, want %v", failures, got, want)
		}
	}
}

// TestTokenStaysWithTheForge checks a redirect to another host is not
// followed: the token only ever goes to the repository's forge.
func TestTokenStaysWithTheForge(t *testing.T) {
	var mu sync.Mutex
	var leaked []string
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		leaked = append(leaked, r.Header.Get("Authorization"))
		mu.Unlock()
	}))
	defer other.Close()
	f := newFake(t, false)
	f.Redirect(other.URL + "/api/v1/repos/acme/ops")
	err := CheckAccess(t.Context(), session(t, testClient(f), f.BaseURL(), testToken, nil), repo(f, store.FlavourGitea))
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
// forge on this machine or the local network is refused without the
// opt-in, and the error does not show the address.
func TestPrivateAddressRefused(t *testing.T) {
	f := newFake(t, false)
	for _, policy := range []netguard.Policy{{}, {AllowPrivate: true}} {
		c := NewClient(policy, f.TLSConfig())
		err := CheckAccess(t.Context(), session(t, c, f.BaseURL(), testToken, nil), repo(f, store.FlavourGitea))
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
	if (netguard.Policy{}).Check(netip.MustParseAddr("10.0.0.8")) == nil || (netguard.Policy{AllowPrivate: true}).Check(netip.MustParseAddr("10.0.0.8")) != nil {
		t.Error("the private network policy")
	}
}

func TestResponseCap(t *testing.T) {
	big := strings.Repeat("x", maxRepoBody+10)
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"default_branch":"main","html_url":"` + big + `"}`))
	}))
	defer api.Close()
	c := NewClient(netguard.Policy{AllowLoopback: true}, nil)
	c.HTTP = api.Client()
	err := CheckAccess(t.Context(), session(t, c, api.URL, testToken, nil), &store.GiteaRepo{Owner: "acme", Name: "ops"})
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
	g := &store.GiteaRepo{Owner: "acme", Name: "ops"}
	c := NewClient(netguard.Policy{AllowLoopback: true}, nil)
	err = CheckAccess(t.Context(), session(t, c, "https://"+addr, testToken, nil), g)
	if err == nil || err.Error() != "the forge cannot be reached" {
		t.Fatalf("%v", err)
	}
	f := newFake(t, false)
	err = CheckAccess(t.Context(), session(t, NewClient(netguard.Policy{AllowLoopback: true}, nil), f.BaseURL(), testToken, nil), g)
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("untrusted certificate: %v", err)
	}
}

func TestSealedTokenIsBoundToItsForge(t *testing.T) {
	sealer, _ := sshpoll.NewSealerFor(bytes.Repeat([]byte{7}, 32), SealPurpose)
	sealed, err := SealToken(sealer, "https://codeberg.org", testToken)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("secretse")) {
		t.Fatal("the token is in clear")
	}
	if tok, err := OpenToken(sealer, &store.GiteaRepo{BaseURL: "https://Codeberg.org", Token: sealed}); err != nil || tok != testToken {
		t.Fatalf("open: %q %v", tok, err)
	}
	if _, err := OpenToken(sealer, &store.GiteaRepo{BaseURL: "https://evil.example.com", Token: sealed}); err == nil ||
		!strings.Contains(err.Error(), "another forge") {
		t.Fatalf("another forge: %v", err)
	}
	other, _ := sshpoll.NewSealerFor(bytes.Repeat([]byte{8}, 32), SealPurpose)
	if _, err := OpenToken(other, &store.GiteaRepo{BaseURL: "https://codeberg.org", Token: sealed}); err == nil {
		t.Fatal("opened with another key")
	}
	// A GitLab token sealed with the same key does not open as a Gitea one.
	gl, _ := sshpoll.NewSealerFor(bytes.Repeat([]byte{7}, 32), "croncrow gitlab token")
	glSealed, _ := gl.Seal([]byte("https://codeberg.org\n" + testToken))
	if _, err := OpenToken(sealer, &store.GiteaRepo{BaseURL: "https://codeberg.org", Token: glSealed}); err == nil {
		t.Fatal("a value sealed for GitLab opened")
	}
}

func TestParseWorkflowTimezone(t *testing.T) {
	w, err := github.ParseWorkflow([]byte("name: ' X '\non:\n  schedule:\n    - cron: '0 1 * * *'\n      timezone: Europe/Berlin\n    - 3\n"))
	if err != nil || w.Name != "X" || len(w.Entries) != 2 || w.Entries[0].Timezone != "Europe/Berlin" || w.Entries[1].NotCron == "" {
		t.Fatalf("%+v %v", w, err)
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

type sinkFunc func(ctx context.Context, g *store.GiteaRepo, res *Result) error

func (f sinkFunc) Apply(ctx context.Context, g *store.GiteaRepo, res *Result) error {
	return f(ctx, g, res)
}

func TestPoller(t *testing.T) {
	f := newFake(t, false)
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sealer, _ := sshpoll.NewSealerFor(bytes.Repeat([]byte{7}, 32), SealPurpose)
	sealed, _ := SealToken(sealer, f.BaseURL(), testToken)
	g, err := st.CreateGiteaRepo(t.Context(), &store.GiteaRepo{BaseURL: f.BaseURL(), Flavour: store.FlavourGitea, Owner: "acme", Name: "ops",
		Token: sealed, TokenHint: "…tse", IntervalSeconds: 300})
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	var applied []*Result
	p := &Poller{Store: st, Sealer: sealer, Client: testClient(f), Log: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Sink: sinkFunc(func(_ context.Context, _ *store.GiteaRepo, res *Result) error {
			applied = append(applied, res)
			return nil
		})}
	if !Due(g, time.Now()) {
		t.Fatal("a new repository is not due")
	}
	p.Poll(t.Context(), g.ID)
	g, _ = st.GiteaRepoByID(t.Context(), g.ID)
	if len(applied) != 1 || g.LastError != "" || g.LastSuccessAt == nil || g.WebURL != f.URL+"/acme/ops" || g.DefaultBranch != "main" || g.Failures != 0 {
		t.Fatalf("after a poll: %+v", g)
	}
	if g.NextPollAt == nil || g.NextPollAt.Sub(*g.LastPollAt) < 299*time.Second || Due(g, time.Now()) {
		t.Errorf("next poll %v", g.NextPollAt)
	}
	if !strings.Contains(g.LastWarning, "invalid cron") {
		t.Errorf("warning %q", g.LastWarning)
	}

	// Failures back off; a rate limit is not a failure.
	f.Fail(http.StatusInternalServerError, "")
	p.Poll(t.Context(), g.ID)
	p.Poll(t.Context(), g.ID)
	g, _ = st.GiteaRepoByID(t.Context(), g.ID)
	if g.Failures != 2 || !strings.Contains(g.LastError, "500") || g.NextPollAt.Sub(*g.LastPollAt) < 19*time.Minute {
		t.Fatalf("after failures: %d %q", g.Failures, g.LastError)
	}
	f.Fail(http.StatusTooManyRequests, "600")
	p.Poll(t.Context(), g.ID)
	g, _ = st.GiteaRepoByID(t.Context(), g.ID)
	if g.Failures != 2 || !strings.Contains(g.LastError, "rate limit") || g.NextPollAt.Sub(*g.LastPollAt) < 9*time.Minute {
		t.Fatalf("after a rate limit: %d %q", g.Failures, g.LastError)
	}
	f.Fail(0, "")
	p.Poll(t.Context(), g.ID)
	g, _ = st.GiteaRepoByID(t.Context(), g.ID)
	if g.Failures != 0 || g.LastError != "" {
		t.Fatalf("after a success: %d %q", g.Failures, g.LastError)
	}
	// An old forge: the poll fails and says why.
	f.NoRunsAPI(true)
	p.Poll(t.Context(), g.ID)
	g, _ = st.GiteaRepoByID(t.Context(), g.ID)
	if !strings.Contains(g.LastError, "Forgejo 9.0") {
		t.Fatalf("old forge: %q", g.LastError)
	}
	f.NoRunsAPI(false)

	// A test needs the repository free.
	if err := p.Test(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	p.acquire(g.ID)
	if err := p.Test(t.Context(), g); !errors.Is(err, ErrBusy) {
		t.Fatalf("busy: %v", err)
	}
	p.release(g.ID)

	// The token never follows the repository to another forge, even if
	// the address changed in the database without a new token.
	moved := *g
	moved.BaseURL = "https://codeberg.org"
	f.Requests()
	if err := p.Test(t.Context(), &moved); err == nil || !strings.Contains(err.Error(), "another forge") {
		t.Fatalf("moved: %v", err)
	}
	if len(f.Requests()) != 0 {
		t.Fatal("a request was made")
	}
	if strings.Contains(logs.String(), "secretse") {
		t.Fatalf("the token is in the log:\n%s", logs.String())
	}
}

func TestRepoURL(t *testing.T) {
	if got := RepoURL("https://codeberg.org", "acme", "ops"); got != "https://codeberg.org/acme/ops" {
		t.Error(got)
	}
	if got := RepoURL("http://codeberg.org", "acme", "ops"); got != "" {
		t.Error(got)
	}
}
