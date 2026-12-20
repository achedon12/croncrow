package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// Post-mortems: what a team writes after a resolved incident, one per
// incident, in Markdown, rendered by the interface only. Reading takes
// seeing the team of the incident's job; writing, and the follow-up
// actions, the editor role there; deleting, the team's admin role or
// being its author (still an editor). The audit log names the incident,
// never the text.

// maxPostmortemBody bounds a post-mortem's text, in bytes of UTF-8.
const maxPostmortemBody = 100 << 10

// maxPostmortemRequest bounds the body of a request that writes the
// text: the text, JSON escaped.
const maxPostmortemRequest = 640 << 10

// maxActionText bounds a follow-up action's text, in characters.
const maxActionText = 500

// postmortemTemplateRuns bounds the runs listed in a new post-mortem,
// and postmortemTemplateNotes the notes quoted.
const (
	postmortemTemplateRuns  = 50
	postmortemTemplateNotes = 100
)

type userRefDTO struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
}

type postmortemActionDTO struct {
	ID        int64       `json:"id"`
	Text      string      `json:"text"`
	Owner     *userRefDTO `json:"owner"`
	DueDate   *string     `json:"due_date"`
	Done      bool        `json:"done"`
	DoneAt    *time.Time  `json:"done_at"`
	DoneBy    *actorDTO   `json:"done_by"`
	CreatedAt time.Time   `json:"created_at"`
}

// postmortemDTO is a post-mortem in the list; the detail adds its text,
// actions and what the caller may do.
type postmortemDTO struct {
	ID            int64      `json:"id"`
	IncidentID    int64      `json:"incident_id"`
	IncidentTitle string     `json:"incident_title"`
	JobID         int64      `json:"job_id"`
	JobLabel      string     `json:"job_label"`
	JobType       string     `json:"job_type"`
	HostID        int64      `json:"host_id"`
	Hostname      string     `json:"hostname"`
	TeamID        int64      `json:"team_id"`
	Status        string     `json:"status"`
	Author        *actorDTO  `json:"author"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedBy     *actorDTO  `json:"updated_by"`
	UpdatedAt     time.Time  `json:"updated_at"`
	PublishedAt   *time.Time `json:"published_at"`
	ActionsTotal  int        `json:"actions_total"`
	ActionsOpen   int        `json:"actions_open"`
}

type postmortemDetailDTO struct {
	postmortemDTO
	Body    string                `json:"body"`
	Actions []postmortemActionDTO `json:"actions"`
	// Mine: the caller wrote it. CanEdit and CanDelete: what the caller
	// may do with it.
	Mine      bool `json:"mine"`
	CanEdit   bool `json:"can_edit"`
	CanDelete bool `json:"can_delete"`
}

func toPostmortem(p *store.Postmortem) postmortemDTO {
	return postmortemDTO{ID: p.ID, IncidentID: p.IncidentID, IncidentTitle: p.IncidentTitle, JobID: p.JobID, JobLabel: p.JobLabel(), JobType: p.JobType,
		HostID: p.HostID, Hostname: p.Hostname, TeamID: p.TeamID, Status: p.Status, Author: toActor(p.AuthorName), CreatedAt: p.CreatedAt,
		UpdatedBy: toActor(p.UpdatedByName), UpdatedAt: p.UpdatedAt, PublishedAt: p.PublishedAt, ActionsTotal: p.ActionsTotal, ActionsOpen: p.ActionsOpen}
}

func toAction(a *store.PostmortemAction) postmortemActionDTO {
	d := postmortemActionDTO{ID: a.ID, Text: a.Text, Done: a.DoneAt != nil, DoneAt: a.DoneAt, DoneBy: toActor(a.DoneByName), CreatedAt: a.CreatedAt}
	if a.OwnerID != nil {
		d.Owner = &userRefDTO{ID: *a.OwnerID, Email: a.OwnerEmail}
	}
	if a.DueDate != "" {
		due := a.DueDate
		d.DueDate = &due
	}
	return d
}

// postmortemPerms says what a caller may do with a post-mortem of team.
func postmortemPerms(c *caller, team int64, p *store.Postmortem) (mine, edit, del bool) {
	mine = c.userID != nil && p.AuthorID != nil && *c.userID == *p.AuthorID
	edit = c.can(team, store.TeamEditor)
	del = c.can(team, store.TeamAdmin) || mine && edit
	return mine, edit, del
}

// postmortemFor loads the post-mortem of the request's {id} and checks the
// caller's role in the team of its incident's job.
func (s *Server) postmortemFor(w http.ResponseWriter, r *http.Request, need string) (*store.Postmortem, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	p, err := s.Store.PostmortemByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "post-mortem not found")
		return nil, false
	}
	if !s.allow(w, r, p.TeamID, need, "post-mortem") {
		return nil, false
	}
	return p, true
}

// writePostmortem answers a post-mortem with its text and actions.
func (s *Server) writePostmortem(w http.ResponseWriter, r *http.Request, status int, id int64) {
	p, err := s.Store.PostmortemByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "post-mortem not found")
		return
	}
	actions, err := s.Store.PostmortemActions(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	d := postmortemDetailDTO{postmortemDTO: toPostmortem(p), Body: p.Body, Actions: make([]postmortemActionDTO, 0, len(actions))}
	d.Mine, d.CanEdit, d.CanDelete = postmortemPerms(c, p.TeamID, p)
	for i := range actions {
		d.Actions = append(d.Actions, toAction(&actions[i]))
	}
	writeJSON(w, status, d)
}

func (s *Server) listPostmortems(w http.ResponseWriter, r *http.Request) {
	limit, offset := page(r)
	q := r.URL.Query()
	f := store.PostmortemFilter{Status: q.Get("status"), Limit: limit, Offset: offset}
	switch f.Status {
	case "all":
		f.Status = ""
	case "", store.PostmortemDraft, store.PostmortemPublished:
	default:
		writeError(w, http.StatusBadRequest, "status must be all, draft or published")
		return
	}
	switch q.Get("open_actions") {
	case "", "false", "0":
	case "true", "1":
		f.OpenActions = true
	default:
		writeError(w, http.StatusBadRequest, "open_actions must be true or false")
		return
	}
	var ok bool
	if f.Scope, ok = s.teamParam(w, r); !ok {
		return
	}
	list, total, err := s.Store.Postmortems(r.Context(), f)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	items := make([]postmortemDTO, 0, len(list))
	for i := range list {
		items = append(items, toPostmortem(&list[i]))
	}
	writeJSON(w, http.StatusOK, paged[postmortemDTO]{Items: items, Total: total})
}

func (s *Server) getPostmortem(w http.ResponseWriter, r *http.Request) {
	if p, ok := s.postmortemFor(w, r, store.TeamViewer); ok {
		s.writePostmortem(w, r, http.StatusOK, p.ID)
	}
}

// createPostmortem starts the post-mortem of a resolved incident, as a
// draft filled in with what Croncrow knows of the incident.
func (s *Server) createPostmortem(w http.ResponseWriter, r *http.Request) {
	inc, ok := s.incidentFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	if inc.Status != store.IncidentResolved {
		writeError(w, http.StatusConflict, "only a resolved incident gets a post-mortem")
		return
	}
	body, err := s.postmortemTemplate(r, inc)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	uid, name := actor(r)
	p, err := s.Store.CreatePostmortem(r.Context(), inc.ID, uid, name, body, time.Now().UTC())
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "this incident has a post-mortem already")
		return
	}
	if err != nil {
		s.notFoundOr(w, r, err, "incident not found")
		return
	}
	auditTarget(r, "postmortem", p.ID, inc.Title)
	auditDetail(r, "of incident %d", inc.ID)
	s.writePostmortem(w, r, http.StatusCreated, p.ID)
}

// getPostmortemTemplate answers the facts a new post-mortem starts with,
// as of now, for an editor who wants them again.
func (s *Server) getPostmortemTemplate(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postmortemFor(w, r, store.TeamViewer)
	if !ok {
		return
	}
	inc, err := s.Store.IncidentByID(r.Context(), p.IncidentID)
	if err != nil {
		s.notFoundOr(w, r, err, "post-mortem not found")
		return
	}
	body, err := s.postmortemTemplate(r, inc)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"body": body})
}

// cleanPostmortemBody checks a post-mortem's text: required, at most
// maxPostmortemBody bytes, without control characters but newlines and
// tabs.
func cleanPostmortemBody(w http.ResponseWriter, v string) (string, bool) {
	if len(v) > maxPostmortemBody {
		writeError(w, http.StatusBadRequest, "a post-mortem is "+strconv.Itoa(maxPostmortemBody/1024)+" KB at most")
		return "", false
	}
	v, ok := cleanNote(w, v, true, maxPostmortemBody)
	if !ok {
		return "", false
	}
	if len(v) > maxPostmortemBody {
		writeError(w, http.StatusBadRequest, "a post-mortem is "+strconv.Itoa(maxPostmortemBody/1024)+" KB at most")
		return "", false
	}
	return v, true
}

func (s *Server) patchPostmortem(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postmortemFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	var body struct {
		Body   *string `json:"body"`
		Status *string `json:"status"`
	}
	if !readJSON(w, r, maxPostmortemRequest, &body) {
		return
	}
	if body.Body == nil && body.Status == nil {
		writeError(w, http.StatusBadRequest, "body or status is required")
		return
	}
	var change store.PostmortemChange
	if body.Body != nil {
		text, ok := cleanPostmortemBody(w, *body.Body)
		if !ok {
			return
		}
		change.Body = &text
		auditDetail(r, "text: %d characters", len([]rune(text)))
	}
	if body.Status != nil {
		if *body.Status != store.PostmortemDraft && *body.Status != store.PostmortemPublished {
			writeError(w, http.StatusBadRequest, "status must be draft or published")
			return
		}
		change.Status = body.Status
		if *body.Status != p.Status {
			auditDetail(r, "status: %s", *body.Status)
		}
	}
	uid, name := actor(r)
	if err := s.Store.UpdatePostmortem(r.Context(), p.ID, change, uid, name, time.Now().UTC()); err != nil {
		s.notFoundOr(w, r, err, "post-mortem not found")
		return
	}
	auditTarget(r, "postmortem", p.ID, p.IncidentTitle)
	s.writePostmortem(w, r, http.StatusOK, p.ID)
}

func (s *Server) deletePostmortem(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postmortemFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if _, _, del := postmortemPerms(c, p.TeamID, p); !del {
		writeError(w, http.StatusForbidden, "only its author or an administrator of the team can delete a post-mortem")
		return
	}
	if err := s.Store.DeletePostmortem(r.Context(), p.ID); err != nil {
		s.notFoundOr(w, r, err, "post-mortem not found")
		return
	}
	auditTarget(r, "postmortem", p.ID, p.IncidentTitle)
	auditDetail(r, "of incident %d, written by %s", p.IncidentID, p.AuthorName)
	w.WriteHeader(http.StatusNoContent)
}

// exportPostmortem downloads a post-mortem as a Markdown file, its
// follow-up actions as a task list at the end.
func (s *Server) exportPostmortem(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postmortemFor(w, r, store.TeamViewer)
	if !ok {
		return
	}
	actions, err := s.Store.PostmortemActions(r.Context(), p.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="croncrow-postmortem-%d.md"`, p.IncidentID))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(postmortemMarkdown(p, actions)))
}

// postmortemMarkdown is the exported file: the text, then the actions.
func postmortemMarkdown(p *store.Postmortem, actions []store.PostmortemAction) string {
	var b strings.Builder
	b.WriteString(strings.TrimRight(p.Body, "\n"))
	b.WriteString("\n\n## Follow-up actions\n\n")
	if len(actions) == 0 {
		b.WriteString("None.\n")
	}
	for _, a := range actions {
		box := "[ ]"
		if a.DoneAt != nil {
			box = "[x]"
		}
		b.WriteString("- " + box + " " + mdEscape(a.Text))
		var extra []string
		if a.OwnerEmail != "" {
			extra = append(extra, "owner: "+mdEscape(a.OwnerEmail))
		}
		if a.DueDate != "" {
			extra = append(extra, "due "+a.DueDate)
		}
		if a.DoneAt != nil {
			done := "done " + a.DoneAt.Format(time.DateOnly)
			if a.DoneByName != "" {
				done += " by " + mdEscape(a.DoneByName)
			}
			extra = append(extra, done)
		}
		if len(extra) > 0 {
			b.WriteString(" (" + strings.Join(extra, ", ") + ")")
		}
		b.WriteString("\n")
	}
	status := "Draft"
	if p.Status == store.PostmortemPublished {
		status = "Published"
	}
	fmt.Fprintf(&b, "\n---\n\n%s, last changed %s", status, p.UpdatedAt.Format(mdTime))
	if p.UpdatedByName != "" {
		b.WriteString(" by " + mdEscape(p.UpdatedByName))
	}
	b.WriteString(".\n")
	return b.String()
}

// --- follow-up actions ----------------------------------------------------------

// actionInput is the body of a request that writes an action. OwnerID and
// DueDate are raw to tell null (clear it) from absent (keep it).
type actionInput struct {
	Text    *string         `json:"text"`
	OwnerID json.RawMessage `json:"owner_id"`
	DueDate json.RawMessage `json:"due_date"`
	Done    *bool           `json:"done"`
}

// cleanActionText checks an action's text: 1 to maxActionText
// characters on one line.
func cleanActionText(w http.ResponseWriter, v string) (string, bool) {
	v = strings.TrimSpace(strings.ToValidUTF8(v, "�"))
	if v == "" || len([]rune(v)) > maxActionText {
		writeError(w, http.StatusBadRequest, "text is 1 to "+strconv.Itoa(maxActionText)+" characters")
		return "", false
	}
	for _, c := range v {
		if c < 0x20 || c == 0x7f || (c >= 0x202A && c <= 0x202E) || (c >= 0x2066 && c <= 0x2069) {
			writeError(w, http.StatusBadRequest, "text is one line, without control characters")
			return "", false
		}
	}
	return v, true
}

// applyActionInput sets the fields of in onto a, checked: the owner must
// be a member of the team (or the calling server administrator), the due date a
// day between 2000 and 2199.
func (s *Server) applyActionInput(w http.ResponseWriter, r *http.Request, team int64, in actionInput, a *store.PostmortemAction) bool {
	if in.Text != nil {
		text, ok := cleanActionText(w, *in.Text)
		if !ok {
			return false
		}
		a.Text = text
	}
	if len(in.OwnerID) > 0 {
		var owner *int64
		if err := json.Unmarshal(in.OwnerID, &owner); err != nil {
			writeError(w, http.StatusBadRequest, "owner_id must be an account id or null")
			return false
		}
		if owner != nil && !s.mayOwnAction(w, r, team, *owner) {
			return false
		}
		a.OwnerID = owner
	}
	if len(in.DueDate) > 0 {
		var due *string
		if err := json.Unmarshal(in.DueDate, &due); err != nil {
			writeError(w, http.StatusBadRequest, "due_date must be YYYY-MM-DD or null")
			return false
		}
		a.DueDate = ""
		if due != nil && *due != "" {
			d, err := time.Parse(time.DateOnly, *due)
			if err != nil || d.Year() < 2000 || d.Year() > 2199 {
				writeError(w, http.StatusBadRequest, "due_date must be YYYY-MM-DD or null")
				return false
			}
			a.DueDate = d.Format(time.DateOnly)
		}
	}
	return true
}

// mayOwnAction checks an action's owner: a member of the team, or the
// caller themselves when they are a server administrator. Anyone else,
// a server administrator outside the team included, is refused exactly
// like an account that does not exist, so ids cannot be probed.
func (s *Server) mayOwnAction(w http.ResponseWriter, r *http.Request, team, userID int64) bool {
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	if c.admin && c.userID != nil && *c.userID == userID {
		return true
	}
	roles, err := s.Store.UserTeamRoles(r.Context(), userID)
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	if roles[team] == "" {
		writeError(w, http.StatusBadRequest, "owner_id must be a member of the team")
		return false
	}
	return true
}

func (s *Server) addPostmortemAction(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postmortemFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	var in actionInput
	if !readJSON(w, r, 16<<10, &in) {
		return
	}
	if in.Text == nil {
		writeError(w, http.StatusBadRequest, "text is required")
		return
	}
	a := store.PostmortemAction{PostmortemID: p.ID}
	if !s.applyActionInput(w, r, p.TeamID, in, &a) {
		return
	}
	uid, name := actor(r)
	now := time.Now().UTC()
	err := s.Store.AddPostmortemAction(r.Context(), &a, uid, name, now)
	if errors.Is(err, store.ErrTooManyActions) {
		writeError(w, http.StatusConflict, "this post-mortem has "+strconv.Itoa(store.MaxPostmortemActions)+" actions, the most it can have")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if in.Done != nil && *in.Done {
		if err := s.Store.UpdatePostmortemAction(r.Context(), &a, true, uid, name, now); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	auditTarget(r, "postmortem", p.ID, p.IncidentTitle)
	auditDetail(r, "action %d added", a.ID)
	s.writePostmortem(w, r, http.StatusCreated, p.ID)
}

// actionFor loads the post-mortem of the request's {id}, with the
// caller's role checked, and its action {action}.
func (s *Server) actionFor(w http.ResponseWriter, r *http.Request) (*store.Postmortem, *store.PostmortemAction, bool) {
	p, ok := s.postmortemFor(w, r, store.TeamEditor)
	if !ok {
		return nil, nil, false
	}
	id, ok := pathInt(w, r, "action")
	if !ok {
		return nil, nil, false
	}
	a, err := s.Store.PostmortemActionByID(r.Context(), p.ID, id)
	if err != nil {
		s.notFoundOr(w, r, err, "action not found")
		return nil, nil, false
	}
	return p, a, true
}

func (s *Server) patchPostmortemAction(w http.ResponseWriter, r *http.Request) {
	p, a, ok := s.actionFor(w, r)
	if !ok {
		return
	}
	var in actionInput
	if !readJSON(w, r, 16<<10, &in) {
		return
	}
	if !s.applyActionInput(w, r, p.TeamID, in, a) {
		return
	}
	done := a.DoneAt != nil
	switch {
	case in.Done != nil && *in.Done && !done:
		auditDetail(r, "action %d done", a.ID)
	case in.Done != nil && !*in.Done && done:
		auditDetail(r, "action %d open again", a.ID)
	default:
		auditDetail(r, "action %d changed", a.ID)
	}
	if in.Done != nil {
		done = *in.Done
	}
	uid, name := actor(r)
	if err := s.Store.UpdatePostmortemAction(r.Context(), a, done, uid, name, time.Now().UTC()); err != nil {
		s.notFoundOr(w, r, err, "action not found")
		return
	}
	auditTarget(r, "postmortem", p.ID, p.IncidentTitle)
	s.writePostmortem(w, r, http.StatusOK, p.ID)
}

func (s *Server) deletePostmortemAction(w http.ResponseWriter, r *http.Request) {
	p, a, ok := s.actionFor(w, r)
	if !ok {
		return
	}
	uid, name := actor(r)
	if err := s.Store.DeletePostmortemAction(r.Context(), p.ID, a.ID, uid, name, time.Now().UTC()); err != nil {
		s.notFoundOr(w, r, err, "action not found")
		return
	}
	auditTarget(r, "postmortem", p.ID, p.IncidentTitle)
	auditDetail(r, "action %d deleted", a.ID)
	w.WriteHeader(http.StatusNoContent)
}

// --- the facts a post-mortem starts with -------------------------------------

// mdTime is how times are written in a post-mortem.
const mdTime = "2006-01-02 15:04 UTC"

// mdEscape makes a value from elsewhere (a job's command, a hostname, a
// channel's name…) plain text in Markdown, on one line.
func mdEscape(v string) string {
	var b strings.Builder
	for _, c := range v {
		switch {
		case c == '\n' || c == '\r' || c == '\t':
			b.WriteByte(' ')
		case c < 0x20 || c == 0x7f:
		case strings.ContainsRune("\\`*_[]<>|#~!", c):
			b.WriteByte('\\')
			b.WriteRune(c)
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

// mdDuration writes a duration in days, hours and minutes (seconds under
// a minute).
func mdDuration(d time.Duration) string {
	if d < time.Minute {
		return strconv.Itoa(int(d.Seconds())) + " s"
	}
	days, hours, mins := int(d/(24*time.Hour)), int(d%(24*time.Hour)/time.Hour), int(d%time.Hour/time.Minute)
	var parts []string
	if days > 0 {
		parts = append(parts, strconv.Itoa(days)+" d")
	}
	if hours > 0 {
		parts = append(parts, strconv.Itoa(hours)+" h")
	}
	if mins > 0 && days == 0 {
		parts = append(parts, strconv.Itoa(mins)+" min")
	}
	return strings.Join(parts, " ")
}

// mdRunDuration writes a run's duration.
func mdRunDuration(ms *int64) string {
	if ms == nil {
		return "–"
	}
	if *ms < 60_000 {
		return strconv.FormatFloat(float64(*ms)/1000, 'f', 1, 64) + " s"
	}
	return mdDuration(time.Duration(*ms) * time.Millisecond)
}

// mdQuote quotes a note's Markdown, each line.
func mdQuote(v string) string {
	lines := strings.Split(strings.TrimRight(v, "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight("> "+l, " ")
	}
	return strings.Join(lines, "\n")
}

func mdActor(name string) string {
	a := toActor(name)
	if a == nil {
		return ""
	}
	if a.Kind == "link" {
		return "the link sent to " + mdEscape(a.Name)
	}
	return mdEscape(a.Name)
}

// postmortemTemplate writes what Croncrow knows of an incident, for its
// post-mortem: the summary, the timeline, the runs, the alerts and
// channels, the notes, then headings for the team to fill. Never a
// secret nor a run's output.
func (s *Server) postmortemTemplate(r *http.Request, inc *store.Incident) (string, error) {
	ctx := r.Context()
	base := strings.TrimRight(s.baseURL(r), "/")
	jobURL := base + "/jobs/" + strconv.FormatInt(inc.JobID, 10)
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	line("# Post-mortem: %s", mdEscape(inc.Title))
	line("")
	line("- **Job:** [%s](%s)", mdEscape(inc.JobLabel()), jobURL)
	if inc.JobType != store.JobPush && inc.Hostname != "" {
		line("- **Host:** %s", mdEscape(inc.Hostname))
	}
	if team, err := s.Store.TeamByID(ctx, inc.TeamID); err == nil {
		line("- **Team:** %s", mdEscape(team.Name))
	}
	line("- **Opened:** %s", inc.OpenedAt.Format(mdTime))
	if inc.AcknowledgedAt != nil {
		by := ""
		if a := mdActor(inc.AcknowledgedName); a != "" {
			by = " by " + a
		}
		line("- **Acknowledged:** %s%s", inc.AcknowledgedAt.Format(mdTime), by)
	}
	if inc.ResolvedAt != nil {
		by := ", the job ran fine again"
		if a := mdActor(inc.ResolvedName); a != "" {
			by = " by " + a
		}
		line("- **Resolved:** %s%s", inc.ResolvedAt.Format(mdTime), by)
		line("- **Duration:** %s", mdDuration(inc.ResolvedAt.Sub(inc.OpenedAt)))
	}
	line("- **Failures:** %d, **missed runs:** %d", inc.Failures, inc.Missed)
	has, err := s.Store.JobsWithRunbook(ctx, []int64{inc.JobID})
	if err != nil {
		return "", err
	}
	if has[inc.JobID] {
		line("- **Runbook:** [the job's runbook](%s#runbook)", jobURL)
	}

	line("")
	line("## Summary")
	line("")
	line("_What happened, who and what it affected._")

	events, err := s.Store.IncidentEvents(ctx, inc.ID)
	if err != nil {
		return "", err
	}
	line("")
	line("## Timeline")
	line("")
	var runIDs []int64
	seen := map[int64]bool{}
	for _, e := range events {
		text := e.Kind
		switch e.Kind {
		case store.EventOpened:
			text = "Opened"
			if e.Text != "" {
				text += " (" + mdEscape(e.Text) + ")"
			}
		case store.EventFailure:
			text = "Failed again"
		case store.EventMissed:
			text = "Missed a run"
		case store.EventAcknowledged:
			text = "Acknowledged"
		case store.EventEscalated:
			text = "Escalated"
		case store.EventSnoozed:
			text = "Snoozed"
		case store.EventResolved:
			text = "Resolved"
		case store.EventRecovered:
			text = "Recovered: the job ran fine again"
		case store.EventNote:
			text = "Note"
		}
		if a := mdActor(e.Actor); a != "" {
			text += " by " + a
		}
		if e.Kind != store.EventOpened && e.Text != "" {
			t := []rune(e.Text)
			if len(t) > 300 {
				t = append(t[:300], '…')
			}
			text += ": " + mdEscape(string(t))
		}
		if e.RunID != nil {
			text += fmt.Sprintf(" ([run %d](%s?run=%d))", *e.RunID, jobURL, *e.RunID)
			if !seen[*e.RunID] && len(runIDs) < postmortemTemplateRuns {
				seen[*e.RunID] = true
				runIDs = append(runIDs, *e.RunID)
			}
		}
		line("- %s: %s", e.At.Format(mdTime), text)
	}

	var runs []*store.Run
	for _, id := range runIDs {
		run, err := s.Store.RunByID(ctx, id, false)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return "", err
		}
		runs = append(runs, run)
	}
	if len(runs) > 0 {
		line("")
		line("## Runs")
		line("")
		line("| Run | Status | Exit code | Duration | Started |")
		line("| --- | --- | --- | --- | --- |")
		for _, run := range runs {
			code := "–"
			if run.ExitCode != nil {
				code = strconv.Itoa(*run.ExitCode)
			}
			line("| [%d](%s?run=%d) | %s | %s | %s | %s |", run.ID, jobURL, run.ID, mdEscape(run.Status), code, mdRunDuration(run.DurationMs), run.StartedAt.Format(mdTime))
		}
	}

	alerts, err := s.Store.IncidentAlerts(ctx, inc.ID)
	if err != nil {
		return "", err
	}
	channels, err := s.Store.IncidentChannels(ctx, inc.ID)
	if err != nil {
		return "", err
	}
	if len(alerts) > 0 || len(channels) > 0 {
		line("")
		line("## Alerts sent")
		line("")
		for _, a := range alerts {
			silenced := ""
			if a.Silenced {
				silenced = " (silenced: not sent)"
			}
			line("- %s: %s, %s%s", a.CreatedAt.Format(mdTime), mdEscape(a.Type), mdEscape(a.Title), silenced)
		}
		if len(channels) > 0 {
			names := make([]string, len(channels))
			for i, c := range channels {
				names[i] = mdEscape(c)
			}
			line("")
			line("Channels notified: %s.", strings.Join(names, ", "))
		}
	}

	notes, err := s.Store.Notes(ctx, store.NoteIncident, inc.ID)
	if err != nil {
		return "", err
	}
	type onRun struct {
		run  int64
		note store.Note
	}
	all := make([]onRun, 0, len(notes))
	for _, n := range notes {
		all = append(all, onRun{note: n})
	}
	for _, run := range runs {
		list, err := s.Store.Notes(ctx, store.NoteRun, run.ID)
		if err != nil {
			return "", err
		}
		for _, n := range list {
			all = append(all, onRun{run: run.ID, note: n})
		}
	}
	if len(all) > postmortemTemplateNotes {
		all = all[:postmortemTemplateNotes]
	}
	if len(all) > 0 {
		line("")
		line("## Notes")
		for _, n := range all {
			where := "on the incident"
			if n.run != 0 {
				where = fmt.Sprintf("on [run %d](%s?run=%d)", n.run, jobURL, n.run)
			}
			author := mdActor(n.note.Author)
			if author == "" {
				author = "someone"
			}
			line("")
			line("**%s**, %s, %s:", author, n.note.CreatedAt.Format(mdTime), where)
			line("")
			line("%s", mdQuote(n.note.Body))
		}
	}

	line("")
	line("## Root cause")
	line("")
	line("_Why it happened._")
	line("")
	line("## What went well, what did not")
	line("")
	line("## Lessons learned")

	out := b.String()
	if len(out) > maxPostmortemBody {
		cut := out[:maxPostmortemBody-200]
		cut = cut[:strings.LastIndexByte(cut, '\n')+1]
		out = cut + "\n_Cut: the incident holds more than a post-mortem can._\n"
	}
	return out, nil
}
