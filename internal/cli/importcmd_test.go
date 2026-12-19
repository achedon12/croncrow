package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const importAnswer = `{"source":"healthchecks","team_id":1,"dry_run":%s,"items":[
 {"source_id":"a6c7","source_name":"Backups","action":"create","notes":[],"check":{"name":"Backups","period_seconds":86400,"schedule":"","timezone":"","grace_minutes":15,"tags":["db","prod"]},"id":%s},
 {"source_id":"0a5e","source_name":"Invoices","action":"exists","reason":{"code":"exists","message":"a push check of the team already has this name"},"notes":[]},
 {"source_id":"f3d9","source_name":"Calendar job","action":"skip","reason":{"code":"unsupported_schedule","message":"the schedule \"Mon..Fri 08:00\" is not a cron expression Croncrow reads"},"notes":[{"code":"paused","message":"paused at the source"}]},
 {"source_id":"9b1c","source_name":"Invoices EU","action":"create","notes":[],"check":{"name":"Invoices EU","period_seconds":null,"schedule":"0 6 * * 1-5","timezone":"Europe/Paris","grace_minutes":60,"tags":[]},"id":%s}
],"create":2,"skip":1,"exists":1,"created":%s}`

func TestImportCommands(t *testing.T) {
	const key = "hc-secret-key-0123"
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken || r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			w.WriteHeader(401)
			return
		}
		var b map[string]any
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &b)
		bodies = append(bodies, b)
		if b["dry_run"] == true {
			_, _ = fmt.Fprintf(w, importAnswer, "true", "0", "0", "0")
			return
		}
		_, _ = fmt.Fprintf(w, importAnswer, "false", "41", "42", "2")
	}))
	defer srv.Close()
	run := func(args ...string) result {
		t.Helper()
		var out, errOut bytes.Buffer
		env := &Env{Stdout: &out, Stderr: &errOut, Stdin: strings.NewReader(""), Location: time.UTC, HTTP: srv.Client(),
			ConfigPath: filepath.Join(t.TempDir(), "none.yml"),
			Getenv: func(k string) string {
				return map[string]string{"CRONCROW_URL": srv.URL, "CRONCROW_TOKEN": testToken, "HC_KEY": " " + key + "\n", "EMPTY": ""}[k]
			}}
		code := Run(context.Background(), args, env)
		if strings.Contains(out.String()+errOut.String(), key) || strings.Contains(out.String()+errOut.String(), testToken) {
			t.Fatalf("a secret is printed: %s %s", out.String(), errOut.String())
		}
		return result{code, out.String(), errOut.String()}
	}
	table := "" +
		"ACTION  ID  NAME          EXPECTED                    GRACE  TAGS     NOTES\n" +
		"create  %s  Backups       every 1d                    15m    db,prod  -\n" +
		"exists  -   Invoices      -                           -      -        a push check of the team already has this name\n" +
		"skip    -   Calendar job  -                           -      -        the schedule \"Mon..Fri 08:00\" is not a cron expression Croncrow reads; paused at the source\n" +
		"create  %s  Invoices EU   0 6 * * 1-5 (Europe/Paris)  60m    -        -\n"
	dry := strings.ReplaceAll(strings.ReplaceAll(table, "%s  ", "-   "), "%s", "-") +
		"2 to create, 1 skipped, 1 already there. Nothing created: give --apply to create them.\n"
	want(t, run("import", "healthchecks", "--api-key-env", "HC_KEY"), 0, dry)
	if b := bodies[0]; b["api_key"] != key || b["dry_run"] != true || b["base_url"] != nil || b["team_id"] != nil {
		t.Fatalf("body = %v", b)
	}

	dir := t.TempDir()
	keyFile := filepath.Join(dir, "hc.key")
	if err := os.WriteFile(keyFile, []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	applied := strings.Replace(strings.Replace(table, "%s", "41", 1), "%s", "42", 1) +
		"Created 2 push checks (1 skipped, 1 already there). Their ping URLs are on the Push checks page.\n"
	want(t, run("import", "healthchecks", "--api-key-file", keyFile, "--base-url", "https://hc.example.com", "--team", "3", "--apply"), 0, applied)
	if b := bodies[1]; b["api_key"] != key || b["dry_run"] != false || b["base_url"] != "https://hc.example.com" || b["team_id"] != float64(3) {
		t.Fatalf("body = %v", b)
	}

	export := filepath.Join(dir, "cronitor.yaml")
	if err := os.WriteFile(export, []byte("jobs:\n  a:\n    schedule: '@daily'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	want(t, run("import", "cronitor", export), 0, dry)
	if b := bodies[2]; b["content"] != "jobs:\n  a:\n    schedule: '@daily'\n" || b["dry_run"] != true {
		t.Fatalf("body = %v", b)
	}
	r := run("import", "cronitor", export, "--json")
	if r.code != 0 || !strings.Contains(r.stdout, `"source_id": "a6c7"`) {
		t.Fatalf("json: %+v", r)
	}

	for _, args := range [][]string{
		{"import"}, {"import", "nope"}, {"import", "healthchecks"}, {"import", "healthchecks", "--api-key-env", "HC_KEY", "--api-key-file", keyFile},
		{"import", "healthchecks", "--api-key-env", "EMPTY"}, {"import", "healthchecks", "--api-key-env", "HC_KEY", "--team", "-1"}, {"import", "cronitor"},
	} {
		if r := run(args...); r.code != ExitUsage {
			t.Errorf("%v: %+v", args, r)
		}
	}
	if len(bodies) != 4 {
		t.Errorf("%d requests", len(bodies))
	}
}
