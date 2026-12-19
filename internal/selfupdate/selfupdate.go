// Package selfupdate updates croncrow-agent in place, when an admin asks
// for it and the agent's configuration allows it (self_update: true).
//
// The server only names a version. The agent builds every URL itself, from
// this repository's GitHub releases; downloads the binary for its own
// platform and the release's checksums.txt; checks the binary's SHA-256
// against checksums.txt and the release's signed build provenance (a
// Sigstore bundle made by the release workflow, see verify.go); runs the
// new binary once to see that it starts and is the version asked for; then
// puts it in place of its own binary in one rename and restarts.
package selfupdate

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/version"
)

// Where releases come from: never from the server.
const (
	// Repository is the GitHub repository the releases are published in.
	Repository = "achedon12/croncrow"
	// ReleaseBase is the download URL of a release's files, before
	// "v<version>/<file>".
	ReleaseBase = "https://github.com/" + Repository + "/releases/download/"
)

// Limits.
const (
	maxBinaryBytes    = 200 << 20
	maxChecksumsBytes = 64 << 10
	// updateTimeout bounds a whole update, download included.
	updateTimeout = 15 * time.Minute
	// versionCheckTimeout bounds the trial run of the new binary.
	versionCheckTimeout = 30 * time.Second
	maxMessage          = 300
)

// StatusFile, in the agent's state directory, keeps the update's progress
// across the restart.
const StatusFile = "self-update.json"

// semverPattern is a semantic version without a leading v or build
// metadata: 1.2.3 or 1.2.3-rc.1.
var semverPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)

// ValidVersion reports whether v is a version the agent can be updated
// to: a semantic version (1.2.3, 1.2.3-rc.1), at most 64 characters.
func ValidVersion(v string) bool {
	return len(v) <= 64 && semverPattern.MatchString(v)
}

// Newer reports whether version a comes after b (semantic versioning
// precedence: a pre-release comes before its release). False when either
// is not a valid version.
func Newer(a, b string) bool {
	if !ValidVersion(a) || !ValidVersion(b) {
		return false
	}
	ac, apre, _ := strings.Cut(a, "-")
	bc, bpre, _ := strings.Cut(b, "-")
	as, bs := strings.Split(ac, "."), strings.Split(bc, ".")
	for i := range 3 {
		x, _ := strconv.Atoi(as[i])
		y, _ := strconv.Atoi(bs[i])
		if x != y {
			return x > y
		}
	}
	switch {
	case apre == bpre:
		return false
	case apre == "":
		return true
	case bpre == "":
		return false
	}
	ap, bp := strings.Split(apre, "."), strings.Split(bpre, ".")
	for i := 0; i < len(ap) && i < len(bp); i++ {
		if ap[i] == bp[i] {
			continue
		}
		x, errx := strconv.Atoi(ap[i])
		y, erry := strconv.Atoi(bp[i])
		switch {
		case errx == nil && erry == nil:
			return x > y
		case errx == nil:
			return false // numeric identifiers come first
		case erry == nil:
			return true
		}
		return ap[i] > bp[i]
	}
	return len(ap) > len(bp)
}

// AssetName is the release file of the agent for a platform, as
// release.yml names it.
func AssetName(goos, goarch string) (string, error) {
	switch {
	case goos == "linux" && (goarch == "amd64" || goarch == "arm64"):
		return "croncrow-agent-linux-" + goarch, nil
	case goos == "linux" && goarch == "arm":
		return "croncrow-agent-linux-armv7", nil
	case goos == "windows" && goarch == "amd64":
		return "croncrow-agent-windows-amd64.exe", nil
	case goos == "darwin" && (goarch == "amd64" || goarch == "arm64"):
		return "croncrow-agent-darwin-" + goarch, nil
	case goos == "freebsd" && goarch == "amd64":
		return "croncrow-agent-freebsd-amd64", nil
	}
	return "", fmt.Errorf("no agent release for %s/%s", goos, goarch)
}

// ParseChecksums returns the SHA-256 checksums.txt lists for asset (the
// output of sha256sum: "<hex digest>  <file>", or " *<file>"). An entry
// listed twice with different digests is refused.
func ParseChecksums(data []byte, asset string) ([32]byte, error) {
	var digest [32]byte
	found := false
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != asset {
			continue
		}
		b, err := hex.DecodeString(fields[0])
		if err != nil || len(b) != 32 {
			return digest, fmt.Errorf("invalid checksum entry for %s", asset)
		}
		if found && !bytes.Equal(b, digest[:]) {
			return digest, fmt.Errorf("checksums.txt lists %s twice", asset)
		}
		copy(digest[:], b)
		found = true
	}
	if err := sc.Err(); err != nil {
		return digest, err
	}
	if !found {
		return digest, fmt.Errorf("checksums.txt does not list %s", asset)
	}
	return digest, nil
}

// Verifier checks that a binary of the given digest is the one the
// release workflow built for the given version.
type Verifier interface {
	Verify(ctx context.Context, digest [32]byte, version string) error
}

// NewHTTPClient returns the client used for downloads: https only, also
// for redirects (GitHub sends release files from another host), with time
// limits, through the proxy of the environment if any.
func NewHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSHandshakeTimeout = 15 * time.Second
	tr.ResponseHeaderTimeout = 30 * time.Second
	return &http.Client{
		Transport: tr,
		Timeout:   10 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "https" {
				return errors.New("refusing a redirect to " + req.URL.Scheme)
			}
			return nil
		},
	}
}

// get fetches url into w, at most max bytes.
func get(ctx context.Context, client *http.Client, url string, w io.Writer, max int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "croncrow-agent/"+version.Version)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, max+1))
	if err != nil {
		return err
	}
	if n > max {
		return fmt.Errorf("%s: larger than %d bytes", url, max)
	}
	return nil
}

// Updater carries out self-updates.
type Updater struct {
	// Exe is the agent's own binary, links resolved.
	Exe string
	// StateDir is the agent's state directory.
	StateDir string
	// GOOS and GOARCH select the release file.
	GOOS, GOARCH string
	// Current is the running version.
	Current string
	Client  *http.Client
	// Verifier checks the build provenance.
	Verifier Verifier
	// BaseURL replaces ReleaseBase in tests.
	BaseURL string
	// Refuse, when set, is why updates cannot be done here (cluster mode,
	// a binary installed from a package): every request fails with it.
	Refuse string
	// Restart is called once the new binary is in place.
	Restart func()
	Log     *slog.Logger

	mu      sync.Mutex
	status  *protocol.UpdateStatus
	running bool
}

// Load reads the status kept across a restart and cleans up what an
// update left behind. A restart that came back with the version asked for
// is the end of an update: done; with another version, it failed.
func (u *Updater) Load() {
	cleanup(u.Exe)
	data, err := os.ReadFile(filepath.Join(u.StateDir, StatusFile))
	if err != nil {
		return
	}
	var st protocol.UpdateStatus
	if json.Unmarshal(data, &st) != nil || !ValidVersion(st.Version) {
		_ = os.Remove(filepath.Join(u.StateDir, StatusFile))
		return
	}
	switch st.State {
	case protocol.UpdateDone, protocol.UpdateFailed:
	case protocol.UpdateRestarting:
		if u.Current == st.Version {
			st.State, st.Message = protocol.UpdateDone, "updated to "+st.Version
		} else {
			st.State, st.Message = protocol.UpdateFailed, "restarted with version "+u.Current+" instead of "+st.Version
		}
	default:
		st.State, st.Message = protocol.UpdateFailed, "the agent stopped during the update"
	}
	u.mu.Lock()
	u.status = &st
	u.mu.Unlock()
	u.save(st)
}

// Status returns the progress to report, nil when there is none.
func (u *Updater) Status() *protocol.UpdateStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.status == nil {
		return nil
	}
	st := *u.status
	return &st
}

// Reported is called once the server has received st: a finished update
// is then forgotten.
func (u *Updater) Reported(st *protocol.UpdateStatus) {
	if st == nil || (st.State != protocol.UpdateDone && st.State != protocol.UpdateFailed) {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.status != nil && *u.status == *st {
		u.status = nil
		_ = os.Remove(filepath.Join(u.StateDir, StatusFile))
	}
}

func (u *Updater) save(st protocol.UpdateStatus) {
	data, err := json.Marshal(st)
	if err != nil {
		return
	}
	path := filepath.Join(u.StateDir, StatusFile)
	if err := os.WriteFile(path+".tmp", data, 0o600); err == nil {
		_ = os.Rename(path+".tmp", path)
	}
}

func (u *Updater) set(target, state, msg string) {
	if len(msg) > maxMessage {
		msg = msg[:maxMessage]
	}
	st := protocol.UpdateStatus{Version: target, State: state, Message: msg}
	u.mu.Lock()
	u.status = &st
	u.mu.Unlock()
	u.save(st)
	if u.Log != nil {
		u.Log.Info("self-update", "version", target, "state", state, "message", msg)
	}
}

// Start begins an update to target in the background. It returns an
// error, and records the update as failed, when it cannot be done: an
// invalid version, not newer than the running one, an update already
// going on, or an agent that cannot replace its own binary.
func (u *Updater) Start(target string) error {
	u.mu.Lock()
	if u.running {
		u.mu.Unlock()
		return errors.New("an update is already in progress")
	}
	u.running = true
	u.mu.Unlock()
	err := u.preflight(target)
	if err != nil {
		u.done()
		if ValidVersion(target) {
			u.set(target, protocol.UpdateFailed, err.Error())
		}
		return err
	}
	u.set(target, protocol.UpdateDownloading, "")
	go func() {
		defer u.done()
		ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
		defer cancel()
		if err := u.Run(ctx, target); err != nil {
			u.set(target, protocol.UpdateFailed, err.Error())
		}
	}()
	return nil
}

func (u *Updater) done() {
	u.mu.Lock()
	u.running = false
	u.mu.Unlock()
}

func (u *Updater) preflight(target string) error {
	if !ValidVersion(target) {
		return errors.New("invalid version")
	}
	if u.Refuse != "" {
		return errors.New(u.Refuse)
	}
	if !ValidVersion(u.Current) {
		return fmt.Errorf("this agent is a development build (%s): update it by hand", u.Current)
	}
	if !Newer(target, u.Current) {
		return fmt.Errorf("version %s is not newer than the running %s", target, u.Current)
	}
	if _, err := AssetName(u.GOOS, u.GOARCH); err != nil {
		return err
	}
	return writable(filepath.Dir(u.Exe))
}

// writable checks that a file can be created next to the binary.
func writable(dir string) error {
	f, err := os.CreateTemp(dir, tempPrefix+"check-*")
	if err != nil {
		return fmt.Errorf("the agent cannot write in %s, where its binary is: %v", dir, errors.Unwrap(err))
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}

// tempPrefix starts the names of the files an update writes next to the
// binary.
const tempPrefix = ".croncrow-agent-update-"

// Run downloads, checks and installs target, then restarts. Progress goes
// to the status.
func (u *Updater) Run(ctx context.Context, target string) error {
	asset, err := AssetName(u.GOOS, u.GOARCH)
	if err != nil {
		return err
	}
	base := u.BaseURL
	if base == "" {
		base = ReleaseBase
	}
	base += "v" + target + "/"
	client := u.Client
	if client == nil {
		client = NewHTTPClient()
	}

	u.set(target, protocol.UpdateDownloading, "")
	var sums bytes.Buffer
	if err := get(ctx, client, base+"checksums.txt", &sums, maxChecksumsBytes); err != nil {
		return fmt.Errorf("download: %w", err)
	}
	want, err := ParseChecksums(sums.Bytes(), asset)
	if err != nil {
		return err
	}
	ext := ""
	if u.GOOS == "windows" {
		ext = ".exe"
	}
	tmp, err := os.CreateTemp(filepath.Dir(u.Exe), tempPrefix+"*"+ext)
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	installed := false
	defer func() {
		if !installed {
			tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	h := sha256.New()
	if err := get(ctx, client, base+asset, io.MultiWriter(tmp, h), maxBinaryBytes); err != nil {
		return fmt.Errorf("download: %w", err)
	}

	u.set(target, protocol.UpdateVerifying, "")
	var got [32]byte
	copy(got[:], h.Sum(nil))
	if got != want {
		return fmt.Errorf("checksum mismatch for %s: checksums.txt lists %x, the download is %x", asset, want, got)
	}
	if u.Verifier == nil {
		return errors.New("no provenance verifier")
	}
	if err := u.Verifier.Verify(ctx, got, target); err != nil {
		return fmt.Errorf("build provenance: %w", err)
	}

	u.set(target, protocol.UpdateInstalling, "")
	if err := tmp.Chmod(0o755); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := checkVersion(ctx, tmpName, target); err != nil {
		return err
	}
	if err := replace(tmpName, u.Exe); err != nil {
		return fmt.Errorf("cannot replace %s: %w", u.Exe, err)
	}
	installed = true
	u.set(target, protocol.UpdateRestarting, "")
	if u.Restart != nil {
		u.Restart()
	}
	return nil
}

// checkVersion runs the new binary with "version": it must start and
// print the version asked for.
func checkVersion(ctx context.Context, path, target string) error {
	ctx, cancel := context.WithTimeout(ctx, versionCheckTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version")
	cmd.Env = []string{}
	out := &bytes.Buffer{}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the new binary does not run: %v", err)
	}
	if got := strings.TrimSpace(out.String()); got != target {
		if len(got) > 64 {
			got = got[:64]
		}
		return fmt.Errorf("the new binary reports version %q, not %s", got, target)
	}
	return nil
}
