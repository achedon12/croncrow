package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The payloads a job's output or a crafted label could carry: clear the
// screen, write the clipboard (OSC 52), rewrite the line.
const (
	clearScreen = "\x1b[2J"
	clipboard   = "\x1b]52;c;ZWNobyBwd25lZA==\x07"
	carriage    = "ok\rFAKE"
)

func TestEscape(t *testing.T) {
	for in, want := range map[string]string{
		"plain text, é":       "plain text, é",
		clearScreen:           `\x1b[2J`,
		clipboard:             `\x1b]52;c;ZWNobyBwd25lZA==\x07`,
		carriage:              `ok\x0dFAKE`,
		"a\nb\tc":             "a\nb\tc",
		"del\x7f c1\u009b8m":  `del\x7f c1\x9b8m`,
		"bad \x9b utf-8 \xff": `bad \x9b utf-8 \xff`,
	} {
		if got := escape(in, true); got != want {
			t.Errorf("escape(%q) = %q, want %q", in, got, want)
		}
	}
	if got := cell("a\nb\tc"); got != `a\x0ab\x09c` {
		t.Errorf("cell = %q", got)
	}
}

func evilServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/incidents":
			_, _ = io.WriteString(w, `{"items":[{"id":7,"status":"open","hostname":"db\u001b[2J","job_label":"b\u001b]52;c;ZWNobyBwd25lZA==\u0007","title":"ok\rFAKE",
				"opened_at":"2026-12-18T03:31:00Z"}],"total":1}`)
		case "/api/runs/9":
			_, _ = io.WriteString(w, `{"id":9,"status":"failed","ended_at":"2026-12-18T03:31:35Z","output":"\u001b[2Jline\n\u001b]52;c;ZWNobyBwd25lZA==\u0007ok\rFAKE\n"}`)
		case "/api/incidents/7/ack":
			_, _ = io.WriteString(w, `{"id":7,"status":"acknowledged","title":"t\u001b[2J"}`)
		default:
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"error":"bad \u001b[2J\u001b]52;c;ZWNobyBwd25lZA==\u0007ok\rFAKE"}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runEvil(t *testing.T, srv *httptest.Server, tty bool, args ...string) (string, string, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	env := &Env{Stdout: &out, Stderr: &errOut, Location: time.UTC, HTTP: srv.Client(), ConfigPath: filepath.Join(t.TempDir(), "none.yml"),
		Getenv: func(k string) string {
			return map[string]string{"CRONCROW_URL": srv.URL, "CRONCROW_TOKEN": testToken}[k]
		},
		IsTerminal: func(io.Writer) bool { return tty }}
	code := Run(context.Background(), args, env)
	return out.String(), errOut.String(), code
}

func noControl(t *testing.T, where, s string) {
	t.Helper()
	if strings.ContainsAny(s, "\x1b\x07\r") {
		t.Errorf("%s carries control characters: %q", where, s)
	}
}

func TestServerTextIsEscaped(t *testing.T) {
	srv := evilServer(t)
	// Tables, titles and error messages: always escaped, terminal or not.
	for _, tty := range []bool{true, false} {
		out, _, code := runEvil(t, srv, tty, "incidents")
		noControl(t, "table", out)
		if code != 0 || !strings.Contains(out, `db\x1b[2J/b\x1b]52;c;ZWNobyBwd25lZA==\x07`) || !strings.Contains(out, `ok\x0dFAKE`) {
			t.Fatalf("table = %q", out)
		}
		out, _, _ = runEvil(t, srv, tty, "ack", "7")
		noControl(t, "title", out)
		_, errOut, code := runEvil(t, srv, tty, "jobs")
		noControl(t, "error", errOut)
		if code != ExitError || !strings.Contains(errOut, `bad \x1b[2J\x1b]52;c;`) {
			t.Fatalf("error = %q", errOut)
		}
	}
	// Run output: escaped on a terminal, exact bytes into a pipe or with --raw.
	raw := "\x1b[2Jline\n\x1b]52;c;ZWNobyBwd25lZA==\x07ok\rFAKE\n"
	out, _, _ := runEvil(t, srv, true, "logs", "9")
	noControl(t, "logs on a terminal", out)
	if out != `\x1b[2Jline`+"\n"+`\x1b]52;c;ZWNobyBwd25lZA==\x07ok\x0dFAKE`+"\n" {
		t.Fatalf("logs tty = %q", out)
	}
	if out, _, _ := runEvil(t, srv, false, "logs", "9"); out != raw {
		t.Fatalf("logs piped = %q", out)
	}
	if out, _, _ := runEvil(t, srv, true, "logs", "9", "--raw"); out != raw {
		t.Fatalf("logs --raw = %q", out)
	}
}
