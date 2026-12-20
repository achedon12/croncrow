package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/store"
)

// tracker is a fake issue tracker: it records the requests it gets and
// answers with answer (a JSON body and a status).
type tracker struct {
	*httptest.Server
	mu     sync.Mutex
	reqs   []trackerReq
	answer func(r *http.Request, body map[string]any) (int, any)
}

type trackerReq struct {
	method, path, auth, token string
	query                     string
	body                      map[string]any
}

func (tr *tracker) calls() []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	var out []string
	for _, r := range tr.reqs {
		out = append(out, r.method+" "+r.path)
	}
	return out
}

func (tr *tracker) req(i int) trackerReq {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.reqs[i]
}

func newTracker(t *testing.T, answer func(r *http.Request, body map[string]any) (int, any)) *tracker {
	t.Helper()
	tr := &tracker{answer: answer}
	tr.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		tr.mu.Lock()
		tr.reqs = append(tr.reqs, trackerReq{method: r.Method, path: r.URL.EscapedPath(), auth: r.Header.Get("Authorization"),
			token: r.Header.Get("PRIVATE-TOKEN"), query: r.URL.RawQuery, body: body})
		tr.mu.Unlock()
		status, out := tr.answer(r, body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if out != nil {
			_ = json.NewEncoder(w).Encode(out)
		}
	}))
	t.Cleanup(tr.Close)
	return tr
}

// ticketEnv is a store with a job, its incident and a ticket channel,
// and a sender that reaches the fake tracker.
type ticketEnv struct {
	st   *store.Store
	s    *Sender
	ch   *store.Channel
	inc  *store.Incident
	logs *bytes.Buffer
}

func newTicketEnv(t *testing.T, tr *tracker, typ string, cfg map[string]string) *ticketEnv {
	t.Helper()
	ctx := context.Background()
	st, err := store.OpenPath(filepath.Join(t.TempDir(), "tickets.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, q := range []string{
		`INSERT INTO hosts (id, hostname, api_key_hash, created_at) VALUES (5, 'db-1', 'kh', 0)`,
		`INSERT INTO jobs (id, host_id, key, type, schedule, command, first_seen_at) VALUES (1, 5, 'a', 'cron', '30 3 * * *', 'PGPASSWORD=hunter2 /usr/local/bin/vacuum.sh', 0)`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	j, err := st.JobByID(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	inc, _, err := st.RecordIncidentProblem(ctx, j, store.EventFailure, nil, "vacuum on db-1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cfg["url"] = tr.URL
	ch := &store.Channel{Name: "tickets", Type: typ, Config: cfg, Events: []string{store.AlertFailure}, Enabled: true}
	if err := Validate(ch); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveChannel(ctx, ch); err != nil {
		t.Fatal(err)
	}
	tlsCfg := tr.Client().Transport.(*http.Transport).TLSClientConfig
	var logs bytes.Buffer
	s := &Sender{Store: st, Log: slog.New(slog.NewTextHandler(&logs, nil)),
		TicketHTTP: netguard.Client(netguard.Policy{AllowLoopback: true}, 5*time.Second, tlsCfg)}
	return &ticketEnv{st: st, s: s, ch: ch, inc: inc, logs: &logs}
}

func (e *ticketEnv) failure(title string) Message {
	code := 3
	return Message{Type: store.AlertFailure, Title: title, Hostname: "db-1", Job: "vacuum `x` @ops", Schedule: "30 3 * * *",
		Text: title + " with exit code 3.\nHost: db-1\nIncident: https://cron.example.com/incidents/1\nAcknowledge: https://cron.example.com/ack/SECRETACK\nSnooze 4 h: https://cron.example.com/ack/SECRETACK4H",
		Time: time.Date(2026, 12, 19, 3, 30, 0, 0, time.UTC), IncidentID: e.inc.ID, IncidentURL: "https://cron.example.com/incidents/1",
		URL: "https://cron.example.com/jobs/1", ExitCode: &code, Status: "failed"}
}

func (e *ticketEnv) resolve() Message {
	return Message{Type: store.AlertRecovered, Title: "Resolved", Time: time.Now(), IncidentID: e.inc.ID, Resolve: true,
		IncidentURL: "https://cron.example.com/incidents/1"}
}

func (e *ticketEnv) send(t *testing.T, m Message) error {
	t.Helper()
	return e.s.Send(context.Background(), e.ch, m)
}

func (e *ticketEnv) ticket(t *testing.T) *store.IncidentTicket {
	t.Helper()
	tk, err := e.st.IncidentTicket(context.Background(), e.inc.ID, e.ch.ID)
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

// TestGitHubTicketFlow checks the GitHub REST calls of an incident: one
// issue (labels, Markdown body with the values in code, no
// acknowledgement link), a comment for a later failure, none within the
// gap, then a comment and the close on resolution.
func TestGitHubTicketFlow(t *testing.T) {
	tr := newTracker(t, func(r *http.Request, _ map[string]any) (int, any) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/issues") {
			return 201, map[string]any{"number": 42, "html_url": "https://github.com/acme/ops/issues/42"}
		}
		return 200, map[string]any{}
	})
	e := newTicketEnv(t, tr, TypeGitHubIssues, map[string]string{KeyRepository: "acme/ops", "token": "github_pat_0123456789abcdefghij", KeyLabels: "croncrow, ops"})
	if err := e.send(t, e.failure("vacuum failed on db-1")); err != nil {
		t.Fatal(err)
	}
	if err := e.send(t, e.failure("vacuum failed again on db-1")); err != nil {
		t.Fatal(err)
	}
	// Within the gap: left out.
	if err := e.send(t, e.failure("vacuum failed a third time")); err != nil {
		t.Fatal(err)
	}
	if err := e.send(t, e.resolve()); err != nil {
		t.Fatal(err)
	}
	want := []string{"POST /repos/acme/ops/issues", "POST /repos/acme/ops/issues/42/comments", "POST /repos/acme/ops/issues/42/comments", "PATCH /repos/acme/ops/issues/42"}
	if got := tr.calls(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %q", got)
	}
	create := tr.req(0)
	if create.auth != "Bearer github_pat_0123456789abcdefghij" {
		t.Fatalf("auth = %q", create.auth)
	}
	body, _ := create.body["body"].(string)
	if create.body["title"] != "[Croncrow] vacuum failed on db-1" || !strings.Contains(body, "Croncrow incident key: croncrow-incident-1") ||
		!strings.Contains(body, "- **Job:** `` vacuum `x` @ops ``") || !strings.Contains(body, "https://cron.example.com/incidents/1") ||
		strings.Contains(body, "SECRETACK") || strings.Contains(body, "hunter2") {
		t.Fatalf("create = %+v", create.body)
	}
	if labels, _ := create.body["labels"].([]any); len(labels) != 2 || labels[0] != "croncrow" || labels[1] != "ops" {
		t.Fatalf("labels = %v", create.body["labels"])
	}
	if c := tr.req(3).body; c["state"] != "closed" || c["state_reason"] != "completed" {
		t.Fatalf("close = %+v", c)
	}
	tk := e.ticket(t)
	if tk.State != store.TicketClosed || tk.Key != "acme/ops#42" || tk.URL != "https://github.com/acme/ops/issues/42" || tk.Comments != 1 || !tk.Resolved {
		t.Fatalf("ticket = %+v", tk)
	}
	// A late message never opens a second issue.
	if err := e.send(t, e.failure("late")); err != nil || len(tr.calls()) != 4 {
		t.Fatalf("late: %v %q", err, tr.calls())
	}
}

// TestGitLabTicketFlow checks the GitLab REST v4 calls: the project path
// escaped, PRIVATE-TOKEN, labels as a list, comment-only resolution.
func TestGitLabTicketFlow(t *testing.T) {
	tr := newTracker(t, func(r *http.Request, _ map[string]any) (int, any) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/issues") {
			return 201, map[string]any{"iid": 7, "web_url": "https://gitlab.example.com/acme/ops/-/issues/7"}
		}
		return 201, map[string]any{}
	})
	e := newTicketEnv(t, tr, TypeGitLabIssues, map[string]string{KeyProject: "acme/ops", "token": "glpat-0123456789abcdefghij", KeyLabels: "croncrow,incident",
		KeyOnResolve: OnResolveComment})
	if err := e.send(t, e.failure("vacuum failed on db-1")); err != nil {
		t.Fatal(err)
	}
	if err := e.send(t, e.resolve()); err != nil {
		t.Fatal(err)
	}
	want := []string{"POST /api/v4/projects/acme%2Fops/issues", "POST /api/v4/projects/acme%2Fops/issues/7/notes"}
	if got := tr.calls(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %q", got)
	}
	create := tr.req(0)
	if create.token != "glpat-0123456789abcdefghij" || create.auth != "" || create.body["labels"] != "croncrow,incident" ||
		!strings.Contains(create.body["description"].(string), "croncrow-incident-1") {
		t.Fatalf("create = %+v", create)
	}
	if note := tr.req(1).body["body"].(string); !strings.Contains(note, "resolved") || strings.Contains(note, "closes") {
		t.Fatalf("note = %q", note)
	}
	if tk := e.ticket(t); tk.Key != "acme/ops#7" || tk.State != store.TicketClosed {
		t.Fatalf("ticket = %+v", tk)
	}
}

func jiraAnswer(r *http.Request, _ map[string]any) (int, any) {
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/issue"):
		return 201, map[string]any{"id": "10001", "key": "OPS-12"}
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/transitions"):
		return 200, map[string]any{"transitions": []map[string]any{
			{"id": "11", "name": "In Progress", "to": map[string]any{"statusCategory": map[string]any{"key": "indeterminate"}}},
			{"id": "31", "name": "Done", "to": map[string]any{"statusCategory": map[string]any{"key": "done"}}},
			{"id": "41", "name": "Won't fix", "to": map[string]any{"statusCategory": map[string]any{"key": "done"}}},
		}}
	}
	return 204, nil
}

// TestJiraCloudTicket checks Jira Cloud: basic authentication with the
// account's email, REST v3 with an ADF description, the priority of the
// kind, the first transition to a done status.
func TestJiraCloudTicket(t *testing.T) {
	tr := newTracker(t, jiraAnswer)
	e := newTicketEnv(t, tr, TypeJira, map[string]string{KeyProject: "OPS", "token": "ATATT3xFfGF0-token", KeyEmail: "bot@example.com",
		KeyIssueType: "Bug", KeyPriority: "failure=High, missed=Medium", KeyLabels: "croncrow"})
	if err := e.send(t, e.failure("vacuum failed on db-1")); err != nil {
		t.Fatal(err)
	}
	if err := e.send(t, e.resolve()); err != nil {
		t.Fatal(err)
	}
	want := []string{"POST /rest/api/3/issue", "POST /rest/api/3/issue/OPS-12/comment", "GET /rest/api/3/issue/OPS-12/transitions", "POST /rest/api/3/issue/OPS-12/transitions"}
	if got := tr.calls(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %q", got)
	}
	create := tr.req(0)
	if !strings.HasPrefix(create.auth, "Basic ") {
		t.Fatalf("auth = %q", create.auth)
	}
	fields := create.body["fields"].(map[string]any)
	desc, _ := json.Marshal(fields["description"])
	if fields["summary"] != "[Croncrow] vacuum failed on db-1" || fields["issuetype"].(map[string]any)["name"] != "Bug" ||
		fields["priority"].(map[string]any)["name"] != "High" || fields["project"].(map[string]any)["key"] != "OPS" ||
		!strings.Contains(string(desc), `"type":"doc"`) || !strings.Contains(string(desc), `"codeBlock"`) || !strings.Contains(string(desc), "croncrow-incident-1") ||
		strings.Contains(string(desc), "SECRETACK") {
		t.Fatalf("fields = %+v", fields)
	}
	if tr.req(3).body["transition"].(map[string]any)["id"] != "31" {
		t.Fatalf("transition = %+v", tr.req(3).body)
	}
	if tk := e.ticket(t); tk.Key != "OPS-12" || tk.URL != tr.URL+"/browse/OPS-12" {
		t.Fatalf("ticket = %+v", tk)
	}
}

// TestJiraServerTicket checks Jira Server and Data Center: a bearer
// personal access token, REST v2 with wiki markup (escaped), the
// transition chosen by name.
func TestJiraServerTicket(t *testing.T) {
	tr := newTracker(t, jiraAnswer)
	e := newTicketEnv(t, tr, TypeJira, map[string]string{KeyProject: "OPS", "token": "NjE0OTk2pat", KeyDeployment: JiraServer, KeyTransition: "won't FIX", KeyPriority: "Low"})
	if err := e.send(t, e.failure("vacuum [failed] on db-1")); err != nil {
		t.Fatal(err)
	}
	if err := e.send(t, e.resolve()); err != nil {
		t.Fatal(err)
	}
	create := tr.req(0)
	if create.path != "/rest/api/2/issue" || create.auth != "Bearer NjE0OTk2pat" {
		t.Fatalf("create = %+v", create)
	}
	fields := create.body["fields"].(map[string]any)
	desc, _ := fields["description"].(string)
	if !strings.Contains(desc, "{noformat}") || !strings.Contains(desc, "* *Job:* vacuum `x` \\@ops") || fields["priority"].(map[string]any)["name"] != "Low" {
		t.Fatalf("description = %q, fields = %+v", desc, fields)
	}
	if c, _ := tr.req(1).body["body"].(string); c == "" {
		t.Fatalf("comment = %+v", tr.req(1).body)
	}
	if tr.req(3).body["transition"].(map[string]any)["id"] != "41" {
		t.Fatalf("transition = %+v", tr.req(3).body)
	}
}

// TestTicketOnce checks concurrent deliveries of an incident's opening
// create one issue.
func TestTicketOnce(t *testing.T) {
	tr := newTracker(t, func(r *http.Request, _ map[string]any) (int, any) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/issues") {
			time.Sleep(100 * time.Millisecond)
			return 201, map[string]any{"number": 1, "html_url": "https://github.com/acme/ops/issues/1"}
		}
		return 201, map[string]any{}
	})
	e := newTicketEnv(t, tr, TypeGitHubIssues, map[string]string{KeyRepository: "acme/ops", "token": "github_pat_0123456789abcdefghij"})
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = e.send(t, e.failure("vacuum failed"))
		}()
	}
	wg.Wait()
	n := 0
	for _, c := range tr.calls() {
		if c == "POST /repos/acme/ops/issues" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("calls = %q", tr.calls())
	}
}

// TestTicketRetry checks a refused creation is tried again by the next
// event, and one whose answer was lost is looked up first: found, it is
// adopted, never created twice.
func TestTicketRetry(t *testing.T) {
	status, found := 422, false
	tr := newTracker(t, func(r *http.Request, _ map[string]any) (int, any) {
		switch {
		case r.URL.Path == "/search/issues":
			if !found {
				return 200, map[string]any{"items": []any{}}
			}
			return 200, map[string]any{"items": []map[string]any{
				{"number": 8, "html_url": "https://github.com/acme/ops/issues/8", "body": "Croncrow incident key: croncrow-incident-12"},
				{"number": 9, "html_url": "https://github.com/acme/ops/issues/9", "body": "x\nCroncrow incident key: croncrow-incident-1"},
			}}
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/issues"):
			return status, map[string]any{"number": 5, "html_url": "https://github.com/acme/ops/issues/5"}
		}
		return 201, map[string]any{}
	})
	e := newTicketEnv(t, tr, TypeGitHubIssues, map[string]string{KeyRepository: "acme/ops", "token": "github_pat_0123456789abcdefghij"})
	err := e.send(t, e.failure("vacuum failed"))
	var de *DeliveryError
	if !errors.As(err, &de) || !strings.Contains(de.Public, "HTTP 422") || e.ticket(t).State != store.TicketFailed {
		t.Fatalf("err = %v, ticket = %+v", err, e.ticket(t))
	}
	// 502: the issue may exist.
	status = 502
	if err := e.send(t, e.failure("vacuum failed")); err == nil || e.ticket(t).State != store.TicketUnknown {
		t.Fatalf("err = %v, ticket = %+v", err, e.ticket(t))
	}
	// Looked up, found (#9: #8 is incident 12's), adopted.
	found = true
	if err := e.send(t, e.failure("vacuum failed")); err != nil {
		t.Fatal(err)
	}
	want := []string{"POST /repos/acme/ops/issues", "POST /repos/acme/ops/issues", "GET /search/issues"}
	if got := tr.calls(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %q", got)
	}
	if tk := e.ticket(t); tk.State != store.TicketOpen || tk.Key != "acme/ops#9" {
		t.Fatalf("ticket = %+v", tk)
	}
	if q := tr.req(2).query; !strings.Contains(q, "repo%3Aacme%2Fops") || !strings.Contains(q, "croncrow-incident-1") {
		t.Fatalf("search = %s", q)
	}
}

// TestTicketRestart checks a creation left pending by a stopped server is
// taken over once stale, and looked up first.
func TestTicketRestart(t *testing.T) {
	tr := newTracker(t, func(r *http.Request, _ map[string]any) (int, any) {
		if r.URL.Path == "/search/issues" {
			return 200, map[string]any{"items": []any{}}
		}
		return 201, map[string]any{"number": 3, "html_url": "https://github.com/acme/ops/issues/3"}
	})
	e := newTicketEnv(t, tr, TypeGitHubIssues, map[string]string{KeyRepository: "acme/ops", "token": "github_pat_0123456789abcdefghij"})
	ctx := context.Background()
	target := ticketTarget(e.ch.Type, e.ch.Config)
	if _, claimed, err := e.st.ClaimTicket(ctx, e.inc.ID, e.ch.ID, e.ch.Type, target, time.Now().Add(-time.Minute), ticketStale); err != nil || !claimed {
		t.Fatal(claimed, err)
	}
	// Still in flight: left alone.
	if err := e.send(t, e.failure("vacuum failed")); err != nil || len(tr.calls()) != 0 {
		t.Fatalf("%v %q", err, tr.calls())
	}
	if _, err := e.st.DB.Exec(`UPDATE incident_tickets SET claimed_at = claimed_at - 600`); err != nil {
		t.Fatal(err)
	}
	if err := e.send(t, e.failure("vacuum failed")); err != nil {
		t.Fatal(err)
	}
	if got := tr.calls(); strings.Join(got, ",") != "GET /search/issues,POST /repos/acme/ops/issues" {
		t.Fatalf("calls = %q", got)
	}
}

// TestTicketResolvedWhileCreating checks an incident resolved while its
// issue was being created gets it closed by the creator.
func TestTicketResolvedWhileCreating(t *testing.T) {
	var e *ticketEnv
	tr := newTracker(t, func(r *http.Request, _ map[string]any) (int, any) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/issues") {
			if err := e.s.Send(context.Background(), e.ch, e.resolve()); err != nil {
				t.Error(err)
			}
			return 201, map[string]any{"number": 4, "html_url": "https://github.com/acme/ops/issues/4"}
		}
		return 200, map[string]any{}
	})
	e = newTicketEnv(t, tr, TypeGitHubIssues, map[string]string{KeyRepository: "acme/ops", "token": "github_pat_0123456789abcdefghij"})
	if err := e.send(t, e.failure("vacuum failed")); err != nil {
		t.Fatal(err)
	}
	if got := tr.calls(); strings.Join(got, ",") != "POST /repos/acme/ops/issues,POST /repos/acme/ops/issues/4/comments,PATCH /repos/acme/ops/issues/4" {
		t.Fatalf("calls = %q", got)
	}
	if tk := e.ticket(t); tk.State != store.TicketClosed {
		t.Fatalf("ticket = %+v", tk)
	}
}

// TestTicketRetargeted checks a channel pointed to another repository
// never comments on or closes the issue it opened in the first one.
func TestTicketRetargeted(t *testing.T) {
	tr := newTracker(t, func(r *http.Request, _ map[string]any) (int, any) {
		return 201, map[string]any{"number": 6, "html_url": "https://github.com/acme/ops/issues/6"}
	})
	e := newTicketEnv(t, tr, TypeGitHubIssues, map[string]string{KeyRepository: "acme/ops", "token": "github_pat_0123456789abcdefghij"})
	if err := e.send(t, e.failure("vacuum failed")); err != nil {
		t.Fatal(err)
	}
	e.ch.Config[KeyRepository] = "acme/other"
	if _, err := e.st.DB.Exec(`UPDATE incident_tickets SET last_comment_at = NULL`); err != nil {
		t.Fatal(err)
	}
	_ = e.send(t, e.failure("again"))
	_ = e.send(t, e.resolve())
	if got := tr.calls(); len(got) != 1 {
		t.Fatalf("calls = %q", got)
	}
}

// TestTicketCommentBound checks an issue gets MaxTicketComments comments
// at most.
func TestTicketCommentBound(t *testing.T) {
	tr := newTracker(t, func(r *http.Request, _ map[string]any) (int, any) {
		return 201, map[string]any{"number": 2, "html_url": "https://github.com/acme/ops/issues/2"}
	})
	e := newTicketEnv(t, tr, TypeGitHubIssues, map[string]string{KeyRepository: "acme/ops", "token": "github_pat_0123456789abcdefghij"})
	for range MaxTicketComments + 6 {
		if err := e.send(t, e.failure("vacuum failed")); err != nil {
			t.Fatal(err)
		}
		if _, err := e.st.DB.Exec(`UPDATE incident_tickets SET last_comment_at = last_comment_at - 3600`); err != nil {
			t.Fatal(err)
		}
	}
	if got := tr.calls(); len(got) != 1+MaxTicketComments {
		t.Fatalf("%d calls", len(got))
	}
}

// TestTicketTest checks the test button opens an issue titled as a test
// and closes it at once, and says which one when it cannot close it.
func TestTicketTest(t *testing.T) {
	closeStatus := 200
	tr := newTracker(t, func(r *http.Request, _ map[string]any) (int, any) {
		if r.Method == http.MethodPatch {
			return closeStatus, map[string]any{}
		}
		return 201, map[string]any{"number": 77, "html_url": "https://github.com/acme/ops/issues/77"}
	})
	e := newTicketEnv(t, tr, TypeGitHubIssues, map[string]string{KeyRepository: "acme/ops", "token": "github_pat_0123456789abcdefghij"})
	m := Message{Type: "test", Title: "Croncrow test notification", Time: time.Now()}
	if err := e.send(t, m); err != nil {
		t.Fatal(err)
	}
	if got := tr.calls(); strings.Join(got, ",") != "POST /repos/acme/ops/issues,PATCH /repos/acme/ops/issues/77" ||
		!strings.HasPrefix(tr.req(0).body["title"].(string), "[Croncrow test]") {
		t.Fatalf("calls = %q %+v", got, tr.req(0).body)
	}
	closeStatus = 403
	err := e.send(t, m)
	var de *DeliveryError
	if !errors.As(err, &de) || !strings.Contains(de.Public, "acme/ops#77 was created but could not be closed") || !strings.Contains(de.Public, "HTTP 403") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(e.logs.String(), "github_pat_") {
		t.Fatalf("token in the log: %s", e.logs.String())
	}
}

// TestTicketPrivateAddress checks the real client refuses private and
// local addresses unless the type's allow-private setting is on, and
// does not follow redirects.
func TestTicketPrivateAddress(t *testing.T) {
	s := &Sender{}
	for _, u := range []string{"https://10.0.0.1", "https://127.0.0.1:1", "https://169.254.169.254"} {
		c := &store.Channel{Name: "t", Type: TypeGitLabIssues, Config: map[string]string{"url": u, KeyProject: "acme/ops", "token": "glpat-0123456789abcdefghij"}}
		err := s.Send(context.Background(), c, Message{Type: "test", Time: time.Now()})
		var de *DeliveryError
		if !errors.As(err, &de) || !strings.Contains(de.Public, "not allowed") {
			t.Fatalf("%s: %v", u, err)
		}
	}
	redirect := newTracker(t, func(*http.Request, map[string]any) (int, any) { return http.StatusFound, nil })
	e := newTicketEnv(t, redirect, TypeGitHubIssues, map[string]string{KeyRepository: "acme/ops", "token": "github_pat_0123456789abcdefghij"})
	err := e.send(t, Message{Type: "test", Time: time.Now()})
	var de *DeliveryError
	if !errors.As(err, &de) || !strings.Contains(de.Public, "redirects are not followed") {
		t.Fatalf("redirect: %v", err)
	}
}

func TestValidateTicket(t *testing.T) {
	gh := map[string]string{KeyRepository: "acme/ops", "token": "github_pat_0123456789abcdefghij"}
	gl := map[string]string{KeyProject: "acme/sub/ops", "token": "glpat-0123456789abcdefghij"}
	jc := map[string]string{"url": "https://acme.atlassian.net", KeyProject: "OPS", "token": "ATATT3xFfGF0", KeyEmail: "bot@example.com"}
	with := func(base map[string]string, k, v string) map[string]string {
		out := map[string]string{}
		for a, b := range base {
			out[a] = b
		}
		out[k] = v
		return out
	}
	ok := []struct {
		typ string
		cfg map[string]string
	}{
		{TypeGitHubIssues, gh},
		{TypeGitHubIssues, with(gh, "url", "https://ghe.example.com/api/v3")},
		{TypeGitLabIssues, gl},
		{TypeGitLabIssues, with(gl, KeyProject, "1234")},
		{TypeJira, jc},
		{TypeJira, with(with(jc, KeyEmail, ""), KeyDeployment, JiraServer)},
		{TypeJira, with(jc, KeyPriority, "failure=Highest,escalated=Highest")},
	}
	for _, c := range ok {
		if err := Validate(&store.Channel{Name: "t", Type: c.typ, Config: c.cfg}); err != nil {
			t.Errorf("%s %v: %v", c.typ, c.cfg, err)
		}
	}
	bad := []struct {
		typ string
		cfg map[string]string
	}{
		{TypeGitHubIssues, with(gh, "url", "http://ghe.example.com/api/v3")},
		{TypeGitHubIssues, with(gh, "url", "https://user:pw@ghe.example.com")},
		{TypeGitHubIssues, with(gh, "url", "https://ghe.example.com/?x=1")},
		{TypeGitHubIssues, with(gh, KeyRepository, "acme")},
		{TypeGitHubIssues, with(gh, KeyRepository, "acme/../x/y")},
		{TypeGitHubIssues, with(gh, "token", "short")},
		{TypeGitHubIssues, with(gh, KeyLabels, strings.Repeat("a,", 11)+"a")},
		{TypeGitHubIssues, with(gh, KeyOnResolve, "delete")},
		{TypeGitLabIssues, with(gl, KeyProject, "../etc")},
		{TypeGitLabIssues, with(gl, "token", "bad token with spaces 1234")},
		{TypeJira, with(jc, "url", "")},
		{TypeJira, with(jc, KeyEmail, "")},
		{TypeJira, with(jc, KeyProject, "OPS AND 1=1")},
		{TypeJira, with(jc, KeyDeployment, "onprem")},
		{TypeJira, with(with(jc, KeyDeployment, JiraServer), KeyEmail, "bot@example.com")},
		{TypeJira, with(jc, KeyPriority, "urgent=High")},
		{TypeJira, with(jc, KeyLabels, "two words")},
		{TypeJira, with(jc, KeyIncludeOutput, "yes")},
	}
	for _, c := range bad {
		if err := Validate(&store.Channel{Name: "t", Type: c.typ, Config: c.cfg}); err == nil {
			t.Errorf("%s %v: accepted", c.typ, c.cfg)
		}
	}
}

// TestTicketOutputExcerpt checks the excerpt keeps the last lines, masks
// what looks like a secret, and is bounded.
func TestTicketOutputExcerpt(t *testing.T) {
	var b strings.Builder
	for i := range 100 {
		b.WriteString("line " + strings.Repeat("x", i%7) + "\n")
	}
	b.WriteString("export API_TOKEN=s3cr3t\n")
	out := outputExcerpt(b.String())
	if strings.Count(out, "\n") != ticketOutputRows-1 || strings.Contains(out, "s3cr3t") || !strings.HasSuffix(out, "API_TOKEN=****") {
		t.Fatalf("excerpt = %q", out)
	}
	long := outputExcerpt(strings.Repeat("y", 10000))
	if n := len([]rune(long)); n != ticketOutputMax+1 {
		t.Fatalf("long = %d", n)
	}
}

func TestHasMarker(t *testing.T) {
	for text, want := range map[string]bool{
		"key: croncrow-incident-12":                   true,
		"key: croncrow-incident-12\n":                 true,
		"key: croncrow-incident-123":                  false,
		"croncrow-incident-123 croncrow-incident-12.": true,
		"": false,
	} {
		if hasMarker(text, "croncrow-incident-12") != want {
			t.Errorf("%q: %v", text, !want)
		}
	}
}

// TestTicketMarkdownFence checks a code block cannot be closed by the
// text it holds.
func TestTicketMarkdownFence(t *testing.T) {
	d := ticketDoc{}
	d.code("before\n````\n@everyone", 100)
	md := ticketMarkdown(d)
	if !strings.HasPrefix(md, "`````text\n") || !strings.HasSuffix(md, "\n`````") {
		t.Fatalf("md = %q", md)
	}
}
