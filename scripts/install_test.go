package scripts

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// installEnv runs install.sh up to the download check, with fake id,
// uname and curl: curl serves the files of a directory and logs its
// arguments. Only the tools listed are on the PATH.
type installEnv struct {
	t     *testing.T
	bin   string
	files string
	log   string
	token string
}

func newInstallEnv(t *testing.T, tools ...string) *installEnv {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the installer targets Linux")
	}
	e := &installEnv{t: t, bin: t.TempDir(), files: t.TempDir(), token: "ccen_test"}
	e.log = filepath.Join(t.TempDir(), "curl.log")
	for _, tool := range append([]string{"sh", "awk", "mktemp", "rm", "grep", "cp", "cat", "head", "sed"}, tools...) {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s not available", tool)
		}
		if err := os.Symlink(p, filepath.Join(e.bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	fake := map[string]string{
		"id":    "#!/bin/sh\necho 0\n",
		"uname": "#!/bin/sh\ncase \"$1\" in -s) echo Linux ;; -m) echo x86_64 ;; esac\n",
		// curl [opts] -o DEST URL: copy the file named like the URL's last part.
		"curl": "#!/bin/sh\necho \"$*\" >> " + e.log + "\n" +
			"for a; do prev=\"$cur\"; cur=\"$a\"; [ \"$prev\" = -o ] && dest=\"$a\"; done\n" +
			"src=" + e.files + "/\"${cur##*/}\"\n[ -f \"$src\" ] || exit 22\ncat \"$src\" > \"$dest\"\n",
	}
	for name, body := range fake {
		if err := os.WriteFile(filepath.Join(e.bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func (e *installEnv) serve(name, body string) {
	if err := os.WriteFile(filepath.Join(e.files, name), []byte(body), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *installEnv) run(downloadURL string, args ...string) (string, error) {
	script := bytes.ReplaceAll(InstallSh, []byte("__CRONCROW_DOWNLOAD_URL__"), []byte(downloadURL))
	script = bytes.ReplaceAll(script, []byte("__CRONCROW_VERSION__"), []byte("1.2.3"))
	path := filepath.Join(e.t.TempDir(), "install.sh")
	if err := os.WriteFile(path, script, 0o644); err != nil {
		e.t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(e.bin, "sh"), append([]string{path, "--server", "https://croncrow.example.com"}, args...)...)
	cmd.Env = []string{"PATH=" + e.bin, "HOME=" + e.t.TempDir(), "CRONCROW_TOKEN=" + e.token}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

const asset = "croncrow-agent-linux-amd64"

func TestInstallChecksTheDownload(t *testing.T) {
	e := newInstallEnv(t, "sha256sum")
	e.serve(asset, "binary")
	e.serve("checksums.txt", sum("other")+"  croncrow-agent-linux-arm64\n"+sum("binary")+"  "+asset+"\n")
	out, _ := e.run("https://releases.example.com")
	// It goes on past the check (and stops later, at the real install).
	if !strings.Contains(out, "checksum verified") {
		t.Fatalf("output: %s", out)
	}
	log, _ := os.ReadFile(e.log)
	if !strings.Contains(string(log), "--proto =https --proto-redir =https") {
		t.Fatalf("curl not limited to https: %s", log)
	}

	e.serve("checksums.txt", sum("tampered")+"  "+asset+"\n")
	if out, err := e.run("https://releases.example.com"); err == nil || !strings.Contains(out, "checksum mismatch") {
		t.Fatalf("mismatch accepted: %v %s", err, out)
	}
	e.serve("checksums.txt", sum("binary")+"  something-else\n")
	if out, err := e.run("https://releases.example.com"); err == nil || !strings.Contains(out, "no checksum listed") {
		t.Fatalf("missing entry accepted: %v %s", err, out)
	}
	_ = os.Remove(filepath.Join(e.files, "checksums.txt"))
	if out, err := e.run("https://releases.example.com"); err == nil || !strings.Contains(out, "cannot be checked") {
		t.Fatalf("missing checksums.txt accepted: %v %s", err, out)
	}
}

func TestInstallRefusesPlainHTTP(t *testing.T) {
	e := newInstallEnv(t, "sha256sum")
	e.serve(asset, "binary")
	e.serve("checksums.txt", sum("binary")+"  "+asset+"\n")
	if out, err := e.run("http://releases.example.com"); err == nil || !strings.Contains(out, "refusing to download over plain http") {
		t.Fatalf("http download accepted: %v %s", err, out)
	}
	if out, _ := e.run("http://releases.example.com", "--insecure-http"); !strings.Contains(out, "checksum verified") {
		t.Fatalf("--insecure-http: %s", out)
	}
}

func TestInstallNeedsASHA256Tool(t *testing.T) {
	e := newInstallEnv(t) // neither sha256sum nor shasum
	e.serve(asset, "binary")
	e.serve("checksums.txt", sum("binary")+"  "+asset+"\n")
	if out, err := e.run("https://releases.example.com"); err == nil || !strings.Contains(out, "sha256sum or shasum is required") {
		t.Fatalf("installed without checking: %v %s", err, out)
	}
	if log, _ := os.ReadFile(e.log); len(log) != 0 {
		t.Fatalf("downloaded before checking for the tool: %s", log)
	}
}

func TestInstallTakesTheTokenFromTheEnvironmentOrAFile(t *testing.T) {
	e := newInstallEnv(t, "sha256sum")
	e.serve(asset, "binary")
	e.serve("checksums.txt", sum("binary")+"  "+asset+"\n")
	e.token = ""
	if out, err := e.run("https://releases.example.com"); err == nil || !strings.Contains(out, "no enrollment token") {
		t.Fatalf("ran without a token: %v %s", err, out)
	}
	file := filepath.Join(t.TempDir(), "token")
	_ = os.WriteFile(file, []byte("ccen_file\n"), 0o600)
	if out, _ := e.run("https://releases.example.com", "--token-file", file); !strings.Contains(out, "checksum verified") {
		t.Fatalf("--token-file: %s", out)
	}
}

func TestServiceUnitIsHardened(t *testing.T) {
	for _, d := range []string{
		"NoNewPrivileges=yes", "ProtectSystem=strict", "StateDirectory=croncrow",
		"ReadWritePaths=-/etc/crontab -/etc/cron.d -/var/spool/cron -/etc/crontabs",
		"ProtectHome=read-only", "PrivateTmp=yes", "RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6",
		"MemoryDenyWriteExecute=yes", "SystemCallArchitectures=native", "RestrictNamespaces=yes", "CapabilityBoundingSet=",
	} {
		if !bytes.Contains(InstallSh, []byte("\n"+d)) {
			t.Errorf("unit lacks %s", d)
		}
	}
}

// The package ships the unit install.sh writes, with the binary in /usr/bin.
func TestPackageUnitMatchesTheInstaller(t *testing.T) {
	pkg, err := os.ReadFile(filepath.Join("..", "packaging", "croncrow-agent.service"))
	if err != nil {
		t.Fatal(err)
	}
	_, unit, ok := bytes.Cut(InstallSh, []byte("<<'UNIT'\n"))
	if ok {
		unit, _, ok = bytes.Cut(unit, []byte("\nUNIT\n"))
	}
	if !ok {
		t.Fatal("no unit in install.sh")
	}
	want := strings.Replace(string(unit)+"\n",
		"\nExecStart=/usr/local/bin/croncrow-agent ", "\nExecStart=/usr/bin/croncrow-agent ", 1)
	if string(pkg) != want {
		t.Fatalf("packaging/croncrow-agent.service differs from the unit in install.sh:\n%s", pkg)
	}
}

// Self-update opens the binary's folder to the service only through a
// drop-in written when agent.yml asks for it: the unit itself is the same.
func TestSelfUpdateDropIn(t *testing.T) {
	for _, want := range []string{
		"--self-update) SELF_UPDATE=1",
		`[ -n "$SELF_UPDATE" ] && set -- "$@" --self-update`,
		`if grep -Eq '^self_update:[[:space:]]*true[[:space:]]*$' "$CONFIG_PATH"`,
		"'ReadWritePaths=/usr/local/bin' > \"$DROPIN_DIR/self-update.conf\"",
		`rm -f "$DROPIN_DIR/self-update.conf"`,
	} {
		if !bytes.Contains(InstallSh, []byte(want)) {
			t.Errorf("install.sh lacks %s", want)
		}
	}
	_, unit, _ := bytes.Cut(InstallSh, []byte("<<'UNIT'\n"))
	unit, _, _ = bytes.Cut(unit, []byte("\nUNIT\n"))
	if bytes.Contains(unit, []byte("/usr/local/bin\n")) || bytes.Contains(unit, []byte("ReadWritePaths=/usr/local/bin")) {
		t.Error("the unit itself opens /usr/local/bin")
	}
}
