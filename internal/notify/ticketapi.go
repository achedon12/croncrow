package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/store"
)

// ticketRef is an issue: what people call it (key), what the API calls
// it (ref), and its page.
type ticketRef struct{ key, ref, url string }

// ticketAPI is an issue tracker's API, for one channel.
type ticketAPI interface {
	create(ctx context.Context, d ticketDoc, m Message) (*ticketRef, error)
	comment(ctx context.Context, ref string, d ticketDoc) error
	close(ctx context.Context, ref string) error
	// find looks for the issue of an incident by its marker (nil: none).
	find(ctx context.Context, marker string) (*ticketRef, error)
}

// ticketError tells whether a failed request may still have been carried
// out (the answer was lost, or the service failed after it): a creation
// is then looked up before it is tried again.
type ticketError struct {
	maybeDone bool
	err       error
}

func (e *ticketError) Error() string { return e.err.Error() }
func (e *ticketError) Unwrap() error { return e.err }

// ticketCaller sends the requests of one channel through its guarded
// client. Errors say little to API clients (no remote body, no URL, no
// token) and the log gets the scheme and host only.
type ticketCaller struct {
	s       *Sender
	typ     string
	base    string
	headers map[string]string
	user    string // basic authentication with token as the password
	token   string
}

func (tc *ticketCaller) call(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return &DeliveryError{Public: "delivery failed (invalid request)", Detail: err}
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, tc.base+path, rd)
	if err != nil {
		return &DeliveryError{Public: "delivery failed (invalid configuration)", Detail: innerError(err)}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Croncrow")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range tc.headers {
		req.Header.Set(k, v)
	}
	if tc.user != "" {
		req.SetBasicAuth(tc.user, tc.token)
	}
	resp, err := tc.s.ticketClient(tc.typ).Do(req)
	if err != nil {
		inner := innerError(err)
		tc.s.logger().Warn("ticket request failed", "type", tc.typ, "target", redact(req.URL), "err", logsafe.Err(inner))
		if errors.Is(err, netguard.ErrBlocked) {
			return &DeliveryError{Public: "delivery failed (destination address not allowed)", Detail: &ticketError{err: inner}}
		}
		return &DeliveryError{Public: "delivery failed (connection error)", Detail: &ticketError{maybeDone: true, err: inner}}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4*1024))
		tc.s.logger().Warn("ticket request failed", "type", tc.typ, "target", redact(req.URL), "status", resp.StatusCode)
		return &DeliveryError{Public: ticketStatusError(tc.typ, resp.StatusCode),
			Detail: &ticketError{maybeDone: resp.StatusCode >= 500, err: fmt.Errorf("status %s", resp.Status)}}
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4*1024))
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, ticketResponseMax)).Decode(out); err != nil {
		tc.s.logger().Warn("ticket answer unreadable", "type", tc.typ, "target", redact(req.URL), "err", logsafe.Err(err))
		return &DeliveryError{Public: "delivery failed (unexpected answer)", Detail: &ticketError{maybeDone: true, err: err}}
	}
	return nil
}

func ticketStatusError(typ string, status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "delivery failed (HTTP 401: check the token)"
	case http.StatusForbidden:
		return "delivery failed (HTTP 403: check the token's permissions)"
	case http.StatusNotFound:
		if typ == TypeJira {
			return "delivery failed (HTTP 404: check the address, the project and the token's access)"
		}
		return "delivery failed (HTTP 404: check the address, the repository or project and the token's access)"
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return fmt.Sprintf("delivery failed (HTTP %d: the service refused the issue: check the labels, the issue type and the priority)", status)
	}
	if status >= 300 && status < 400 {
		return fmt.Sprintf("delivery failed (HTTP %d: redirects are not followed: check the address)", status)
	}
	return fmt.Sprintf("delivery failed (HTTP %d)", status)
}

// hasMarker reports whether a text carries an incident's marker, and not
// the marker of an incident whose id only starts the same.
func hasMarker(text, marker string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], marker)
		if j < 0 {
			return false
		}
		end := i + j + len(marker)
		if end == len(text) || text[end] < '0' || text[end] > '9' {
			return true
		}
		i = end
	}
}

func (s *Sender) ticketAPI(c *store.Channel) ticketAPI {
	cfg := c.Config
	base := TicketBase(c.Type, cfg)
	switch c.Type {
	case TypeGitHubIssues:
		return &githubIssues{repo: cfg[KeyRepository], labels: TicketLabels(cfg[KeyLabels]), tc: &ticketCaller{s: s, typ: c.Type, base: base,
			headers: map[string]string{"Authorization": "Bearer " + cfg["token"], "Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28"}}}
	case TypeGitLabIssues:
		return &gitlabIssues{project: cfg[KeyProject], labels: TicketLabels(cfg[KeyLabels]), tc: &ticketCaller{s: s, typ: c.Type, base: base + "/api/v4",
			headers: map[string]string{"PRIVATE-TOKEN": cfg["token"]}}}
	}
	j := &jiraIssues{cfg: cfg, site: base, cloud: cfg[KeyDeployment] != JiraServer, labels: TicketLabels(cfg[KeyLabels])}
	j.tc = &ticketCaller{s: s, typ: c.Type, base: base + "/rest/api/3"}
	if j.cloud {
		j.tc.user, j.tc.token = cfg[KeyEmail], cfg["token"]
	} else {
		j.tc.base = base + "/rest/api/2"
		j.tc.headers = map[string]string{"Authorization": "Bearer " + cfg["token"]}
	}
	return j
}

// --- GitHub (REST API) ------------------------------------------------------------

type githubIssues struct {
	tc     *ticketCaller
	repo   string
	labels []string
}

func (g *githubIssues) path(rest string) string {
	owner, name, _ := strings.Cut(g.repo, "/")
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name) + "/issues" + rest
}

type githubIssue struct {
	Number  int64  `json:"number"`
	HTMLURL string `json:"html_url"`
	Body    string `json:"body"`
}

func (g *githubIssues) ref(i githubIssue) *ticketRef {
	return &ticketRef{key: g.repo + "#" + strconv.FormatInt(i.Number, 10), ref: strconv.FormatInt(i.Number, 10), url: i.HTMLURL}
}

func (g *githubIssues) create(ctx context.Context, d ticketDoc, _ Message) (*ticketRef, error) {
	body := map[string]any{"title": d.title, "body": ticketMarkdown(d)}
	if len(g.labels) > 0 {
		body["labels"] = g.labels
	}
	var out githubIssue
	if err := g.tc.call(ctx, http.MethodPost, g.path(""), body, &out); err != nil {
		return nil, err
	}
	if out.Number <= 0 {
		return nil, &DeliveryError{Public: "delivery failed (unexpected answer)", Detail: &ticketError{maybeDone: true, err: errors.New("no issue number")}}
	}
	return g.ref(out), nil
}

func (g *githubIssues) comment(ctx context.Context, ref string, d ticketDoc) error {
	return g.tc.call(ctx, http.MethodPost, g.path("/"+url.PathEscape(ref)+"/comments"), map[string]string{"body": ticketMarkdown(d)}, nil)
}

func (g *githubIssues) close(ctx context.Context, ref string) error {
	return g.tc.call(ctx, http.MethodPatch, g.path("/"+url.PathEscape(ref)), map[string]string{"state": "closed", "state_reason": "completed"}, nil)
}

func (g *githubIssues) find(ctx context.Context, marker string) (*ticketRef, error) {
	q := url.Values{"q": {`repo:` + g.repo + ` is:issue in:body "` + marker + `"`}, "per_page": {"20"}}
	var out struct {
		Items []githubIssue `json:"items"`
	}
	if err := g.tc.call(ctx, http.MethodGet, "/search/issues?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	for _, i := range out.Items {
		if i.Number > 0 && hasMarker(i.Body, marker) {
			return g.ref(i), nil
		}
	}
	return nil, nil
}

// --- GitLab (REST API v4) ---------------------------------------------------------

type gitlabIssues struct {
	tc      *ticketCaller
	project string
	labels  []string
}

func (g *gitlabIssues) path(rest string) string {
	return "/projects/" + url.PathEscape(g.project) + "/issues" + rest
}

type gitlabIssue struct {
	IID         int64  `json:"iid"`
	WebURL      string `json:"web_url"`
	Description string `json:"description"`
}

func (g *gitlabIssues) ref(i gitlabIssue) *ticketRef {
	return &ticketRef{key: g.project + "#" + strconv.FormatInt(i.IID, 10), ref: strconv.FormatInt(i.IID, 10), url: i.WebURL}
}

func (g *gitlabIssues) create(ctx context.Context, d ticketDoc, _ Message) (*ticketRef, error) {
	body := map[string]any{"title": d.title, "description": ticketMarkdown(d)}
	if len(g.labels) > 0 {
		body["labels"] = strings.Join(g.labels, ",")
	}
	var out gitlabIssue
	if err := g.tc.call(ctx, http.MethodPost, g.path(""), body, &out); err != nil {
		return nil, err
	}
	if out.IID <= 0 {
		return nil, &DeliveryError{Public: "delivery failed (unexpected answer)", Detail: &ticketError{maybeDone: true, err: errors.New("no issue iid")}}
	}
	return g.ref(out), nil
}

func (g *gitlabIssues) comment(ctx context.Context, ref string, d ticketDoc) error {
	return g.tc.call(ctx, http.MethodPost, g.path("/"+url.PathEscape(ref)+"/notes"), map[string]string{"body": ticketMarkdown(d)}, nil)
}

func (g *gitlabIssues) close(ctx context.Context, ref string) error {
	return g.tc.call(ctx, http.MethodPut, g.path("/"+url.PathEscape(ref)), map[string]string{"state_event": "close"}, nil)
}

func (g *gitlabIssues) find(ctx context.Context, marker string) (*ticketRef, error) {
	q := url.Values{"search": {marker}, "in": {"description"}, "per_page": {"20"}, "order_by": {"created_at"}}
	var out []gitlabIssue
	if err := g.tc.call(ctx, http.MethodGet, g.path("?"+q.Encode()), nil, &out); err != nil {
		return nil, err
	}
	for _, i := range out {
		if i.IID > 0 && hasMarker(i.Description, marker) {
			return g.ref(i), nil
		}
	}
	return nil, nil
}

// --- Jira (Cloud: REST API v3; Server and Data Center: v2) ------------------------

type jiraIssues struct {
	tc     *ticketCaller
	cfg    map[string]string
	site   string
	cloud  bool
	labels []string
}

// text is a document in the deployment's format: the Atlassian Document
// Format on Cloud, wiki markup on Server and Data Center.
func (j *jiraIssues) text(d ticketDoc) any {
	if j.cloud {
		return ticketADF(d)
	}
	return ticketWiki(d)
}

func (j *jiraIssues) ref(key string) *ticketRef {
	return &ticketRef{key: key, ref: key, url: j.site + "/browse/" + url.PathEscape(key)}
}

// priority is the priority of a message's issue: the fixed one, or the
// one of its kind (escalated first); empty: the project's default.
func (j *jiraIssues) priority(m Message) string {
	fixed, byKind, _ := parseJiraPriority(j.cfg[KeyPriority])
	if fixed != "" || m.Type == "test" {
		return fixed
	}
	if m.Escalated && byKind["escalated"] != "" {
		return byKind["escalated"]
	}
	return byKind[m.Type]
}

func (j *jiraIssues) create(ctx context.Context, d ticketDoc, m Message) (*ticketRef, error) {
	issueType := j.cfg[KeyIssueType]
	if issueType == "" {
		issueType = "Task"
	}
	fields := map[string]any{
		"project": map[string]string{"key": j.cfg[KeyProject]}, "issuetype": map[string]string{"name": issueType},
		"summary": d.title, "description": j.text(d),
	}
	if len(j.labels) > 0 {
		fields["labels"] = j.labels
	}
	if p := j.priority(m); p != "" {
		fields["priority"] = map[string]string{"name": p}
	}
	var out struct {
		Key string `json:"key"`
	}
	if err := j.tc.call(ctx, http.MethodPost, "/issue", map[string]any{"fields": fields}, &out); err != nil {
		return nil, err
	}
	if !jiraKey.MatchString(out.Key) {
		return nil, &DeliveryError{Public: "delivery failed (unexpected answer)", Detail: &ticketError{maybeDone: true, err: errors.New("no issue key")}}
	}
	return j.ref(out.Key), nil
}

func (j *jiraIssues) comment(ctx context.Context, ref string, d ticketDoc) error {
	return j.tc.call(ctx, http.MethodPost, "/issue/"+url.PathEscape(ref)+"/comment", map[string]any{"body": j.text(d)}, nil)
}

// close moves the issue through the configured transition (by id or
// name), or else the first one to a status of the "done" category.
func (j *jiraIssues) close(ctx context.Context, ref string) error {
	var out struct {
		Transitions []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			To   struct {
				StatusCategory struct {
					Key string `json:"key"`
				} `json:"statusCategory"`
			} `json:"to"`
		} `json:"transitions"`
	}
	path := "/issue/" + url.PathEscape(ref) + "/transitions"
	if err := j.tc.call(ctx, http.MethodGet, path, nil, &out); err != nil {
		return err
	}
	want, id := j.cfg[KeyTransition], ""
	for _, t := range out.Transitions {
		if want != "" && (t.ID == want || strings.EqualFold(t.Name, want)) || want == "" && t.To.StatusCategory.Key == "done" {
			id = t.ID
			break
		}
	}
	if id == "" {
		msg := "delivery failed (no transition of the issue leads to a done status: set the transition to use)"
		if want != "" {
			msg = "delivery failed (the issue has no transition named " + strconv.Quote(want) + " now)"
		}
		return &DeliveryError{Public: msg, Detail: errors.New("no closing transition")}
	}
	return j.tc.call(ctx, http.MethodPost, path, map[string]any{"transition": map[string]string{"id": id}}, nil)
}

func (j *jiraIssues) find(ctx context.Context, marker string) (*ticketRef, error) {
	jql := `project = "` + j.cfg[KeyProject] + `" AND text ~ "\"` + marker + `\"" ORDER BY created DESC`
	q := url.Values{"jql": {jql}, "fields": {"summary"}, "maxResults": {"1"}}
	path := "/search?"
	if j.cloud {
		path = "/search/jql?"
	}
	var out struct {
		Issues []struct {
			Key string `json:"key"`
		} `json:"issues"`
	}
	if err := j.tc.call(ctx, http.MethodGet, path+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	if len(out.Issues) == 0 || !jiraKey.MatchString(out.Issues[0].Key) {
		return nil, nil
	}
	return j.ref(out.Issues[0].Key), nil
}
