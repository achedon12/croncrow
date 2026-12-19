package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sigstore/sigstore-go/pkg/testing/ca"
	"github.com/sigstore/sigstore-go/pkg/verify"

	"github.com/achedon12/croncrow/internal/protocol"
)

func TestValidVersion(t *testing.T) {
	for _, v := range []string{"0.5.0", "1.2.3", "10.20.30", "1.0.0-rc.1", "1.0.0-alpha-2.x"} {
		if !ValidVersion(v) {
			t.Errorf("%q refused", v)
		}
	}
	for _, v := range []string{"", "v1.2.3", "1.2", "1.2.3.4", "01.2.3", "1.2.3+build", "1.2.3-", "1.2.3-rc..1", "1.2.3/../x",
		"1.2.3 ", "dev", "1.2.3-rc.1/evil", strings.Repeat("1", 70) + ".0.0", "1.2.3-" + strings.Repeat("a", 70)} {
		if ValidVersion(v) {
			t.Errorf("%q accepted", v)
		}
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.5.0", "0.4.0", true},
		{"0.4.0", "0.5.0", false},
		{"0.5.0", "0.5.0", false},
		{"1.0.0", "0.99.99", true},
		{"0.10.0", "0.9.0", true},
		{"0.5.0", "0.5.0-rc.1", true},
		{"0.5.0-rc.1", "0.5.0", false},
		{"0.5.0-rc.2", "0.5.0-rc.1", true},
		{"0.5.0-rc.10", "0.5.0-rc.9", true},
		{"0.5.0-rc.1", "0.5.0-beta", true},
		{"0.5.0-rc.1.1", "0.5.0-rc.1", true},
		{"0.5.0", "dev", false},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

func TestAssetName(t *testing.T) {
	for _, c := range []struct{ goos, goarch, want string }{
		{"linux", "amd64", "croncrow-agent-linux-amd64"},
		{"linux", "arm64", "croncrow-agent-linux-arm64"},
		{"linux", "arm", "croncrow-agent-linux-armv7"},
		{"windows", "amd64", "croncrow-agent-windows-amd64.exe"},
		{"darwin", "arm64", "croncrow-agent-darwin-arm64"},
		{"darwin", "amd64", "croncrow-agent-darwin-amd64"},
		{"freebsd", "amd64", "croncrow-agent-freebsd-amd64"},
	} {
		if got, err := AssetName(c.goos, c.goarch); err != nil || got != c.want {
			t.Errorf("%s/%s = %q %v", c.goos, c.goarch, got, err)
		}
	}
	for _, p := range [][2]string{{"windows", "arm64"}, {"darwin", "386"}, {"freebsd", "arm64"}, {"linux", "386"}} {
		if _, err := AssetName(p[0], p[1]); err == nil {
			t.Errorf("%v accepted", p)
		}
	}
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func TestParseChecksums(t *testing.T) {
	asset := "croncrow-agent-linux-amd64"
	file := sum("arm") + "  croncrow-agent-linux-arm64\n" + sum("bin") + "  " + asset + "\n" + sum("deb") + " *croncrow-agent_0.5.0_amd64.deb\n"
	got, err := ParseChecksums([]byte(file), asset)
	if err != nil || hex.EncodeToString(got[:]) != sum("bin") {
		t.Fatalf("got %x %v", got, err)
	}
	if got, err := ParseChecksums([]byte(sum("bin")+" *"+asset+"\n"), asset); err != nil || hex.EncodeToString(got[:]) != sum("bin") {
		t.Errorf("binary mode: %x %v", got, err)
	}
	for name, bad := range map[string]string{
		"missing":       sum("x") + "  croncrow-agent-linux-arm64\n",
		"prefix only":   sum("x") + "  " + asset + "-old\n",
		"short digest":  "abcd  " + asset + "\n",
		"not hex":       strings.Repeat("z", 64) + "  " + asset + "\n",
		"listed twice":  sum("a") + "  " + asset + "\n" + sum("b") + "  " + asset + "\n",
		"empty":         "",
		"three columns": sum("a") + "  " + asset + " extra\n",
	} {
		if _, err := ParseChecksums([]byte(bad), asset); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// fakeVerifier records calls and answers with err.
type fakeVerifier struct {
	mu      sync.Mutex
	err     error
	digests [][32]byte
	version string
}

func (f *fakeVerifier) Verify(_ context.Context, digest [32]byte, release string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.digests = append(f.digests, digest)
	f.version = release
	return f.err
}

// release serves a fake GitHub release: the binary (a shell script that
// prints its version) and checksums.txt.
type release struct {
	srv     *httptest.Server
	binary  string
	sums    string
	version string
}

func newRelease(t *testing.T, version string) *release {
	t.Helper()
	r := &release{version: version, binary: "#!/bin/sh\necho " + version + "\n"}
	r.sums = sum(r.binary) + "  croncrow-agent-linux-amd64\n"
	r.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/v" + r.version + "/croncrow-agent-linux-amd64":
			fmt.Fprint(w, r.binary)
		case "/v" + r.version + "/checksums.txt":
			fmt.Fprint(w, r.sums)
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func newUpdater(t *testing.T, r *release, v Verifier) (*Updater, chan struct{}) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake release is a shell script")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "croncrow-agent")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho 0.4.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	restarted := make(chan struct{}, 1)
	u := &Updater{Exe: exe, StateDir: t.TempDir(), GOOS: "linux", GOARCH: "amd64", Current: "0.4.0",
		Client: r.srv.Client(), Verifier: v, BaseURL: r.srv.URL + "/", Restart: func() { restarted <- struct{}{} }}
	return u, restarted
}

func TestUpdateInstallsAndRestarts(t *testing.T) {
	r := newRelease(t, "0.5.0")
	v := &fakeVerifier{}
	u, restarted := newUpdater(t, r, v)
	if err := u.Run(context.Background(), "0.5.0"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-restarted:
	default:
		t.Fatal("no restart")
	}
	b, _ := os.ReadFile(u.Exe)
	if string(b) != r.binary {
		t.Fatalf("binary = %q", b)
	}
	if info, _ := os.Stat(u.Exe); info.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v", info.Mode())
	}
	if len(v.digests) != 1 || hex.EncodeToString(v.digests[0][:]) != sum(r.binary) || v.version != "0.5.0" {
		t.Errorf("verifier got %x %s", v.digests, v.version)
	}
	// Nothing left next to the binary but the binary.
	if ents, _ := os.ReadDir(filepath.Dir(u.Exe)); len(ents) != 1 {
		t.Errorf("left behind: %v", ents)
	}
	if st := u.Status(); st == nil || st.State != protocol.UpdateRestarting {
		t.Fatalf("status = %+v", st)
	}

	// The restarted agent finds the status and reports the update done.
	again := &Updater{Exe: u.Exe, StateDir: u.StateDir, Current: "0.5.0"}
	again.Load()
	st := again.Status()
	if st == nil || st.State != protocol.UpdateDone || st.Version != "0.5.0" {
		t.Fatalf("after restart: %+v", st)
	}
	again.Reported(st)
	if again.Status() != nil {
		t.Error("a finished update reported is kept")
	}
	if _, err := os.Stat(filepath.Join(u.StateDir, StatusFile)); !os.IsNotExist(err) {
		t.Error("status file kept")
	}
}

func TestUpdateRestartedWithAnotherVersion(t *testing.T) {
	dir := t.TempDir()
	data, _ := json.Marshal(protocol.UpdateStatus{Version: "0.5.0", State: protocol.UpdateRestarting})
	_ = os.WriteFile(filepath.Join(dir, StatusFile), data, 0o600)
	u := &Updater{Exe: filepath.Join(dir, "croncrow-agent"), StateDir: dir, Current: "0.4.0"}
	u.Load()
	if st := u.Status(); st == nil || st.State != protocol.UpdateFailed || !strings.Contains(st.Message, "0.4.0") {
		t.Fatalf("status = %+v", st)
	}
	// Reporting a status that is not finished keeps it.
	u.set("0.5.0", protocol.UpdateDownloading, "")
	u.Reported(u.Status())
	if u.Status() == nil {
		t.Error("an update still going was forgotten")
	}
}

func TestUpdateRefusals(t *testing.T) {
	r := newRelease(t, "0.5.0")
	for name, c := range map[string]struct {
		edit func(r *release, u *Updater, v *fakeVerifier)
		want string
	}{
		"bad digest": {func(r *release, _ *Updater, _ *fakeVerifier) {
			r.sums = sum("something else") + "  croncrow-agent-linux-amd64\n"
		}, "checksum mismatch"},
		"not listed": {func(r *release, _ *Updater, _ *fakeVerifier) {
			r.sums = sum(r.binary) + "  croncrow-agent-linux-arm64\n"
		}, "does not list"},
		"provenance": {func(_ *release, _ *Updater, v *fakeVerifier) {
			v.err = errors.New("certificate identity mismatch")
		}, "build provenance: certificate identity mismatch"},
		"wrong version inside": {func(r *release, _ *Updater, _ *fakeVerifier) {
			r.binary = "#!/bin/sh\necho 0.4.9\n"
			r.sums = sum(r.binary) + "  croncrow-agent-linux-amd64\n"
		}, `reports version "0.4.9"`},
		"does not run": {func(r *release, _ *Updater, _ *fakeVerifier) {
			r.binary = "\x7fELF garbage"
			r.sums = sum(r.binary) + "  croncrow-agent-linux-amd64\n"
		}, "does not run"},
		"no release": {func(_ *release, u *Updater, _ *fakeVerifier) { u.BaseURL += "missing/" }, "404"},
	} {
		t.Run(name, func(t *testing.T) {
			saved := *r
			defer func() { r.binary, r.sums = saved.binary, saved.sums }()
			v := &fakeVerifier{}
			u, restarted := newUpdater(t, r, v)
			c.edit(r, u, v)
			before, _ := os.ReadFile(u.Exe)
			err := u.Run(context.Background(), "0.5.0")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			after, _ := os.ReadFile(u.Exe)
			if string(after) != string(before) {
				t.Error("the binary was replaced")
			}
			if ents, _ := os.ReadDir(filepath.Dir(u.Exe)); len(ents) != 1 {
				t.Errorf("left behind: %v", ents)
			}
			select {
			case <-restarted:
				t.Error("restarted")
			default:
			}
		})
	}
}

func TestStartPreflight(t *testing.T) {
	r := newRelease(t, "0.5.0")
	for name, c := range map[string]struct {
		edit    func(u *Updater)
		version string
		want    string
	}{
		"invalid":        {func(*Updater) {}, "0.5.0/../../x", "invalid version"},
		"not newer":      {func(*Updater) {}, "0.4.0", "not newer"},
		"downgrade":      {func(*Updater) {}, "0.3.9", "not newer"},
		"dev build":      {func(u *Updater) { u.Current = "dev" }, "0.5.0", "development build"},
		"cluster":        {func(u *Updater) { u.Refuse = "not in cluster mode" }, "0.5.0", "not in cluster mode"},
		"no release":     {func(u *Updater) { u.GOOS = "plan9" }, "0.5.0", "no agent release"},
		"read-only dir":  {func(u *Updater) { _ = os.Chmod(filepath.Dir(u.Exe), 0o555) }, "0.5.0", "cannot write"},
		"already moving": {func(u *Updater) { u.running = true }, "0.5.0", "already in progress"},
	} {
		t.Run(name, func(t *testing.T) {
			u, _ := newUpdater(t, r, &fakeVerifier{})
			c.edit(u)
			defer func() { _ = os.Chmod(filepath.Dir(u.Exe), 0o755) }()
			if name == "read-only dir" && os.Geteuid() == 0 {
				t.Skip("root writes anywhere")
			}
			err := u.Start(c.version)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			st := u.Status()
			if ValidVersion(c.version) && name != "already moving" && (st == nil || st.State != protocol.UpdateFailed) {
				t.Errorf("status = %+v", st)
			}
		})
	}
}

func TestStartRunsInTheBackground(t *testing.T) {
	r := newRelease(t, "0.5.0")
	u, restarted := newUpdater(t, r, &fakeVerifier{})
	if err := u.Start("0.5.0"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-restarted:
	case <-time.After(20 * time.Second):
		t.Fatalf("no restart: %+v", u.Status())
	}
}

func TestLoadCleansUp(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "croncrow-agent")
	_ = os.WriteFile(exe, []byte("x"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, tempPrefix+"123"), []byte("partial"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "other"), []byte("kept"), 0o600)
	u := &Updater{Exe: exe, StateDir: t.TempDir(), Current: "0.5.0"}
	u.Load()
	ents, _ := os.ReadDir(dir)
	if len(ents) != 2 {
		t.Errorf("entries = %v", ents)
	}
	if u.Status() != nil {
		t.Error("status without a file")
	}
}

func TestManagedBy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	if ManagedBy("/usr/bin/croncrow-agent") == "" || ManagedBy("/usr/local/bin/croncrow-agent") != "" {
		t.Error("package detection")
	}
}

// statement is an in-toto statement for a digest.
func statement(digest [32]byte, predicate string) []byte {
	b, _ := json.Marshal(map[string]any{
		"_type":         "https://in-toto.io/Statement/v1",
		"subject":       []any{map[string]any{"name": "croncrow-agent-linux-amd64", "digest": map[string]string{"sha256": hex.EncodeToString(digest[:])}}},
		"predicateType": predicate,
		"predicate":     map[string]any{"buildDefinition": map[string]any{"buildType": "https://actions.github.io/buildtypes/workflow/v1"}},
	})
	return b
}

func TestVerifyEntities(t *testing.T) {
	vs, err := ca.NewVirtualSigstore()
	if err != nil {
		t.Fatal(err)
	}
	v, err := verify.NewVerifier(vs, verify.WithTransparencyLog(1), verify.WithObserverTimestamps(1))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("the binary"))
	attest := func(identity, issuer string, body []byte) verify.SignedEntity {
		e, err := vs.Attest(identity, issuer, body)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	good := attest(WorkflowIdentity+"0.5.0", Issuer, statement(digest, ProvenancePredicate))
	if err := VerifyEntities(v, []verify.SignedEntity{good}, digest, "0.5.0"); err != nil {
		t.Fatalf("good attestation refused: %v", err)
	}
	other := sha256.Sum256([]byte("another binary"))
	for name, c := range map[string]struct {
		entities []verify.SignedEntity
		digest   [32]byte
		version  string
	}{
		"none":            {nil, digest, "0.5.0"},
		"bad digest":      {[]verify.SignedEntity{good}, other, "0.5.0"},
		"another tag":     {[]verify.SignedEntity{good}, digest, "0.5.1"},
		"another repo":    {[]verify.SignedEntity{attest("https://github.com/evil/croncrow/.github/workflows/release.yml@refs/tags/v0.5.0", Issuer, statement(digest, ProvenancePredicate))}, digest, "0.5.0"},
		"another file":    {[]verify.SignedEntity{attest("https://github.com/achedon12/croncrow/.github/workflows/tests.yml@refs/tags/v0.5.0", Issuer, statement(digest, ProvenancePredicate))}, digest, "0.5.0"},
		"a branch":        {[]verify.SignedEntity{attest("https://github.com/achedon12/croncrow/.github/workflows/release.yml@refs/heads/v0.5.0", Issuer, statement(digest, ProvenancePredicate))}, digest, "0.5.0"},
		"another issuer":  {[]verify.SignedEntity{attest(WorkflowIdentity+"0.5.0", "https://accounts.example.com", statement(digest, ProvenancePredicate))}, digest, "0.5.0"},
		"not provenance":  {[]verify.SignedEntity{attest(WorkflowIdentity+"0.5.0", Issuer, statement(digest, "https://spdx.dev/Document"))}, digest, "0.5.0"},
		"another subject": {[]verify.SignedEntity{attest(WorkflowIdentity+"0.5.0", Issuer, statement(other, ProvenancePredicate))}, digest, "0.5.0"},
	} {
		if err := VerifyEntities(v, c.entities, c.digest, c.version); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// One good attestation among bad ones is enough.
	bad := attest(WorkflowIdentity+"0.5.0", Issuer, statement(other, ProvenancePredicate))
	if err := VerifyEntities(v, []verify.SignedEntity{bad, good}, digest, "0.5.0"); err != nil {
		t.Errorf("good after bad: %v", err)
	}
}

func TestVerifyBundlesRefusesGarbage(t *testing.T) {
	vs, _ := ca.NewVirtualSigstore()
	v, _ := verify.NewVerifier(vs, verify.WithTransparencyLog(1), verify.WithObserverTimestamps(1))
	if err := VerifyBundles(v, [][]byte{[]byte(`{"mediaType":"nope"}`), []byte("{")}, [32]byte{}, "0.5.0"); err == nil {
		t.Error("garbage accepted")
	}
}

func TestSigstoreFetchesTheDigest(t *testing.T) {
	digest := sha256.Sum256([]byte("bin"))
	var path string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		if r.Header.Get("Accept") != "application/vnd.github+json" || r.Header.Get("User-Agent") == "" {
			http.Error(w, "headers", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"attestations":[{"bundle":{"mediaType":"x"}},{"bundle":null,"bundle_url":"https://evil.example.com/b"}]}`)
	}))
	defer srv.Close()
	s := &Sigstore{Client: srv.Client(), API: srv.URL + "/repos/achedon12/croncrow/attestations/", CacheDir: t.TempDir()}
	_, err := s.fetch(context.Background(), digest)
	if err == nil || !strings.Contains(err.Error(), "unexpected bundle URL host") {
		t.Fatalf("err = %v", err)
	}
	if path != "/repos/achedon12/croncrow/attestations/sha256:"+hex.EncodeToString(digest[:]) {
		t.Errorf("path = %s", path)
	}
}

func TestHTTPClientRefusesPlainRedirects(t *testing.T) {
	c := NewHTTPClient()
	req, _ := http.NewRequest(http.MethodGet, "http://example.com/x", nil)
	if err := c.CheckRedirect(req, []*http.Request{{}}); err == nil {
		t.Error("http redirect followed")
	}
}
