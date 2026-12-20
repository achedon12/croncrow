package notify

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/netguard"
	redactcmd "github.com/achedon12/croncrow/internal/redact"
	"github.com/achedon12/croncrow/internal/store"
)

// Ticket channels open an issue in an issue tracker when an incident of a
// job opens, comment on it while the incident lasts, and close it (or
// only comment) when the incident is resolved: one issue per incident and
// channel, whatever the retries, kept in the incident_tickets table.
const (
	TypeGitHubIssues = "github_issues"
	TypeGitLabIssues = "gitlab_issues"
	TypeJira         = "jira"
)

// TicketService reports whether a channel type opens tickets.
func TicketService(typ string) bool {
	return typ == TypeGitHubIssues || typ == TypeGitLabIssues || typ == TypeJira
}

// FollowsIncidents reports whether a channel type follows incidents
// (an alert or a ticket opened, then resolved): it gets the resolution
// of the incidents it heard of.
func FollowsIncidents(typ string) bool { return IncidentService(typ) || TicketService(typ) }

// Config keys of the ticket channels (besides url and token).
const (
	KeyRepository = "repository" // GitHub: owner/name
	KeyProject    = "project"    // GitLab: path or id; Jira: project key
	KeyLabels     = "labels"     // comma separated
	KeyOnResolve  = "on_resolve" // close (default) or comment
	// KeyIncludeOutput: "true" adds the last lines of the failed run's
	// output to the issue (off by default: issues are often seen by more
	// people than the team).
	KeyIncludeOutput = "include_output"
	KeyDeployment    = "deployment" // Jira: cloud (default) or server
	KeyEmail         = "email"      // Jira Cloud: the token's account
	KeyIssueType     = "issue_type" // Jira: Task by default
	KeyTransition    = "transition" // Jira: the transition that closes (name or id)
)

// What happens to an issue when its incident is resolved.
const (
	OnResolveClose   = "close"
	OnResolveComment = "comment"
)

// Jira deployments.
const (
	JiraCloud  = "cloud"
	JiraServer = "server"
)

// Default addresses of the hosted services.
const (
	GitHubIssuesAPI = "https://api.github.com"
	GitLabIssuesURL = "https://gitlab.com"
)

// Bounds of the tickets.
const (
	ticketTitleMax   = 200
	ticketTextMax    = 4000
	ticketBodyMax    = 30000
	ticketOutputMax  = 3000
	ticketOutputRows = 30
	maxTicketLabels  = 10
	// MaxTicketComments is the number of comments on an issue while its
	// incident lasts; TicketCommentGap is the time between two of them.
	MaxTicketComments = 20
	TicketCommentGap  = 10 * time.Minute
	// ticketStale: a creation claimed that long ago without an answer is
	// taken over (its creator stopped).
	ticketStale = 2 * time.Minute
	// ticketResponseMax bounds the answers read from the services.
	ticketResponseMax = 1 << 20
)

var (
	githubRepo      = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}$`)
	githubToken     = regexp.MustCompile(`^[A-Za-z0-9_]{20,255}$`)
	gitlabProject   = regexp.MustCompile(`^([0-9]{1,20}|[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*){1,20})$`)
	gitlabToken     = regexp.MustCompile(`^[A-Za-z0-9_.-]{20,255}$`)
	jiraProject     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,49}$`)
	jiraToken       = regexp.MustCompile(`^[\x21-\x7e]{8,1000}$`)
	jiraEmail       = regexp.MustCompile(`^[^\s@]{1,128}@[^\s@]{1,253}$`)
	jiraName        = regexp.MustCompile(`^[^\x00-\x1f\x7f]{1,100}$`)
	ticketLabel     = regexp.MustCompile(`^[^\x00-\x1f\x7f,]{1,50}$`)
	jiraLabel       = regexp.MustCompile(`^[^\s,]{1,50}$`)
	jiraKey         = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,49}-[0-9]{1,18}$`)
	ticketPriorityK = map[string]bool{store.AlertFailure: true, store.AlertMissed: true, "escalated": true}
)

// TicketLabels splits the labels setting.
func TicketLabels(s string) []string {
	var out []string
	for _, l := range strings.Split(s, ",") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// TicketBase is the API address of a ticket channel: its url, or the
// hosted service's.
func TicketBase(typ string, cfg map[string]string) string {
	base := strings.TrimRight(cfg["url"], "/")
	if base != "" {
		return base
	}
	switch typ {
	case TypeGitHubIssues:
		return GitHubIssuesAPI
	case TypeGitLabIssues:
		return GitLabIssuesURL
	}
	return ""
}

// ticketTarget names the repository or project a channel's issues live
// in: an issue is only ever commented on or closed through a channel
// that still points to it.
func ticketTarget(typ string, cfg map[string]string) string {
	project := cfg[KeyProject]
	if typ == TypeGitHubIssues {
		project = strings.ToLower(cfg[KeyRepository])
	}
	return strings.ToLower(TicketBase(typ, cfg)) + "|" + project
}

// parseJiraPriority reads the priority setting: a priority's name for
// every issue, or kind=name pairs (failure, missed, escalated).
func parseJiraPriority(s string) (fixed string, byKind map[string]string, err error) {
	if s == "" {
		return "", nil, nil
	}
	if !strings.Contains(s, "=") {
		if !jiraName.MatchString(s) {
			return "", nil, errors.New("priority must be a priority's name, or failure=…, missed=…, escalated=… separated by commas")
		}
		return s, nil, nil
	}
	byKind = map[string]string{}
	for _, part := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(part, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || !ticketPriorityK[k] || !jiraName.MatchString(v) {
			return "", nil, errors.New("priority must be a priority's name, or failure=…, missed=…, escalated=… separated by commas")
		}
		byKind[k] = v
	}
	return "", byKind, nil
}

func validateTicket(c *store.Channel) error {
	cfg := c.Config
	if raw := cfg["url"]; raw != "" || c.Type == TypeJira {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return errors.New("url must be an https URL")
		}
		if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("url must be the service's address, without credentials or a query")
		}
	}
	switch c.Type {
	case TypeGitHubIssues:
		if !githubRepo.MatchString(cfg[KeyRepository]) {
			return errors.New("repository must be owner/name")
		}
		if !githubToken.MatchString(cfg["token"]) {
			return errors.New("token must be a GitHub token (fine-grained, with Issues: read and write)")
		}
	case TypeGitLabIssues:
		if !gitlabProject.MatchString(cfg[KeyProject]) || len(cfg[KeyProject]) > 255 {
			return errors.New("project must be the project's path (group/name) or id")
		}
		if !gitlabToken.MatchString(cfg["token"]) {
			return errors.New("token must be a GitLab access token (api scope)")
		}
	case TypeJira:
		if !jiraProject.MatchString(cfg[KeyProject]) {
			return errors.New("project must be a Jira project key, like OPS")
		}
		if !jiraToken.MatchString(cfg["token"]) {
			return errors.New("token must be a Jira API token or personal access token")
		}
		switch cfg[KeyDeployment] {
		case "", JiraCloud:
			if !jiraEmail.MatchString(cfg[KeyEmail]) {
				return errors.New("email is required on Jira Cloud: the address of the token's account")
			}
		case JiraServer:
			if cfg[KeyEmail] != "" {
				return errors.New("email only applies to Jira Cloud: Jira Server and Data Center take a personal access token")
			}
		default:
			return errors.New("deployment must be cloud or server")
		}
		if t := cfg[KeyIssueType]; t != "" && !jiraName.MatchString(t) {
			return errors.New("issue_type must be an issue type's name (100 characters at most)")
		}
		if t := cfg[KeyTransition]; t != "" && !jiraName.MatchString(t) {
			return errors.New("transition must be a transition's name or id (100 characters at most)")
		}
		if _, _, err := parseJiraPriority(cfg[KeyPriority]); err != nil {
			return err
		}
	}
	labels := TicketLabels(cfg[KeyLabels])
	if len(labels) > maxTicketLabels {
		return fmt.Errorf("labels: %d at most", maxTicketLabels)
	}
	for _, l := range labels {
		if c.Type == TypeJira && !jiraLabel.MatchString(l) {
			return errors.New("labels: a Jira label has no space and is 50 characters at most")
		}
		if !ticketLabel.MatchString(l) {
			return errors.New("labels: a label is 50 characters at most")
		}
	}
	switch cfg[KeyOnResolve] {
	case "", OnResolveClose, OnResolveComment:
	default:
		return errors.New("on_resolve must be close or comment")
	}
	switch cfg[KeyIncludeOutput] {
	case "", "true", "false":
	default:
		return errors.New("include_output must be true or false")
	}
	return nil
}

// TicketMarker is the line every issue of an incident carries, by which
// an issue whose creation's answer was lost is found again.
func TicketMarker(incidentID int64) string { return IncidentKey(incidentID) }

// ticketBlock is a part of an issue's text, rendered for each service:
// text is written by Croncrow, the values of fields and code come from
// the jobs (escaped), links are the server's pages.
type ticketBlock struct {
	kind         string // text, field, link, code
	label, value string
}

type ticketDoc struct {
	title  string
	blocks []ticketBlock
}

func (d *ticketDoc) text(s string) { d.blocks = append(d.blocks, ticketBlock{kind: "text", value: s}) }
func (d *ticketDoc) field(label, v string) {
	if v != "" {
		d.blocks = append(d.blocks, ticketBlock{kind: "field", label: label, value: truncate(oneLine(v), 300)})
	}
}

func (d *ticketDoc) link(label, v string) {
	if v != "" {
		d.blocks = append(d.blocks, ticketBlock{kind: "link", label: label, value: v})
	}
}

func (d *ticketDoc) code(v string, max int) {
	if v = strings.TrimSpace(v); v != "" {
		d.blocks = append(d.blocks, ticketBlock{kind: "code", value: truncate(v, max)})
	}
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// ticketText is the message's text without the lines that repeat links
// shown apart (and never an acknowledgement or snooze link: an issue may
// be read by anyone who can see the repository).
func ticketText(m Message) string {
	var out []string
	for _, l := range strings.Split(m.Text, "\n") {
		if strings.HasPrefix(l, "Acknowledge: ") || strings.HasPrefix(l, "Snooze ") || strings.HasPrefix(l, "Incident: ") || strings.HasPrefix(l, "Runbook: ") {
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// openDoc is the issue opened for an incident.
func openDoc(m Message, output string) ticketDoc {
	d := ticketDoc{title: truncate("[Croncrow] "+oneLine(m.Title), ticketTitleMax)}
	what := "a job failed"
	if m.Type == store.AlertMissed {
		what = "a job missed a run"
	}
	d.text("Croncrow opened this issue for an incident: " + what + ". It comments on it while the incident lasts, and follows its resolution.")
	d.field("Job", m.Job)
	d.field("Host", m.Hostname)
	d.field("Schedule", m.Schedule)
	d.field("Detected", m.Time.UTC().Format(time.RFC3339))
	if m.StartedAt != nil {
		d.field("Run started", m.StartedAt.UTC().Format(time.RFC3339))
	}
	d.field("Status", m.Status)
	if m.ExitCode != nil {
		d.field("Exit code", strconv.Itoa(*m.ExitCode))
	}
	d.link("Incident", m.IncidentURL)
	d.link("Job page", m.URL)
	d.link("Runbook", m.RunbookURL)
	d.code(ticketText(m), ticketTextMax)
	if output != "" {
		d.text("Last lines of the run's output (values that look like secrets are masked):")
		d.code(output, ticketOutputMax+10)
	}
	d.text("Croncrow incident key: " + TicketMarker(m.IncidentID))
	return d
}

// commentDoc is a comment about a message of an incident.
func commentDoc(m Message) ticketDoc {
	d := ticketDoc{}
	d.text(truncate(oneLine(m.Title), ticketTitleMax))
	d.code(ticketText(m), ticketTextMax)
	d.link("Incident", m.IncidentURL)
	return d
}

// resolveDoc is the comment of an incident's resolution.
func resolveDoc(m Message, closing bool) ticketDoc {
	d := ticketDoc{}
	s := "The incident is resolved in Croncrow."
	if closing {
		s += " Croncrow closes this issue."
	}
	d.text(s)
	d.link("Incident", m.IncidentURL)
	return d
}

// testDoc is the issue the test of a channel opens, and closes at once.
func testDoc(c *store.Channel, m Message) ticketDoc {
	d := ticketDoc{title: "[Croncrow test] Test ticket: you can delete it"}
	d.text("Croncrow created this issue to test the channel " + strconv.Quote(c.Name) + ", and closes it at once. Nothing is wrong.")
	d.link("Croncrow", m.URL)
	return d
}

// ticketMarkdown renders a document for GitHub and GitLab.
func ticketMarkdown(d ticketDoc) string {
	var b strings.Builder
	for _, bl := range d.blocks {
		switch bl.kind {
		case "text":
			b.WriteString(bl.value + "\n\n")
		case "field":
			b.WriteString("- **" + bl.label + ":** " + mdInline(bl.value) + "\n")
		case "link":
			b.WriteString("- **" + bl.label + ":** " + bl.value + "\n")
		case "code":
			fence := strings.Repeat("`", max(3, longestRun(bl.value, '`')+1))
			b.WriteString("\n" + fence + "text\n" + bl.value + "\n" + fence + "\n\n")
		}
	}
	return truncate(strings.TrimSpace(b.String()), ticketBodyMax)
}

// mdInline puts a value in inline code: nothing in it is a mention, a
// link or markup.
func mdInline(v string) string {
	ticks := strings.Repeat("`", longestRun(v, '`')+1)
	return ticks + " " + v + " " + ticks
}

func longestRun(s string, r rune) int {
	n, best := 0, 0
	for _, c := range s {
		if c == r {
			n++
			best = max(best, n)
		} else {
			n = 0
		}
	}
	return best
}

var (
	wikiEscaper = func() *strings.Replacer {
		var pairs []string
		for _, c := range `\*_?-+^~|[]{}!#()@` {
			pairs = append(pairs, string(c), `\`+string(c))
		}
		return strings.NewReplacer(pairs...)
	}()
	wikiURL = strings.NewReplacer("[", "%5B", "]", "%5D", "|", "%7C", " ", "%20")
)

// ticketWiki renders a document in the wiki markup of Jira Server and
// Data Center (REST API v2).
func ticketWiki(d ticketDoc) string {
	var b strings.Builder
	for _, bl := range d.blocks {
		switch bl.kind {
		case "text":
			b.WriteString(wikiEscaper.Replace(bl.value) + "\n\n")
		case "field":
			b.WriteString("* *" + bl.label + ":* " + wikiEscaper.Replace(bl.value) + "\n")
		case "link":
			b.WriteString("* *" + bl.label + ":* [" + wikiURL.Replace(bl.value) + "]\n")
		case "code":
			b.WriteString("\n{noformat}\n" + strings.ReplaceAll(bl.value, "{noformat}", "{ noformat}") + "\n{noformat}\n\n")
		}
	}
	return truncate(strings.TrimSpace(b.String()), ticketBodyMax)
}

// ticketADF renders a document in the Atlassian Document Format of Jira
// Cloud (REST API v3): every value is a text node, never markup.
func ticketADF(d ticketDoc) map[string]any {
	text := func(s string, marks ...map[string]any) map[string]any {
		n := map[string]any{"type": "text", "text": s}
		if len(marks) > 0 {
			n["marks"] = marks
		}
		return n
	}
	para := func(nodes ...map[string]any) map[string]any {
		return map[string]any{"type": "paragraph", "content": nodes}
	}
	strong := map[string]any{"type": "strong"}
	content := []map[string]any{}
	size := 0
	for _, bl := range d.blocks {
		size += len(bl.value)
		if size > ticketBodyMax {
			break
		}
		switch bl.kind {
		case "text":
			content = append(content, para(text(bl.value)))
		case "field":
			content = append(content, para(text(bl.label+": ", strong), text(bl.value, map[string]any{"type": "code"})))
		case "link":
			content = append(content, para(text(bl.label+": ", strong), text(bl.value, map[string]any{"type": "link", "attrs": map[string]string{"href": bl.value}})))
		case "code":
			content = append(content, map[string]any{"type": "codeBlock", "content": []map[string]any{text(bl.value)}})
		}
	}
	return map[string]any{"type": "doc", "version": 1, "content": content}
}

// outputExcerpt is the end of a run's output, its secret-looking values
// masked.
func outputExcerpt(out string) string {
	out = strings.TrimRight(strings.ToValidUTF8(out, "�"), "\n")
	lines := strings.Split(out, "\n")
	if len(lines) > ticketOutputRows {
		lines = lines[len(lines)-ticketOutputRows:]
	}
	out = redactcmd.Command(strings.Join(lines, "\n"))
	if utf8.RuneCountInString(out) > ticketOutputMax {
		r := []rune(out)
		out = "…" + string(r[len(r)-ticketOutputMax:])
	}
	return out
}

// ticketClient is the client of a ticket channel: public https addresses
// only, unless the service's CRONCROW_*_ALLOW_PRIVATE is set.
func (s *Sender) ticketClient(typ string) *http.Client {
	if s.TicketHTTP != nil {
		return s.TicketHTTP
	}
	private := s.TicketAllowPrivate[typ]
	s.ticketMu.Lock()
	defer s.ticketMu.Unlock()
	if s.ticketClients == nil {
		s.ticketClients = map[bool]*http.Client{}
	}
	if c := s.ticketClients[private]; c != nil {
		return c
	}
	c := netguard.Client(netguard.Policy{AllowPrivate: private}, 15*time.Second, nil)
	s.ticketClients[private] = c
	return c
}

// sendTicket follows an incident in an issue tracker: the incident's first
// message opens the issue (once), the next ones comment on it (at most
// MaxTicketComments, one per TicketCommentGap), and its resolution
// comments and closes it. A test message opens an issue and closes it.
// Other messages are left out.
func (s *Sender) sendTicket(ctx context.Context, c *store.Channel, m Message) error {
	api := s.ticketAPI(c)
	if m.Type == "test" {
		return s.testTicket(ctx, c, api, m)
	}
	if m.IncidentID == 0 || (!m.Resolve && m.Type != store.AlertFailure && m.Type != store.AlertMissed) {
		return nil
	}
	if s.Store == nil || c.ID == 0 {
		return &DeliveryError{Public: "delivery failed (tickets are not available)", Detail: errors.New("no store")}
	}
	target := ticketTarget(c.Type, c.Config)
	now := time.Now().UTC()
	if m.Resolve {
		return s.resolveTicket(ctx, c, api, m, target, now)
	}
	t, claimed, err := s.Store.ClaimTicket(ctx, m.IncidentID, c.ID, c.Type, target, now, ticketStale)
	if err != nil {
		return err
	}
	if claimed {
		return s.createTicket(ctx, c, api, m, t.State)
	}
	if t.State != store.TicketOpen || t.Target != target {
		return nil
	}
	ok, err := s.Store.ClaimTicketComment(ctx, m.IncidentID, c.ID, now, TicketCommentGap, MaxTicketComments)
	if err != nil || !ok {
		return err
	}
	return api.comment(ctx, t.Ref, commentDoc(m))
}

// createTicket opens the issue of a claimed ticket; one whose earlier
// creation may have gone through (prev unknown) is looked up first.
func (s *Sender) createTicket(ctx context.Context, c *store.Channel, api ticketAPI, m Message, prev string) error {
	var ref *ticketRef
	if prev == store.TicketUnknown {
		found, err := api.find(ctx, TicketMarker(m.IncidentID))
		if err != nil {
			_ = s.Store.TicketNotCreated(ctx, m.IncidentID, c.ID, store.TicketUnknown)
			return err
		}
		ref = found
	}
	if ref == nil {
		output := ""
		if c.Config[KeyIncludeOutput] == "true" && m.RunID != 0 {
			if r, err := s.Store.RunByID(ctx, m.RunID, true); err == nil && r.Output != nil {
				output = outputExcerpt(*r.Output)
			}
		}
		created, err := api.create(ctx, openDoc(m, output), m)
		if err != nil {
			state := store.TicketFailed
			var te *ticketError
			if errors.As(err, &te) && te.maybeDone {
				state = store.TicketUnknown
			}
			_ = s.Store.TicketNotCreated(ctx, m.IncidentID, c.ID, state)
			return err
		}
		ref = created
	}
	resolved, err := s.Store.TicketCreated(ctx, m.IncidentID, c.ID, ref.key, ref.ref, ref.url)
	if err != nil || !resolved {
		return err
	}
	// The incident closed while the issue was created.
	return s.finishTicket(ctx, c, api, m, ref.ref)
}

// resolveTicket comments on and closes the issue of an incident that was
// resolved.
func (s *Sender) resolveTicket(ctx context.Context, c *store.Channel, api ticketAPI, m Message, target string, now time.Time) error {
	t, closing, err := s.Store.ResolveTicket(ctx, m.IncidentID, c.ID, now)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil || t.Target != target {
		return err
	}
	if closing {
		return s.closeTicket(ctx, c, api, m, t.Ref)
	}
	if t.State != store.TicketUnknown || t.Resolved {
		return nil
	}
	found, err := api.find(ctx, TicketMarker(m.IncidentID))
	if err != nil || found == nil {
		return err
	}
	if _, err := s.Store.TicketCreated(ctx, m.IncidentID, c.ID, found.key, found.ref, found.url); err != nil {
		return err
	}
	return s.finishTicket(ctx, c, api, m, found.ref)
}

// finishTicket closes an issue recorded open after its incident closed.
func (s *Sender) finishTicket(ctx context.Context, c *store.Channel, api ticketAPI, m Message, ref string) error {
	if err := s.Store.TicketClosed(ctx, m.IncidentID, c.ID, time.Now().UTC()); err != nil {
		return err
	}
	return s.closeTicket(ctx, c, api, m, ref)
}

func (s *Sender) closeTicket(ctx context.Context, c *store.Channel, api ticketAPI, m Message, ref string) error {
	closing := c.Config[KeyOnResolve] != OnResolveComment
	if err := api.comment(ctx, ref, resolveDoc(m, closing)); err != nil {
		return err
	}
	if !closing {
		return nil
	}
	return api.close(ctx, ref)
}

// testTicket opens an issue clearly titled as a test, and closes it.
func (s *Sender) testTicket(ctx context.Context, c *store.Channel, api ticketAPI, m Message) error {
	ref, err := api.create(ctx, testDoc(c, m), m)
	if err != nil {
		return err
	}
	if err := api.close(ctx, ref.ref); err != nil {
		return &DeliveryError{Public: "the test issue " + ref.key + " was created but could not be closed: " + publicOf(err), Detail: err}
	}
	return nil
}

func publicOf(err error) string {
	var de *DeliveryError
	if errors.As(err, &de) {
		return strings.TrimPrefix(de.Public, "delivery failed ")
	}
	return "error"
}
