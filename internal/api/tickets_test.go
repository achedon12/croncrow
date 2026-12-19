package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/store"
)

// TestTicketChannel checks a GitHub Issues channel: its token masked in
// every answer and exported as a reference, kept for the same URL only
// (scheme, host, port or path changed: refused), a private address
// refused by the test button, which otherwise opens a test issue and
// closes it; members can neither see the token nor change the channel.
func TestTicketChannel(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var mu sync.Mutex
	var calls []string
	gh := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"number": 5, "html_url": "https://github.com/acme/ops/issues/5"}`))
	}))
	defer gh.Close()
	tok := "github_pat_SECRET0123456789abcdef"
	cfg := map[string]string{"url": gh.URL, "repository": "acme/ops", "token": tok, "labels": "croncrow"}
	r := e.do("POST", "/api/channels", map[string]any{"name": "issues", "type": "github_issues", "config": cfg, "events": []string{"failure"}})
	expect(t, r, 201)
	var got channelJSON
	r.json(t, &got)
	if got.Config["token"] != secretMask || got.Config["repository"] != "acme/ops" || strings.Contains(string(r.body), tok) {
		t.Fatalf("channel = %s", r.body)
	}
	path := "/api/channels/" + itoa(got.ID)

	// The fake GitHub is on this machine: refused like any private address.
	r = e.do("POST", path+"/test", nil)
	expect(t, r, 502)
	if !strings.Contains(string(r.body), "not allowed") || len(calls) != 0 {
		t.Fatalf("private = %s %q", r.body, calls)
	}
	e.server.Monitor.Sender.TicketHTTP = netguard.Client(netguard.Policy{AllowLoopback: true}, 5*time.Second, gh.Client().Transport.(*http.Transport).TLSClientConfig)
	expect(t, e.do("POST", path+"/test", nil), 204)
	if len(calls) != 2 || calls[0] != "POST /repos/acme/ops/issues Bearer "+tok || !strings.HasPrefix(calls[1], "PATCH /repos/acme/ops/issues/5 ") {
		t.Fatalf("calls = %q", calls)
	}

	put := func(c map[string]string) resp {
		return e.do("PUT", path, map[string]any{"name": "issues", "type": "github_issues", "config": c, "events": []string{"failure"}})
	}
	// Same URL: kept, the repository may change.
	expect(t, put(map[string]string{"url": gh.URL + "/", "repository": "acme/other", "token": secretMask}), 200)
	if ch, _ := e.server.Store.ChannelByID(t.Context(), got.ID); ch.Config["token"] != tok {
		t.Fatalf("stored = %+v", ch.Config)
	}
	port := gh.URL[strings.LastIndex(gh.URL, ":")+1:]
	for _, u := range []string{"", "https://api.github.com", "http://127.0.0.1:" + port, "https://127.0.0.1:1", "https://localhost:" + port, gh.URL + "/api/v3"} {
		r = put(map[string]string{"url": u, "repository": "acme/ops", "token": secretMask})
		expect(t, r, 400)
		if !strings.Contains(string(r.body), "the URL changed") {
			t.Fatalf("%q: %s", u, r.body)
		}
	}
	if ch, _ := e.server.Store.ChannelByID(t.Context(), got.ID); ch.Config["url"] != gh.URL+"/" || ch.Config["token"] != tok {
		t.Fatalf("stored = %+v", ch.Config)
	}
	// With the token again, the URL may change (https only).
	expect(t, put(map[string]string{"url": "http://ghe.example.com/api/v3", "repository": "acme/ops", "token": tok}), 400)
	expect(t, put(map[string]string{"url": "https://ghe.example.com/api/v3", "repository": "acme/ops", "token": tok}), 200)

	// Jira Cloud: the email shows, the token does not.
	r = e.do("POST", "/api/channels", map[string]any{"name": "jira", "type": "jira", "events": []string{"failure"},
		"config": map[string]string{"url": "https://acme.atlassian.net", "project": "OPS", "email": "bot@example.com", "token": "ATATT-JIRA-SECRET"}})
	expect(t, r, 201)
	if strings.Contains(string(r.body), "JIRA-SECRET") || !strings.Contains(string(r.body), "bot@example.com") {
		t.Fatalf("jira = %s", r.body)
	}
	expect(t, e.do("POST", "/api/channels", map[string]any{"name": "gl", "type": "gitlab_issues", "events": []string{"failure"},
		"config": map[string]string{"url": "https://gitlab.example.com", "project": "../../admin", "token": "glpat-0123456789abcdefghij"}}), 400)

	for _, p := range []string{"/api/channels", "/api/config/export"} {
		r = e.do("GET", p, nil)
		expect(t, r, 200)
		if strings.Contains(string(r.body), tok) || strings.Contains(string(r.body), "JIRA-SECRET") {
			t.Fatalf("%s leaks a token: %s", p, r.body)
		}
	}
	if r = e.do("GET", "/api/config/export", nil); !strings.Contains(string(r.body), "${CRONCROW_CFG_ISSUES_TOKEN}") || !strings.Contains(string(r.body), "${CRONCROW_CFG_JIRA_TOKEN}") {
		t.Fatalf("export = %s", r.body)
	}

	expect(t, e.do("POST", "/api/users", map[string]string{"email": "m@example.com", "role": "member", "password": "long enough pw"}), 201)
	m := e.as("m@example.com", "long enough pw")
	if r = m.do("GET", "/api/channels", nil); strings.Contains(string(r.body), tok) {
		t.Fatalf("a member sees the token: %s", r.body)
	}
	expect(t, m.do("PUT", path, map[string]any{"name": "issues", "type": "github_issues", "config": cfg, "events": []string{"failure"}}), 403)
	expect(t, m.do("POST", path+"/test", nil), 403)
}

// TestIncidentTickets checks the incident shows its tickets to the
// members of its team only, with an http(s) link only.
func TestIncidentTickets(t *testing.T) {
	f := newTeamFixture(t)
	inc := f.newIncident()
	st := f.admin.server.Store
	ctx := t.Context()
	now := time.Now().UTC()
	for i, u := range []string{"https://github.com/acme/ops/issues/3", "javascript:alert(1)"} {
		c := &store.Channel{Name: "issues" + itoa(int64(i)), Type: "github_issues", Config: map[string]string{"repository": "acme/ops"}, Events: []string{"failure"}, Enabled: true}
		if err := st.SaveChannel(ctx, c); err != nil {
			t.Fatal(err)
		}
		if _, _, err := st.ClaimTicket(ctx, inc, c.ID, "github_issues", "t", now, time.Minute); err != nil {
			t.Fatal(err)
		}
		if _, err := st.TicketCreated(ctx, inc, c.ID, "acme/ops#3", "3", u); err != nil {
			t.Fatal(err)
		}
	}
	var d incidentDTO
	r := f.as[store.TeamViewer].do("GET", "/api/incidents/"+itoa(inc), nil)
	expect(t, r, http.StatusOK)
	r.json(t, &d)
	if len(d.Tickets) != 2 || d.Tickets[0].Key != "acme/ops#3" || d.Tickets[0].URL != "https://github.com/acme/ops/issues/3" ||
		d.Tickets[0].ChannelName != "issues0" || d.Tickets[0].State != store.TicketOpen || d.Tickets[1].URL != "" {
		t.Fatalf("tickets = %+v", d.Tickets)
	}
	expect(t, f.as["outsider"].do("GET", "/api/incidents/"+itoa(inc), nil), http.StatusNotFound)
}
