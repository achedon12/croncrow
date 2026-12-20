package api

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/store"
)

// statusDays is the span of a status page's uptime bars.
const statusDays = 30

// publicIDFormat matches the public id of a status page (auth.Token).
var publicIDFormat = regexp.MustCompile(`^[A-Za-z0-9_-]{32}$`)

type statusItemBody struct {
	Kind  string `json:"kind"`
	JobID *int64 `json:"job_id"`
	Tag   string `json:"tag"`
	Label string `json:"label"`
}

type statusPageBody struct {
	Title string           `json:"title"`
	Items []statusItemBody `json:"items"`
	// TeamID: the team of a new page (its jobs and tags are that team's).
	TeamID *int64 `json:"team_id"`
}

// statusPageDTO is a status page as admins see it.
type statusPageDTO struct {
	ID        int64              `json:"id"`
	PublicID  string             `json:"public_id"`
	Path      string             `json:"path"`
	URL       string             `json:"url,omitempty"`
	Title     string             `json:"title"`
	CreatedAt time.Time          `json:"created_at"`
	UpdatedAt time.Time          `json:"updated_at"`
	Items     []store.StatusItem `json:"items"`
	TeamID    int64              `json:"team_id"`
}

func (s *Server) statusPageOut(r *http.Request, p *store.StatusPage) statusPageDTO {
	d := statusPageDTO{ID: p.ID, PublicID: p.PublicID, Path: "/status/" + p.PublicID, Title: p.Title,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, Items: p.Items, TeamID: p.TeamID}
	if d.Items == nil {
		d.Items = []store.StatusItem{}
	}
	if base := s.Monitor.Settings(r.Context()).PublicURL; base != "" {
		d.URL = base + d.Path
	}
	return d
}

// readStatusPage reads and validates a page's body into p. A new page
// (ID 0) takes the team of the body, where the caller must be an admin.
func (s *Server) readStatusPage(w http.ResponseWriter, r *http.Request, p *store.StatusPage) bool {
	var b statusPageBody
	if !readJSON(w, r, 32<<10, &b) {
		return false
	}
	if p.ID == 0 {
		team, ok := s.newTeamID(w, r, b.TeamID, store.TeamAdmin)
		if !ok {
			return false
		}
		p.TeamID = team
	}
	if err := s.statusPageFrom(r.Context(), &b, p); err != nil {
		var se storeError
		if errors.As(err, &se) {
			s.internalError(w, r, se.err)
			return false
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

// statusPageFrom validates a page's body into p. The API and
// configuration imports share it; a storeError is not the client's fault.
func (s *Server) statusPageFrom(ctx context.Context, b *statusPageBody, p *store.StatusPage) error {
	title := strings.TrimSpace(b.Title)
	if title == "" || len([]rune(title)) > 100 {
		return errors.New("title must be 1 to 100 characters")
	}
	if len(b.Items) == 0 || len(b.Items) > store.MaxStatusPageItems {
		return errors.New("a status page shows 1 to 50 items")
	}
	items := make([]store.StatusItem, 0, len(b.Items))
	for i, it := range b.Items {
		label := strings.TrimSpace(it.Label)
		if label == "" || len([]rune(label)) > 100 {
			return fmt.Errorf("item %d: label must be 1 to 100 characters (it is what the public sees, never the command)", i+1)
		}
		item := store.StatusItem{Kind: it.Kind, Label: label}
		switch it.Kind {
		case "job":
			if it.JobID == nil {
				return fmt.Errorf("item %d: job_id is required", i+1)
			}
			j, err := s.Store.JobByID(ctx, *it.JobID)
			if errors.Is(err, store.ErrNotFound) || err == nil && j.TeamID != p.TeamID {
				return fmt.Errorf("item %d: job_id must name a job of the page's team", i+1)
			}
			if err != nil {
				return storeError{err}
			}
			item.JobID = &j.ID
		case "tag":
			tag := strings.ToLower(strings.TrimSpace(it.Tag))
			if !store.ValidTag(tag) {
				return fmt.Errorf("item %d: tag must be 1 to 32 lowercase letters, digits, - or _", i+1)
			}
			item.Tag = tag
		default:
			return fmt.Errorf("item %d: kind must be job or tag", i+1)
		}
		items = append(items, item)
	}
	p.Title, p.Items = title, items
	return nil
}

func (s *Server) listStatusPages(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.teamParam(w, r)
	if !ok {
		return
	}
	pages, err := s.Store.StatusPagesIn(r.Context(), sc)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]statusPageDTO, 0, len(pages))
	for i := range pages {
		out = append(out, s.statusPageOut(r, &pages[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createStatusPage(w http.ResponseWriter, r *http.Request) {
	p := &store.StatusPage{PublicID: auth.Token("")}
	if !s.readStatusPage(w, r, p) {
		return
	}
	err := s.Store.SaveStatusPage(r.Context(), p)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "too many status pages (at most 50)")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditStatusPage(r, p)
	writeJSON(w, http.StatusCreated, s.statusPageOut(r, p))
}

// loadStatusPage loads the page of the request's {id}, for an admin of its
// team.
func (s *Server) loadStatusPage(w http.ResponseWriter, r *http.Request) *store.StatusPage {
	id, ok := pathID(w, r)
	if !ok {
		return nil
	}
	p, err := s.Store.StatusPageByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "status page not found")
		return nil
	}
	if !s.allow(w, r, p.TeamID, store.TeamAdmin, "status page") {
		return nil
	}
	return p
}

func (s *Server) updateStatusPage(w http.ResponseWriter, r *http.Request) {
	p := s.loadStatusPage(w, r)
	if p == nil || !s.readStatusPage(w, r, p) {
		return
	}
	if err := s.Store.SaveStatusPage(r.Context(), p); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditStatusPage(r, p)
	writeJSON(w, http.StatusOK, s.statusPageOut(r, p))
}

// rotateStatusPage gives a page a new address: the old one stops working.
func (s *Server) rotateStatusPage(w http.ResponseWriter, r *http.Request) {
	p := s.loadStatusPage(w, r)
	if p == nil {
		return
	}
	p.PublicID = auth.Token("")
	if err := s.Store.RotateStatusPage(r.Context(), p.ID, p.PublicID); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "status_page", p.ID, p.Title)
	writeJSON(w, http.StatusOK, s.statusPageOut(r, p))
}

func (s *Server) deleteStatusPage(w http.ResponseWriter, r *http.Request) {
	p := s.loadStatusPage(w, r)
	if p == nil {
		return
	}
	if err := s.Store.DeleteStatusPage(r.Context(), p.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "status_page", p.ID, p.Title)
	w.WriteHeader(http.StatusNoContent)
}

func auditStatusPage(r *http.Request, p *store.StatusPage) {
	auditTarget(r, "status_page", p.ID, p.Title)
	parts := make([]string, 0, len(p.Items))
	for _, it := range p.Items {
		if it.JobID != nil {
			parts = append(parts, fmt.Sprintf("job %d as %q", *it.JobID, it.Label))
		} else {
			parts = append(parts, fmt.Sprintf("tag %s as %q", it.Tag, it.Label))
		}
	}
	auditDetail(r, "items: %s", strings.Join(parts, ", "))
}

// --- the public page ------------------------------------------------------------

type publicBar struct {
	Class, Title string
}

type publicItem struct {
	Label, State, StateText, Success string
	Bars                             []publicBar
}

type publicStatusView struct {
	Title, Banner, BannerState, Days, Updated, Powered, From, To string
	Items                                                        []publicItem
	// Active: the incidents and maintenance current now; Past, those over
	// in the last statusDays days, at most statusPastShown.
	Active, Past                                    []publicAnnouncement
	ActiveTitle, PastTitle, HistoryURL, HistoryLink string
	Feeds                                           []publicFeedLink
}

var statusTemplate = template.Must(template.Must(announcementTemplate.Clone()).New("status").Parse(`<h1>{{.Title}}</h1>
{{if .Active}}<div class="panel"><h2>{{.ActiveTitle}}</h2>{{range .Active}}{{template "ann" .}}{{end}}</div>{{end}}
<div class="panel"><div class="banner"><span class="dot {{.BannerState}}"></span>{{.Banner}}</div></div>
<div class="panel">{{range .Items}}<div class="item"><div class="row"><span class="name">{{.Label}}</span><span class="state"><span class="dot {{.State}}"></span>{{.StateText}}</span></div>
<div class="bars" role="img" aria-label="{{.Success}}">{{range .Bars}}<span class="{{.Class}}" title="{{.Title}}"></span>{{end}}</div>
<div class="legend"><span>{{$.From}}</span><span>{{.Success}}</span><span>{{$.To}}</span></div></div>{{end}}</div>
{{if .Past}}<div class="panel"><h2>{{.PastTitle}}</h2>{{range .Past}}{{template "ann" .}}{{end}}</div>{{end}}
<p class="more"><a href="{{.HistoryURL}}">{{.HistoryLink}}</a></p>
<footer>{{.Days}} · {{.Updated}} · {{.Powered}}<p>{{range $i, $f := .Feeds}}{{if $i}} · {{end}}<a href="{{$f.URL}}">{{$f.Title}}</a>{{end}}</p></footer>`))

// jobState is what a status page says about a job: ok, failing, missed or
// unknown.
func jobState(j *store.Job) string {
	switch j.Status {
	case store.JobOK, store.JobRunning:
		return store.JobOK
	case store.JobFailing, store.JobMissed:
		return j.Status
	}
	return store.JobUnknown
}

// worse returns the more serious of two states.
func worse(a, b string) string {
	rank := map[string]int{store.JobUnknown: 0, store.JobOK: 1, store.JobMissed: 2, store.JobFailing: 3}
	if rank[b] > rank[a] {
		return b
	}
	return a
}

// publicStatus shows a status page: its current announcements, then for
// each item its label, its state and its daily outcome bars, nothing else
// (no host, command, output nor schedule), then its recent announcements.
func (s *Server) publicStatus(w http.ResponseWriter, r *http.Request) {
	lang := publicLang(r)
	p := s.publicStatusPage(w, r, lang, true)
	if p == nil {
		return
	}
	ctx := r.Context()
	now := time.Now().UTC()
	var err error
	v := publicStatusView{Title: p.Title, Days: tr(lang, "page.days", "n", strconv.Itoa(statusDays)),
		Updated: tr(lang, "page.updated", "t", now.Format("2006-01-02 15:04")), Powered: tr(lang, "page.powered"),
		BannerState: store.JobUnknown}
	for _, it := range p.Items {
		var ids []int64
		state := store.JobUnknown
		if it.JobID != nil {
			// A job that moved to another team leaves the page.
			j, err := s.Store.JobByID(ctx, *it.JobID)
			if err == nil && j.RemovedAt == nil && j.TeamID == p.TeamID {
				ids, state = []int64{j.ID}, jobState(j)
			}
		} else {
			ids, err = s.Store.JobIDsWithTag(ctx, it.Tag, store.OnlyTeams(p.TeamID))
			if err != nil {
				s.Log.Error("status page", "err", err)
				ids = nil
			}
			for _, jid := range ids {
				if j, err := s.Store.JobByID(ctx, jid); err == nil {
					state = worse(state, jobState(j))
				}
			}
		}
		days, err := s.Store.DailyCounts(ctx, ids, statusDays, now)
		if err != nil {
			s.Log.Error("status page", "err", err)
			writePublicPage(w, http.StatusInternalServerError, lang, "Croncrow", "", "no-referrer")
			return
		}
		item := publicItem{Label: it.Label, State: state, StateText: tr(lang, "state."+state)}
		good, total := 0, 0
		for _, d := range days {
			bar := publicBar{Class: "none", Title: d.Day.Format("2006-01-02") + ": " + tr(lang, "day.none")}
			n := d.Success + d.Failed + d.Missed + d.Other
			if n > 0 {
				// Runs of unknown outcome only: grey, but counted in the title.
				if d.Success+d.Failed+d.Missed > 0 {
					bar.Class = store.JobOK
				}
				if d.Missed > 0 {
					bar.Class = store.JobMissed
				}
				if d.Failed > 0 {
					bar.Class = store.JobFailing
				}
				bar.Title = fmt.Sprintf("%s: %d %s", d.Day.Format("2006-01-02"), n, trCount(lang, "day.runs", n))
				if d.Failed > 0 {
					bar.Title += fmt.Sprintf(", %d %s", d.Failed, trCount(lang, "day.failed", d.Failed))
				}
				if d.Missed > 0 {
					bar.Title += fmt.Sprintf(", %d %s", d.Missed, trCount(lang, "day.missed", d.Missed))
				}
			}

			good += d.Success
			total += d.Success + d.Failed + d.Missed
			item.Bars = append(item.Bars, bar)
		}
		if total > 0 {
			item.Success = tr(lang, "page.success", "p", percent(lang, float64(good)*100/float64(total)))
		} else {
			item.Success = tr(lang, "page.noData")
		}
		v.BannerState = worse(v.BannerState, state)
		v.Items = append(v.Items, item)
	}
	v.From, v.To = now.AddDate(0, 0, -(statusDays-1)).Format("2006-01-02"), now.Format("2006-01-02")
	switch v.BannerState {
	case store.JobOK:
		v.Banner = tr(lang, "page.allOk")
	case store.JobUnknown:
		v.Banner = tr(lang, "page.noData")
	default:
		v.Banner = tr(lang, "page.someDown")
	}
	anns, err := s.Store.StatusAnnouncements(ctx, p.ID, now.AddDate(0, 0, -statusDays))
	if err != nil {
		s.Log.Error("status page", "err", err)
		writePublicPage(w, http.StatusInternalServerError, lang, "Croncrow", "", "no-referrer")
		return
	}
	// Current ones by when they start (a maintenance) or began, the
	// past ones by when they changed last.
	sortAnnouncements(anns, now)
	for i := range anns {
		a := &anns[i]
		if a.ActiveAt(now) {
			v.Active = append(v.Active, announcementView(a, lang, now))
		} else if len(v.Past) < statusPastShown {
			v.Past = append(v.Past, announcementView(a, lang, now))
		}
	}
	v.ActiveTitle, v.PastTitle = tr(lang, "ann.now"), tr(lang, "ann.past")
	v.HistoryURL = "/status/" + p.PublicID + "/history"
	v.HistoryLink = tr(lang, "ann.historyLink", "n", strconv.Itoa(statusHistoryDays))
	v.Feeds = s.statusFeedLinks(r, p, lang)
	var b strings.Builder
	if err := statusTemplate.Execute(&b, v); err != nil {
		s.Log.Error("status page", "err", err)
		writePublicPage(w, http.StatusInternalServerError, lang, "Croncrow", "", "no-referrer")
		return
	}
	// Not cached: a new address must revoke the old one at once.
	w.Header().Set("Cache-Control", "no-store")
	writePublicPageFeeds(w, http.StatusOK, lang, p.Title, template.HTML(b.String()), "no-referrer", v.Feeds)
}

// percent writes a percentage the way the page's language does.
func percent(lang string, v float64) string {
	n := strconv.FormatFloat(v, 'f', 1, 64)
	switch lang {
	case "en", "ja":
		return n + "%"
	case "nl", "pl":
		return strings.Replace(n, ".", ",", 1) + "%"
	}
	return strings.Replace(n, ".", ",", 1) + "\u00a0%"
}
