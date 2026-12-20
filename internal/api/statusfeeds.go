package api

import (
	"encoding/xml"
	"errors"
	"html/template"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// The public side of status page announcements: on the page, its history
// page and its Atom and RSS feeds, all at the page's secret address (a
// new address moves them all) and under the same rate limit.

const (
	// statusPastShown bounds the past announcements on the page itself.
	statusPastShown = 10
	// statusHistoryDays is the span of the history page.
	statusHistoryDays = 90
	// statusFeedEntries bounds the entries of a feed.
	statusFeedEntries = 50
)

// publicAnnouncement is an announcement as the public reads it.
type publicAnnouncement struct {
	Anchor, Title, Kind, State, Dot, Window, Body string
	// Updates of an incident, newest first.
	Updates []publicUpdate
}

type publicUpdate struct {
	State, At, Body string
}

// announcementTemplate shows one announcement; the page and its history
// share it.
var announcementTemplate = template.Must(template.New("ann").Parse(`<article class="ann" id="{{.Anchor}}"><div class="row"><span class="name">{{.Title}}</span><span class="state"><span class="dot {{.Dot}}"></span>{{.Kind}} · {{.State}}</span></div>
{{if .Window}}<p class="when">{{.Window}}</p>{{end}}{{if .Body}}<p class="text">{{.Body}}</p>{{end}}
{{if .Updates}}<ol class="timeline">{{range .Updates}}<li><p class="when">{{.State}} · {{.At}}</p><p class="text">{{.Body}}</p></li>{{end}}</ol>{{end}}</article>`))

type publicHistoryView struct {
	Title, Lead, Empty, Back, BackURL string
	Announcements                     []publicAnnouncement
	Feeds                             []publicFeedLink
}

var historyTemplate = template.Must(template.Must(announcementTemplate.Clone()).New("history").Parse(`<h1>{{.Title}}</h1>
<p>{{.Lead}}</p>
<div class="panel">{{range .Announcements}}{{template "ann" .}}{{else}}<p>{{$.Empty}}</p>{{end}}</div>
<p class="more"><a href="{{.BackURL}}">{{.Back}}</a></p>
<footer><p>{{range $i, $f := .Feeds}}{{if $i}} · {{end}}<a href="{{$f.URL}}">{{$f.Title}}</a>{{end}}</p></footer>`))

// publicTime writes a time of a public page or feed, in UTC.
func publicTime(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04") + " UTC"
}

// stateText is an announcement's state in lang.
func stateText(lang, state string) string {
	return tr(lang, "ann."+state)
}

func announcementView(a *store.StatusAnnouncement, lang string, now time.Time) publicAnnouncement {
	state := a.StateAt(now)
	v := publicAnnouncement{Anchor: "a" + strconv.FormatInt(a.ID, 10), Title: a.Title, Kind: tr(lang, "ann."+a.Kind), State: stateText(lang, state), Body: a.Body}
	switch state {
	case store.AnnouncementResolved, store.MaintenanceCompleted:
		v.Dot = store.JobOK
	case store.MaintenanceUpcoming:
		v.Dot = "info"
	case store.MaintenanceInProgress:
		v.Dot = store.JobMissed
	default:
		v.Dot = store.JobFailing
	}
	if a.StartsAt != nil && a.EndsAt != nil {
		v.Window = tr(lang, "ann.window", "from", a.StartsAt.Format("2006-01-02 15:04"), "to", a.EndsAt.Format("2006-01-02 15:04"))
	}
	for i := len(a.Updates) - 1; i >= 0; i-- {
		u := a.Updates[i]
		v.Updates = append(v.Updates, publicUpdate{State: stateText(lang, u.State), At: publicTime(u.CreatedAt), Body: u.Body})
	}
	return v
}

// sortAnnouncements puts the current incidents first, newest first, then
// the current maintenance by start, then the rest by their last change.
func sortAnnouncements(list []store.StatusAnnouncement, now time.Time) {
	rank := func(a *store.StatusAnnouncement) int {
		switch {
		case !a.ActiveAt(now):
			return 2
		case a.Kind == store.AnnouncementIncident:
			return 0
		}
		return 1
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := &list[i], &list[j]
		if ra, rb := rank(a), rank(b); ra != rb {
			return ra < rb
		}
		if rank(a) == 1 {
			return a.StartsAt.Before(*b.StartsAt)
		}
		return a.ChangedAt(now).After(b.ChangedAt(now))
	})
}

// publicStatusPage finds the status page of the request's public id. It
// answers and returns nil when the caller is rate limited, the id unknown
// or the store failing: with a page when html, else in plain text.
func (s *Server) publicStatusPage(w http.ResponseWriter, r *http.Request, lang string, html bool) *store.StatusPage {
	fail := func(status int, body template.HTML) {
		if html {
			writePublicPage(w, status, lang, "Croncrow", body, "no-referrer")
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		http.Error(w, strings.ToLower(http.StatusText(status)), status)
	}
	if ok, wait := s.statusLimiter.allow(limitKey(s.clientIP(r))); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		fail(http.StatusTooManyRequests, "")
		return nil
	}
	notFound := func() {
		w.Header().Set("Cache-Control", "no-store")
		fail(http.StatusNotFound, template.HTML("<h1>"+template.HTMLEscapeString(tr(lang, "page.notFound"))+"</h1>"))
	}
	id := r.PathValue("id")
	if !publicIDFormat.MatchString(id) {
		notFound()
		return nil
	}
	p, err := s.Store.StatusPageByPublicID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		notFound()
		return nil
	}
	if err != nil {
		s.Log.Error("status page", "err", err)
		fail(http.StatusInternalServerError, "")
		return nil
	}
	return p
}

// statusFeedLinks are the absolute addresses of a page's feeds.
func (s *Server) statusFeedLinks(r *http.Request, p *store.StatusPage, lang string) []publicFeedLink {
	base := s.baseURL(r) + "/status/" + p.PublicID
	return []publicFeedLink{
		{Type: "application/atom+xml", Title: tr(lang, "feed.atom"), URL: base + "/feed.atom"},
		{Type: "application/rss+xml", Title: tr(lang, "feed.rss"), URL: base + "/feed.rss"},
	}
}

// publicStatusHistory shows the announcements of a status page over the
// last statusHistoryDays days, the current ones first.
func (s *Server) publicStatusHistory(w http.ResponseWriter, r *http.Request) {
	lang := publicLang(r)
	p := s.publicStatusPage(w, r, lang, true)
	if p == nil {
		return
	}
	now := time.Now().UTC()
	anns, err := s.Store.StatusAnnouncements(r.Context(), p.ID, now.AddDate(0, 0, -statusHistoryDays))
	if err != nil {
		s.Log.Error("status page history", "err", err)
		writePublicPage(w, http.StatusInternalServerError, lang, "Croncrow", "", "no-referrer")
		return
	}
	sortAnnouncements(anns, now)
	days := strconv.Itoa(statusHistoryDays)
	v := publicHistoryView{Title: p.Title + " · " + tr(lang, "ann.history"), Lead: tr(lang, "ann.historyLead", "n", days),
		Empty: tr(lang, "ann.historyEmpty", "n", days), Back: tr(lang, "ann.back"), BackURL: "/status/" + p.PublicID, Feeds: s.statusFeedLinks(r, p, lang)}
	for i := range anns {
		v.Announcements = append(v.Announcements, announcementView(&anns[i], lang, now))
	}
	var b strings.Builder
	if err := historyTemplate.Execute(&b, v); err != nil {
		s.Log.Error("status page history", "err", err)
		writePublicPage(w, http.StatusInternalServerError, lang, "Croncrow", "", "no-referrer")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writePublicPageFeeds(w, http.StatusOK, lang, v.Title, template.HTML(b.String()), "no-referrer", v.Feeds)
}

// --- feeds ------------------------------------------------------------------

type atomLink struct {
	Rel  string `xml:"rel,attr,omitempty"`
	Type string `xml:"type,attr,omitempty"`
	Href string `xml:"href,attr"`
}

type atomText struct {
	Type string `xml:"type,attr"`
	Text string `xml:",chardata"`
}

type atomCategory struct {
	Term  string `xml:"term,attr"`
	Label string `xml:"label,attr"`
}

type atomEntry struct {
	Title     string       `xml:"title"`
	ID        string       `xml:"id"`
	Published string       `xml:"published"`
	Updated   string       `xml:"updated"`
	Link      atomLink     `xml:"link"`
	Category  atomCategory `xml:"category"`
	Content   atomText     `xml:"content"`
}

type atomFeed struct {
	XMLName   xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	Lang      string      `xml:"xml:lang,attr"`
	Title     string      `xml:"title"`
	Subtitle  string      `xml:"subtitle"`
	ID        string      `xml:"id"`
	Updated   string      `xml:"updated"`
	Links     []atomLink  `xml:"link"`
	Author    string      `xml:"author>name"`
	Generator string      `xml:"generator"`
	Entries   []atomEntry `xml:"entry"`
}

type rssGUID struct {
	IsPermaLink string `xml:"isPermaLink,attr"`
	Value       string `xml:",chardata"`
}

type rssItem struct {
	Title       string  `xml:"title"`
	Link        string  `xml:"link"`
	GUID        rssGUID `xml:"guid"`
	PubDate     string  `xml:"pubDate"`
	Category    string  `xml:"category"`
	Description string  `xml:"description"`
}

type rssFeed struct {
	XMLName xml.Name `xml:"rss"`
	Version string   `xml:"version,attr"`
	Channel struct {
		Title         string    `xml:"title"`
		Link          string    `xml:"link"`
		Description   string    `xml:"description"`
		Language      string    `xml:"language"`
		LastBuildDate string    `xml:"lastBuildDate"`
		Generator     string    `xml:"generator"`
		Self          atomLink  `xml:"http://www.w3.org/2005/Atom link"`
		Items         []rssItem `xml:"item"`
	} `xml:"channel"`
}

// feedEntry is an announcement as a feed tells it: a title, an address
// on the history page, its kind (and its name in the feed's language),
// and a plain text.
type feedEntry struct {
	Title, URL, Kind, KindText, Text string
	Published, Updated               time.Time
}

func feedEntryOf(a *store.StatusAnnouncement, history, lang string, now time.Time) feedEntry {
	state := a.StateAt(now)
	e := feedEntry{Title: tr(lang, "feed.entry", "kind", tr(lang, "ann."+a.Kind), "title", a.Title, "state", stateText(lang, state)),
		URL: history + "#a" + strconv.FormatInt(a.ID, 10), Kind: a.Kind, KindText: tr(lang, "ann."+a.Kind), Published: a.CreatedAt, Updated: a.ChangedAt(now)}
	var parts []string
	if a.StartsAt != nil && a.EndsAt != nil {
		parts = append(parts, tr(lang, "ann.window", "from", a.StartsAt.Format("2006-01-02 15:04"), "to", a.EndsAt.Format("2006-01-02 15:04")))
	}
	if a.Body != "" {
		parts = append(parts, a.Body)
	}
	for i := len(a.Updates) - 1; i >= 0; i-- {
		u := a.Updates[i]
		parts = append(parts, stateText(lang, u.State)+" · "+publicTime(u.CreatedAt)+"\n"+u.Body)
	}
	e.Text = strings.Join(parts, "\n\n")
	return e
}

func (s *Server) statusFeedAtom(w http.ResponseWriter, r *http.Request) { s.statusFeed(w, r, false) }
func (s *Server) statusFeedRSS(w http.ResponseWriter, r *http.Request)  { s.statusFeed(w, r, true) }

// statusFeed serves a page's announcements as an Atom or RSS feed: the
// statusFeedEntries last changed, every outside text XML escaped, every
// link absolute.
func (s *Server) statusFeed(w http.ResponseWriter, r *http.Request, rss bool) {
	lang := publicLang(r)
	p := s.publicStatusPage(w, r, lang, false)
	if p == nil {
		return
	}
	now := time.Now().UTC()
	anns, err := s.Store.StatusAnnouncements(r.Context(), p.ID, time.Time{})
	if err != nil {
		s.Log.Error("status page feed", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	sort.SliceStable(anns, func(i, j int) bool { return anns[i].ChangedAt(now).After(anns[j].ChangedAt(now)) })
	if len(anns) > statusFeedEntries {
		anns = anns[:statusFeedEntries]
	}
	pageURL := s.baseURL(r) + "/status/" + p.PublicID
	entries := make([]feedEntry, 0, len(anns))
	updated := p.CreatedAt
	for i := range anns {
		e := feedEntryOf(&anns[i], pageURL+"/history", lang, now)
		if e.Updated.After(updated) {
			updated = e.Updated
		}
		entries = append(entries, e)
	}
	title, subtitle := tr(lang, "feed.title", "title", p.Title), tr(lang, "feed.subtitle", "title", p.Title)
	var doc any
	ctype := "application/atom+xml; charset=utf-8"
	if rss {
		f := &rssFeed{Version: "2.0"}
		f.Channel.Title, f.Channel.Link, f.Channel.Description, f.Channel.Language = title, pageURL, subtitle, lang
		f.Channel.LastBuildDate, f.Channel.Generator = updated.Format(time.RFC1123Z), "Croncrow"
		f.Channel.Self = atomLink{Rel: "self", Type: "application/rss+xml", Href: pageURL + "/feed.rss"}
		for _, e := range entries {
			f.Channel.Items = append(f.Channel.Items, rssItem{Title: e.Title, Link: e.URL, GUID: rssGUID{IsPermaLink: "true", Value: e.URL},
				PubDate: e.Updated.Format(time.RFC1123Z), Category: e.KindText, Description: e.Text})
		}
		doc, ctype = f, "application/rss+xml; charset=utf-8"
	} else {
		f := &atomFeed{Lang: lang, Title: title, Subtitle: subtitle, ID: pageURL, Updated: updated.Format(time.RFC3339), Author: p.Title, Generator: "Croncrow",
			Links: []atomLink{{Rel: "alternate", Type: "text/html", Href: pageURL}, {Rel: "self", Type: "application/atom+xml", Href: pageURL + "/feed.atom"}}}
		for _, e := range entries {
			f.Entries = append(f.Entries, atomEntry{Title: e.Title, ID: e.URL, Published: e.Published.Format(time.RFC3339), Updated: e.Updated.Format(time.RFC3339),
				Link: atomLink{Rel: "alternate", Type: "text/html", Href: e.URL}, Category: atomCategory{Term: e.Kind, Label: e.KindText},
				Content: atomText{Type: "text", Text: e.Text}})
		}
		doc = f
	}
	out, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		s.Log.Error("status page feed", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	// Not cached: a new address must revoke the old feeds at once.
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	_, _ = w.Write([]byte(xml.Header))
	_, _ = w.Write(out)
}
