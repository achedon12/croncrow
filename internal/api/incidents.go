package api

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/store"
)

// maxNoteLength bounds the note given when resolving an incident.
const maxNoteLength = 2000

type incidentDTO struct {
	ID             int64      `json:"id"`
	JobID          int64      `json:"job_id"`
	HostID         int64      `json:"host_id"`
	Hostname       string     `json:"hostname"`
	JobLabel       string     `json:"job_label"`
	JobType        string     `json:"job_type"`
	Push           bool       `json:"push"`
	GitHub         bool       `json:"github,omitempty"`
	GitLab         bool       `json:"gitlab,omitempty"`
	Gitea          bool       `json:"gitea,omitempty"`
	Kind           string     `json:"kind"`
	Status         string     `json:"status"`
	Title          string     `json:"title"`
	Failures       int        `json:"failures"`
	Missed         int        `json:"missed"`
	OpenedAt       time.Time  `json:"opened_at"`
	LastEventAt    time.Time  `json:"last_event_at"`
	AcknowledgedAt *time.Time `json:"acknowledged_at"`
	AcknowledgedBy *actorDTO  `json:"acknowledged_by"`
	ResolvedAt     *time.Time `json:"resolved_at"`
	ResolvedBy     *actorDTO  `json:"resolved_by"`
	Tags           []string   `json:"tags"`
	Events         []eventDTO `json:"events,omitempty"`
	// Notes: what people wrote about the incident (incident detail).
	Notes  []noteDTO `json:"notes,omitempty"`
	TeamID int64     `json:"team_id"`
	// Owner: who answers for the incident's job (incident detail).
	Owner *store.Owner `json:"owner,omitempty"`
	// HasRunbook: the incident's job has a runbook (its own or a tag's).
	HasRunbook bool `json:"has_runbook"`
	// Tickets: the issues ticket channels opened for it (incident detail).
	Tickets []ticketDTO `json:"tickets,omitempty"`
	// PostmortemID: its post-mortem (incident detail, 1.0.0).
	PostmortemID *int64 `json:"postmortem_id,omitempty"`
}

// ticketDTO is an issue a ticket channel opened for an incident.
type ticketDTO struct {
	ChannelID   int64      `json:"channel_id"`
	ChannelName string     `json:"channel_name"`
	Service     string     `json:"service"`
	State       string     `json:"state"`
	Key         string     `json:"key"`
	URL         string     `json:"url"`
	Comments    int        `json:"comments"`
	CreatedAt   time.Time  `json:"created_at"`
	ClosedAt    *time.Time `json:"closed_at"`
}

// ticketURL keeps the page of an issue only when it is an http(s) URL:
// it comes from the service's answer, and the interface links to it.
func ticketURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(raw) > 2048 {
		return ""
	}
	return raw
}

// actorDTO is who did something: an account (by its email), or the
// acknowledgement link sent to a channel (by the channel's name).
type actorDTO struct {
	Kind string `json:"kind"` // "user" or "link"
	Name string `json:"name"`
}

type eventDTO struct {
	ID    int64     `json:"id"`
	At    time.Time `json:"at"`
	Kind  string    `json:"kind"`
	RunID *int64    `json:"run_id"`
	Actor *actorDTO `json:"actor"`
	Text  string    `json:"text"`
}

// linkActor is how an acknowledgement link is named as an actor.
const linkActor = "link:"

func toActor(name string) *actorDTO {
	if name == "" {
		return nil
	}
	if ch, ok := strings.CutPrefix(name, linkActor); ok {
		return &actorDTO{Kind: "link", Name: ch}
	}
	return &actorDTO{Kind: "user", Name: name}
}

func toIncident(i *store.Incident) incidentDTO {
	d := incidentDTO{
		ID: i.ID, JobID: i.JobID, HostID: i.HostID, Hostname: i.Hostname, JobLabel: i.JobLabel(), JobType: i.JobType,
		Push: i.JobType == store.JobPush, GitHub: i.JobType == store.JobGitHub, GitLab: i.JobType == store.JobGitLab, Gitea: i.JobType == store.JobGitea, Kind: i.Kind, Status: i.Status, Title: i.Title, Failures: i.Failures, Missed: i.Missed,
		OpenedAt: i.OpenedAt, LastEventAt: i.LastEventAt, AcknowledgedAt: i.AcknowledgedAt, AcknowledgedBy: toActor(i.AcknowledgedName),
		ResolvedAt: i.ResolvedAt, ResolvedBy: toActor(i.ResolvedName), Tags: i.EffectiveTags(), TeamID: i.TeamID,
	}
	if d.Tags == nil {
		d.Tags = []string{}
	}
	return d
}

func (s *Server) listIncidents(w http.ResponseWriter, r *http.Request) {
	limit, offset := page(r)
	q := r.URL.Query()
	f := store.IncidentFilter{Status: q.Get("status"), Q: q.Get("q"), Limit: limit, Offset: offset}
	switch f.Status {
	case "all":
		f.Status = ""
	case "", "active", store.IncidentOpen, store.IncidentAcknowledged, store.IncidentResolved:
	default:
		writeError(w, http.StatusBadRequest, "status must be all, active, open, acknowledged or resolved")
		return
	}
	if len(f.Q) > 200 {
		writeError(w, http.StatusBadRequest, "search too long")
		return
	}
	tag, ok := queryTag(w, r)
	if !ok {
		return
	}
	f.Tag = tag
	for _, p := range []struct {
		name string
		dest *int64
	}{{"host", &f.HostID}, {"job", &f.JobID}} {
		if v := q.Get(p.name); v != "" {
			id, err := strconv.ParseInt(v, 10, 64)
			if err != nil || id <= 0 {
				writeError(w, http.StatusBadRequest, p.name+" must be an id")
				return
			}
			*p.dest = id
		}
	}
	if f.Scope, ok = s.teamParam(w, r); !ok {
		return
	}
	list, total, err := s.Store.Incidents(r.Context(), f)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	items := make([]incidentDTO, 0, len(list))
	ids := make([]int64, 0, len(list))
	for i := range list {
		items = append(items, toIncident(&list[i]))
		ids = append(ids, list[i].JobID)
	}
	has, err := s.Store.JobsWithRunbook(r.Context(), ids)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for i := range items {
		items[i].HasRunbook = has[items[i].JobID]
	}
	writeJSON(w, http.StatusOK, paged[incidentDTO]{Items: items, Total: total})
}

// loadIncident loads the incident of the request's {id}, if the caller's
// role in its job's team is at least need.
func (s *Server) loadIncident(w http.ResponseWriter, r *http.Request, need string) *store.Incident {
	inc, ok := s.incidentFor(w, r, need)
	if !ok {
		return nil
	}
	return inc
}

func (s *Server) writeIncident(w http.ResponseWriter, r *http.Request, id int64) {
	inc, err := s.Store.IncidentByID(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	events, err := s.Store.IncidentEvents(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	d := toIncident(inc)
	has, err := s.Store.JobsWithRunbook(r.Context(), []int64{inc.JobID})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	d.HasRunbook = has[inc.JobID]
	if j, err := s.Store.JobByID(r.Context(), inc.JobID); err == nil {
		if o, err := s.Store.OwnerOf(r.Context(), j); err == nil && !o.IsZero() && s.ownerVisible(r, o) {
			d.Owner = &o
		}
	}
	if d.Notes, err = s.noteList(r, store.NoteIncident, inc.ID, inc.TeamID); err != nil {
		s.internalError(w, r, err)
		return
	}
	d.Events = make([]eventDTO, 0, len(events))
	for _, e := range events {
		d.Events = append(d.Events, eventDTO{ID: e.ID, At: e.At, Kind: e.Kind, RunID: e.RunID, Actor: toActor(e.Actor), Text: e.Text})
	}
	if pm, err := s.Store.PostmortemOfIncident(r.Context(), inc.ID); err != nil {
		s.internalError(w, r, err)
		return
	} else if pm != 0 {
		d.PostmortemID = &pm
	}
	tickets, err := s.Store.IncidentTickets(r.Context(), inc.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for _, t := range tickets {
		d.Tickets = append(d.Tickets, ticketDTO{ChannelID: t.ChannelID, ChannelName: t.ChannelName, Service: t.Service, State: t.State,
			Key: t.Key, URL: ticketURL(t.URL), Comments: t.Comments, CreatedAt: t.CreatedAt, ClosedAt: t.ClosedAt})
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) getIncident(w http.ResponseWriter, r *http.Request) {
	if inc := s.loadIncident(w, r, store.TeamViewer); inc != nil {
		s.writeIncident(w, r, inc.ID)
	}
}

func (s *Server) ackIncident(w http.ResponseWriter, r *http.Request) {
	inc := s.loadIncident(w, r, store.TeamEditor)
	if inc == nil {
		return
	}
	uid, name := actor(r)
	err := s.Store.AcknowledgeIncident(r.Context(), inc.ID, uid, name, time.Now().UTC())
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "this incident is not open")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "incident", inc.ID, inc.Title)
	s.writeIncident(w, r, inc.ID)
}

func (s *Server) resolveIncident(w http.ResponseWriter, r *http.Request) {
	inc := s.loadIncident(w, r, store.TeamEditor)
	if inc == nil {
		return
	}
	var body struct {
		Note string `json:"note"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, 8192, &body) {
		return
	}
	note, ok := cleanNote(w, body.Note, false, maxNoteLength)
	if !ok {
		return
	}
	u := sessionFrom(r.Context()).user
	err := s.Store.ResolveIncident(r.Context(), inc.ID, &u.ID, u.Email, note, time.Now().UTC())
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "this incident is resolved already")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.Monitor.IncidentClosed(context.WithoutCancel(r.Context()), inc.ID)
	auditTarget(r, "incident", inc.ID, inc.Title)
	s.writeIncident(w, r, inc.ID)
}

// cleanNote trims a note and checks it: 1 to maxLen characters (or empty
// when not required), without control characters but newlines and tabs.
func cleanNote(w http.ResponseWriter, v string, required bool, maxLen int) (string, bool) {
	v = strings.TrimSpace(strings.ToValidUTF8(v, "�"))
	v = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r < 0x20 || r == 0x7f || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
			return -1
		}
		return r
	}, strings.ReplaceAll(v, "\r\n", "\n"))
	if required && v == "" {
		writeError(w, http.StatusBadRequest, "text is required")
		return "", false
	}
	if len([]rune(v)) > maxLen {
		writeError(w, http.StatusBadRequest, "a note is "+strconv.Itoa(maxLen)+" characters at most")
		return "", false
	}
	return v, true
}

// --- acknowledgement links --------------------------------------------------

// ackTokenFormat matches the tokens of acknowledgement links.
var ackTokenFormat = regexp.MustCompile(`^[A-Za-z0-9_-]{32}$`)

var ackBody = template.Must(template.New("ack").Parse(`<h1>{{.Heading}}</h1>
{{if .Incident}}<div class="panel"><div class="banner"><span class="dot {{.Dot}}"></span><span>{{.Incident}}</span></div>
<dl><dt>{{.StatusLabel}}</dt><dd>{{.Status}}</dd><dt>{{.SinceLabel}}</dt><dd>{{.Since}} UTC</dd>
<dt>{{.FailuresLabel}}</dt><dd>{{.Failures}}</dd><dt>{{.MissedLabel}}</dt><dd>{{.Missed}}</dd></dl>
{{if .Form}}<form method="post" action=""><p>{{.Lead}}</p><button type="submit">{{.Button}}</button></form>{{end}}
</div>{{end}}
{{if .Message}}<p>{{.Message}}</p>{{end}}
{{if .Link}}<p><a href="{{.Link}}">{{.LinkLabel}}</a></p>{{end}}`))

type ackView struct {
	Heading, Incident, Dot, StatusLabel, Status, SinceLabel, Since, FailuresLabel, MissedLabel string
	Failures, Missed                                                                           int
	Form                                                                                       bool
	Lead, Button, Message, Link, LinkLabel                                                     string
}

// linkWords returns the heading, lead and button of the page of a link
// with action.
func linkWords(lang, action string) (heading, lead, button string) {
	if _, ok := store.SnoozeFor[action]; ok {
		d := tr(lang, "dur."+strings.TrimPrefix(action, "snooze_"))
		return tr(lang, "snooze.title"), tr(lang, "snooze.lead", "d", d), tr(lang, "snooze.button", "d", d)
	}
	return tr(lang, "ack.title"), tr(lang, "ack.lead"), tr(lang, "ack.button")
}

func (s *Server) renderAck(w http.ResponseWriter, r *http.Request, status int, action string, inc *store.Incident, form bool, message string) {
	lang := publicLang(r)
	heading, lead, button := linkWords(lang, action)
	v := ackView{Heading: heading, Message: message}
	if inc != nil {
		v.Incident = inc.Title
		v.Dot = map[string]string{store.IncidentOpen: "failing", store.IncidentAcknowledged: "missed", store.IncidentResolved: "ok"}[inc.Status]
		v.StatusLabel, v.Status = tr(lang, "ack.status"), tr(lang, "status."+inc.Status)
		v.SinceLabel, v.Since = tr(lang, "ack.since"), inc.OpenedAt.Format("2006-01-02 15:04")
		v.FailuresLabel, v.Failures = tr(lang, "ack.failures"), inc.Failures
		v.MissedLabel, v.Missed = tr(lang, "ack.missed"), inc.Missed
		v.Form, v.Lead, v.Button = form, lead, button
		v.Link, v.LinkLabel = "/incidents/"+strconv.FormatInt(inc.ID, 10), tr(lang, "ack.open")
	}
	var b bytes.Buffer
	if err := ackBody.Execute(&b, v); err != nil {
		s.Log.Error("ack page", "err", err)
	}
	w.Header().Set("Cache-Control", "no-store")
	// The form posts to the page itself: the browser must send its
	// origin, which it does not under no-referrer.
	writePublicPage(w, status, lang, heading, template.HTML(b.String()), "same-origin")
}

// linkAction reports whether a link's action is one this server knows.
func linkAction(action string) bool {
	_, snooze := store.SnoozeFor[action]
	return snooze || action == store.LinkAck
}

// linkCovers reports whether the channel a link was sent to still covers
// the team of its incident: a link sent before the job moved to another
// team, or to a channel deleted since, does nothing. The links made
// before 1.0.0 do not name their channel.
func (s *Server) linkCovers(ctx context.Context, t *store.AckToken, inc *store.Incident) bool {
	if t.ChannelID == nil {
		return true
	}
	c, err := s.Store.ChannelByID(ctx, *t.ChannelID)
	return err == nil && c.ForTeam(&inc.TeamID)
}

// linkUsedMessage says why a link that was used does nothing more.
func linkUsedMessage(lang string, t *store.AckToken) string {
	if t.SiblingUsed {
		return tr(lang, "ack.spent")
	}
	return tr(lang, "ack.used")
}

// ackPage shows what an acknowledgement or snooze link is about, with a
// button: a GET never changes anything (mail scanners open links).
func (s *Server) ackPage(w http.ResponseWriter, r *http.Request) {
	lang := publicLang(r)
	if ok, wait := s.ackLimiter.allow(limitKey(s.clientIP(r))); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writePublicPage(w, http.StatusTooManyRequests, lang, tr(lang, "ack.title"), "", "no-referrer")
		return
	}
	token := r.PathValue("token")
	if !ackTokenFormat.MatchString(token) {
		s.renderAck(w, r, http.StatusNotFound, store.LinkAck, nil, false, tr(lang, "ack.invalid"))
		return
	}
	t, err := s.Store.AckTokenByHash(r.Context(), auth.HashToken(token), time.Now())
	if errors.Is(err, store.ErrNotFound) {
		s.renderAck(w, r, http.StatusNotFound, store.LinkAck, nil, false, tr(lang, "ack.invalid"))
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	inc, err := s.Store.IncidentByID(r.Context(), t.IncidentID)
	if err != nil || !linkAction(t.Action) || !s.linkCovers(r.Context(), t, inc) {
		s.renderAck(w, r, http.StatusNotFound, store.LinkAck, nil, false, tr(lang, "ack.invalid"))
		return
	}
	switch {
	case t.Used:
		s.renderAck(w, r, http.StatusOK, t.Action, inc, false, linkUsedMessage(lang, t))
	case inc.Status == store.IncidentResolved:
		s.renderAck(w, r, http.StatusOK, t.Action, inc, false, tr(lang, "ack.resolved"))
	case t.Action == store.LinkAck && inc.Status == store.IncidentAcknowledged:
		s.renderAck(w, r, http.StatusOK, t.Action, inc, false, tr(lang, "ack.already"))
	default:
		s.renderAck(w, r, http.StatusOK, t.Action, inc, true, "")
	}
}

// ackSubmit does what a link of a notification does, once: acknowledge
// its incident, or snooze its job. Using it spends the other links of the
// same notification. The link grants nothing else: no session, no other
// page, no other incident.
func (s *Server) ackSubmit(w http.ResponseWriter, r *http.Request) {
	lang := publicLang(r)
	if ok, wait := s.ackLimiter.allow(limitKey(s.clientIP(r))); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writePublicPage(w, http.StatusTooManyRequests, lang, tr(lang, "ack.title"), "", "no-referrer")
		return
	}
	if !s.sameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	token := r.PathValue("token")
	if !ackTokenFormat.MatchString(token) {
		s.renderAck(w, r, http.StatusNotFound, store.LinkAck, nil, false, tr(lang, "ack.invalid"))
		return
	}
	now := time.Now().UTC()
	t, err := s.Store.UseAckToken(r.Context(), auth.HashToken(token), now)
	if errors.Is(err, store.ErrNotFound) {
		// Unknown, expired, or used meanwhile: say which when it can.
		if t, err := s.Store.AckTokenByHash(r.Context(), auth.HashToken(token), now); err == nil && t.Used {
			inc, _ := s.Store.IncidentByID(r.Context(), t.IncidentID)
			s.renderAck(w, r, http.StatusConflict, t.Action, inc, false, linkUsedMessage(lang, t))
			return
		}
		s.renderAck(w, r, http.StatusNotFound, store.LinkAck, nil, false, tr(lang, "ack.invalid"))
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	inc, err := s.Store.IncidentByID(r.Context(), t.IncidentID)
	if err != nil || !linkAction(t.Action) || !s.linkCovers(r.Context(), t, inc) {
		s.renderAck(w, r, http.StatusNotFound, store.LinkAck, nil, false, tr(lang, "ack.invalid"))
		return
	}
	if d, ok := store.SnoozeFor[t.Action]; ok {
		s.snoozeFromLink(w, r, t, inc, d, now)
		return
	}
	err = s.Store.AcknowledgeIncident(r.Context(), inc.ID, nil, linkActor+t.ChannelName, now)
	switch {
	case errors.Is(err, store.ErrConflict):
		inc, _ = s.Store.IncidentByID(r.Context(), t.IncidentID)
		if inc != nil && inc.Status == store.IncidentResolved {
			s.renderAck(w, r, http.StatusOK, t.Action, inc, false, tr(lang, "ack.resolved"))
			return
		}
		s.renderAck(w, r, http.StatusOK, t.Action, inc, false, tr(lang, "ack.already"))
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	inc, _ = s.Store.IncidentByID(r.Context(), t.IncidentID)
	note := auditNote{targetType: "incident", targetID: t.IncidentID, details: []string{"from the link sent to " + t.ChannelName}}
	if inc != nil {
		note.target = inc.Title
	}
	s.audit(r, "incident.acknowledge", "acknowledgement link ("+t.ChannelName+")", note)
	s.renderAck(w, r, http.StatusOK, t.Action, inc, false, tr(lang, "ack.done"))
}

// snoozeFromLink silences the job of a link's incident for d: a silence
// of the job made by the link, noted in the incident's timeline. The
// incident stays as it is; while the silence lasts, the job sends no
// alert and the incident does not escalate.
func (s *Server) snoozeFromLink(w http.ResponseWriter, r *http.Request, t *store.AckToken, inc *store.Incident, d time.Duration, now time.Time) {
	lang := publicLang(r)
	reason := "Snoozed for " + strings.TrimPrefix(t.Action, "snooze_") + " from a notification: " + inc.Title
	si, err := s.Store.SnoozeIncident(r.Context(), inc.ID, d, linkActor+t.ChannelName, reason, maxSilences, now)
	switch {
	case errors.Is(err, store.ErrConflict):
		inc.Status = store.IncidentResolved
		s.renderAck(w, r, http.StatusOK, t.Action, inc, false, tr(lang, "ack.resolved"))
		return
	case errors.Is(err, store.ErrNotFound):
		s.renderAck(w, r, http.StatusNotFound, store.LinkAck, nil, false, tr(lang, "ack.invalid"))
		return
	case errors.Is(err, store.ErrTooManySilences):
		s.renderAck(w, r, http.StatusConflict, t.Action, inc, false, tr(lang, "snooze.full"))
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "silence.create", "snooze link ("+t.ChannelName+")", auditNote{targetType: "silence", targetID: si.ID, target: "job " + inc.JobLabel(),
		details: []string{"from the link sent to " + t.ChannelName, "for " + d.String() + ", incident #" + strconv.FormatInt(inc.ID, 10) + ": " + inc.Title}})
	s.renderAck(w, r, http.StatusOK, t.Action, inc, false, tr(lang, "snooze.done", "t", si.EndsAt.UTC().Format("2006-01-02 15:04")))
}
