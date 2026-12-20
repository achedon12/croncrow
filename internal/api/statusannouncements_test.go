package api

import (
	"encoding/xml"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// TestStatusAnnouncements posts incidents and maintenance on a status
// page of team A: who may do what, the bounds, the states of a
// maintenance by the clock, the audit log, and what the public page and
// its history show.
func TestStatusAnnouncements(t *testing.T) {
	f := newTeamFixture(t)
	editor, viewer, outsider := f.as[store.TeamEditor], f.as[store.TeamViewer], f.as["outsider"]
	page := f.newPage()
	list := "/api/status-pages/" + itoa(page) + "/announcements"

	// Another team sees nothing; a viewer reads but does not write.
	expect(t, outsider.do("GET", list, nil), http.StatusNotFound)
	expect(t, outsider.do("POST", list, map[string]any{"kind": "incident", "title": "x", "body": "y"}), http.StatusNotFound)
	expect(t, viewer.do("POST", list, map[string]any{"kind": "incident", "title": "x", "body": "y"}), http.StatusForbidden)
	expect(t, viewer.do("GET", list, nil), http.StatusOK)
	expect(t, editor.do("GET", "/api/status-pages/999999/announcements", nil), http.StatusNotFound)

	// The bounds.
	now := time.Now().UTC()
	for _, bad := range []map[string]any{
		{"kind": "outage", "title": "x", "body": "y"},
		{"kind": "incident", "body": "y"},
		{"kind": "incident", "title": "  ", "body": "y"},
		{"kind": "incident", "title": "x"},
		{"kind": "incident", "title": "two\nlines", "body": "y"},
		{"kind": "incident", "title": strings.Repeat("x", maxAnnouncementTitle+1), "body": "y"},
		{"kind": "incident", "title": "x", "body": strings.Repeat("é", maxAnnouncementText+1)},
		{"kind": "incident", "title": "x", "body": "y\u202e"},
		{"kind": "incident", "title": "x", "body": "y", "state": "panicking"},
		{"kind": "incident", "title": "x", "body": "y", "starts_at": now},
		{"kind": "maintenance", "title": "x"},
		{"kind": "maintenance", "title": "x", "starts_at": now, "ends_at": now.Add(-time.Hour)},
		{"kind": "maintenance", "title": "x", "starts_at": now, "ends_at": now.Add(32 * 24 * time.Hour)},
		{"kind": "maintenance", "title": "x", "starts_at": now.AddDate(2, 0, 0), "ends_at": now.AddDate(2, 0, 1)},
		{"kind": "maintenance", "title": "x", "starts_at": now, "ends_at": now.Add(time.Hour), "state": "upcoming"},
	} {
		if r := editor.do("POST", list, bad); r.status != http.StatusBadRequest {
			t.Errorf("%v: %d %s", bad, r.status, r.body)
		}
	}
	if r := editor.do("POST", list, map[string]any{"kind": "incident", "title": "x", "body": strings.Repeat("y", 70<<10)}); r.status != http.StatusRequestEntityTooLarge && r.status != http.StatusBadRequest {
		t.Errorf("a body past the request bound: %d", r.status)
	}

	// An incident, with its updates.
	r := editor.do("POST", list, map[string]any{"kind": "incident", "title": "Backups <late> & slow", "body": "We are looking.\nMore soon <script>"})
	expect(t, r, http.StatusCreated)
	var inc announcementDTO
	r.json(t, &inc)
	if inc.Kind != "incident" || inc.State != "investigating" || !inc.Active || len(inc.Updates) != 1 || inc.Author == nil || inc.Author.Name != "team-editor@example.com" {
		t.Fatalf("incident = %+v", inc)
	}
	one := list + "/" + itoa(inc.ID)
	expect(t, outsider.do("POST", one+"/updates", map[string]any{"state": "identified", "body": "x"}), http.StatusNotFound)
	expect(t, viewer.do("POST", one+"/updates", map[string]any{"state": "identified", "body": "x"}), http.StatusForbidden)
	expect(t, editor.do("POST", one+"/updates", map[string]any{"state": "fixed", "body": "x"}), http.StatusBadRequest)
	expect(t, editor.do("POST", one+"/updates", map[string]any{"state": "identified", "body": " "}), http.StatusBadRequest)
	expect(t, editor.do("PATCH", one, map[string]any{"body": "x"}), http.StatusBadRequest)
	expect(t, editor.do("PATCH", one, map[string]any{"state": "resolved"}), http.StatusBadRequest)
	expect(t, editor.do("PATCH", one, map[string]any{}), http.StatusBadRequest)
	r = editor.do("POST", one+"/updates", map[string]any{"state": "identified", "body": "An expired key."})
	expect(t, r, http.StatusCreated)
	r.json(t, &inc)
	if inc.State != "identified" || len(inc.Updates) != 2 || inc.Updates[1].Body != "An expired key." {
		t.Fatalf("after an update = %+v", inc)
	}
	// An announcement of another page is not found through this one.
	other := "/api/status-pages/" + itoa(f.newPage()) + "/announcements/" + itoa(inc.ID)
	expect(t, editor.do("PATCH", other, map[string]any{"title": "x"}), http.StatusNotFound)
	expect(t, editor.do("DELETE", other, nil), http.StatusNotFound)

	// Maintenance: upcoming, in progress or completed by the clock.
	window := func(title string, from, to time.Duration) announcementDTO {
		t.Helper()
		r := editor.do("POST", list, map[string]any{"kind": "maintenance", "title": title, "body": "The shop is read only.",
			"starts_at": now.Add(from), "ends_at": now.Add(to)})
		expect(t, r, http.StatusCreated)
		var a announcementDTO
		r.json(t, &a)
		return a
	}
	upcoming := window("Database upgrade", 24*time.Hour, 26*time.Hour)
	ongoing := window("Disk swap", -time.Hour, time.Hour)
	done := window("Kernel update", -50*time.Hour, -49*time.Hour)
	for _, c := range []struct {
		a      announcementDTO
		state  string
		active bool
	}{{upcoming, "upcoming", true}, {ongoing, "in_progress", true}, {done, "completed", false}} {
		if c.a.State != c.state || c.a.Active != c.active || c.a.Kind != "maintenance" || c.a.StartsAt == nil {
			t.Errorf("%s = %+v", c.a.Title, c.a)
		}
	}
	expect(t, editor.do("POST", list+"/"+itoa(upcoming.ID)+"/updates", map[string]any{"state": "identified", "body": "x"}), http.StatusConflict)
	// Moved into the past, it is completed.
	r = editor.do("PATCH", list+"/"+itoa(upcoming.ID), map[string]any{"starts_at": now.Add(-3 * time.Hour), "ends_at": now.Add(-2 * time.Hour)})
	expect(t, r, http.StatusOK)
	var moved announcementDTO
	r.json(t, &moved)
	if moved.State != "completed" || moved.Active {
		t.Fatalf("moved = %+v", moved)
	}
	expect(t, editor.do("PATCH", list+"/"+itoa(upcoming.ID), map[string]any{"ends_at": now.Add(-4 * time.Hour)}), http.StatusBadRequest)
	expect(t, editor.do("PATCH", list+"/"+itoa(upcoming.ID), map[string]any{"starts_at": now.Add(24 * time.Hour), "ends_at": now.Add(26 * time.Hour)}), http.StatusOK)

	var got []announcementDTO
	viewer.do("GET", list, nil).json(t, &got)
	if len(got) != 4 {
		t.Fatalf("list = %+v", got)
	}

	// The public page: current ones on top, the rest below, all escaped,
	// with its feeds announced; the history lists them all.
	var p statusPageDTO
	var pages []statusPageDTO
	f.admin.do("GET", "/api/status-pages", nil).json(t, &pages)
	for _, sp := range pages {
		if sp.ID == page {
			p = sp
		}
	}
	anon := &testEnv{t: t, srv: f.admin.srv, server: f.admin.server, client: &http.Client{}}
	r = anon.do("GET", p.Path, nil)
	expect(t, r, http.StatusOK)
	body := string(r.body)
	for _, want := range []string{"Backups &lt;late&gt; &amp; slow", "More soon &lt;script&gt;", "An expired key.", "Identified", "In progress", "Scheduled",
		"Kernel update", "Completed", `<link rel="alternate" type="application/atom&#43;xml" title="Atom feed" href="` + f.admin.srv.URL + p.Path + `/feed.atom">`,
		`href="` + f.admin.srv.URL + p.Path + `/feed.rss"`,
		`href="` + p.Path + `/history"`, `id="a` + itoa(inc.ID) + `"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(body, "<script") || strings.Contains(body, "team-editor") {
		t.Errorf("page = %s", body)
	}
	if strings.Index(body, "Backups &lt;late") > strings.Index(body, "Backups</span>") || strings.Index(body, "Kernel update") < strings.Index(body, "Backups</span>") {
		t.Errorf("current announcements must come before the items, past ones after:\n%s", body)
	}
	if csp := r.header.Get("Content-Security-Policy"); strings.Contains(csp, "script-src") || !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("csp = %q", csp)
	}
	r = anon.do("GET", p.Path+"/history", nil, "Accept-Language", "de")
	expect(t, r, http.StatusOK)
	body = string(r.body)
	for _, want := range []string{"Verlauf", "Kernel update", "Disk swap", "Wird untersucht", "Ursache gefunden", "Abgeschlossen", `lang="de"`} {
		if !strings.Contains(body, want) {
			t.Errorf("history lacks %q", want)
		}
	}
	if r.header.Get("Cache-Control") != "no-store" || r.header.Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("history headers = %v", r.header)
	}
	expect(t, anon.do("GET", "/status/"+strings.Repeat("c", 32)+"/history", nil), http.StatusNotFound)

	// Resolved, the incident moves below; deleted, it leaves.
	expect(t, editor.do("POST", one+"/updates", map[string]any{"state": "resolved", "body": "Backups run again."}), http.StatusCreated)
	viewer.do("GET", list, nil).json(t, &got)
	for _, a := range got {
		if a.ID == inc.ID && (a.Active || a.ResolvedAt == nil) {
			t.Fatalf("resolved = %+v", a)
		}
	}
	expect(t, outsider.do("DELETE", one, nil), http.StatusNotFound)
	expect(t, viewer.do("DELETE", one, nil), http.StatusForbidden)
	expect(t, editor.do("DELETE", one, nil), http.StatusNoContent)
	expect(t, editor.do("DELETE", one, nil), http.StatusNotFound)
	if body := string(anon.do("GET", p.Path, nil).body); strings.Contains(body, "Backups &lt;late") {
		t.Errorf("deleted, still shown")
	}

	actions := f.admin.auditActionsList()
	for _, want := range []string{"status_announcement.create", "status_announcement.edit", "status_announcement.post_update", "status_announcement.delete"} {
		if !contains(actions, want) {
			t.Errorf("audit lacks %s: %v", want, actions)
		}
	}
}

// TestStatusFeeds reads the Atom and RSS feeds of a status page: valid
// XML, escaped, with absolute links, bounded, and moved with the page's
// address.
func TestStatusFeeds(t *testing.T) {
	f := newTeamFixture(t)
	page := f.newPage()
	list := "/api/status-pages/" + itoa(page) + "/announcements"
	nasty := `Backups <late> & "slow" ]]> é`
	expect(t, f.admin.do("POST", list, map[string]any{"kind": "incident", "title": nasty, "body": "<b>bold</b> & more\nline two"}), http.StatusCreated)
	now := time.Now().UTC()
	expect(t, f.admin.do("POST", list, map[string]any{"kind": "maintenance", "title": "Upgrade", "starts_at": now.Add(-time.Hour), "ends_at": now.Add(time.Hour)}), http.StatusCreated)
	var pages []statusPageDTO
	f.admin.do("GET", "/api/status-pages", nil).json(t, &pages)
	var p statusPageDTO
	for _, sp := range pages {
		if sp.ID == page {
			p = sp
		}
	}
	anon := &testEnv{t: t, srv: f.admin.srv, server: f.admin.server, client: &http.Client{}}
	base := f.admin.srv.URL + p.Path

	r := anon.do("GET", p.Path+"/feed.atom", nil)
	expect(t, r, http.StatusOK)
	if ct := r.header.Get("Content-Type"); ct != "application/atom+xml; charset=utf-8" || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("atom headers = %v", r.header)
	}
	var atom atomFeed
	if err := xml.Unmarshal(r.body, &atom); err != nil {
		t.Fatalf("atom: %v\n%s", err, r.body)
	}
	if atom.XMLName.Space != "http://www.w3.org/2005/Atom" || atom.ID != base || len(atom.Entries) != 2 || atom.Author == "" || atom.Updated == "" {
		t.Fatalf("atom = %+v", atom)
	}
	if e := atom.Entries[0]; e.Title != "Maintenance: Upgrade (In progress)" || e.Category.Term != "maintenance" {
		t.Errorf("first entry = %+v", e)
	}
	e := atom.Entries[1]
	if !strings.Contains(e.Title, nasty) || !strings.Contains(e.Content.Text, "<b>bold</b> & more\nline two") || e.Content.Type != "text" ||
		!strings.HasPrefix(e.ID, base+"/history#a") || e.Link.Href != e.ID {
		t.Errorf("entry = %+v", e)
	}
	if _, err := time.Parse(time.RFC3339, e.Updated); err != nil {
		t.Errorf("updated %q: %v", e.Updated, err)
	}
	for _, l := range atom.Links {
		if !strings.HasPrefix(l.Href, "http://") {
			t.Errorf("relative link %+v", l)
		}
	}
	if raw := string(r.body); strings.Contains(raw, "<b>") || strings.Contains(raw, "<late>") {
		t.Errorf("unescaped: %s", raw)
	}

	r = anon.do("GET", p.Path+"/feed.rss", nil, "Accept-Language", "ja")
	expect(t, r, http.StatusOK)
	// The channel's own link and its atom:link to the feed, told apart by
	// their namespace.
	var rss struct {
		XMLName xml.Name `xml:"rss"`
		Version string   `xml:"version,attr"`
		Channel struct {
			Links    []rssLink `xml:"link"`
			Language string    `xml:"language"`
			Items    []rssItem `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal(r.body, &rss); err != nil {
		t.Fatalf("rss: %v\n%s", err, r.body)
	}
	links := map[string]string{}
	for _, l := range rss.Channel.Links {
		links[l.XMLName.Space] = l.Text + l.Href
	}
	if rss.Version != "2.0" || links[""] != base || links["http://www.w3.org/2005/Atom"] != base+"/feed.rss" || rss.Channel.Language != "ja" ||
		len(rss.Channel.Items) != 2 || !strings.Contains(rss.Channel.Items[1].Title, nasty) || rss.Channel.Items[0].Category != "メンテナンス" ||
		rss.Channel.Items[0].Title != "メンテナンス：Upgrade（実施中）" {
		t.Fatalf("rss = %+v", rss)
	}
	if _, err := time.Parse(time.RFC1123Z, rss.Channel.Items[0].PubDate); err != nil {
		t.Errorf("pubDate: %v", err)
	}

	// Bounded: the last statusFeedEntries.
	for i := 0; i < statusFeedEntries; i++ {
		expect(t, f.admin.do("POST", list, map[string]any{"kind": "incident", "title": "n" + itoa(int64(i)), "body": "x", "state": "resolved"}), http.StatusCreated)
	}
	r = anon.do("GET", p.Path+"/feed.atom", nil)
	atom = atomFeed{}
	if err := xml.Unmarshal(r.body, &atom); err != nil || len(atom.Entries) != statusFeedEntries {
		t.Fatalf("entries = %d %v", len(atom.Entries), err)
	}

	// A new address moves the feeds: the old ones are gone.
	var rotated statusPageDTO
	f.admin.do("POST", "/api/status-pages/"+itoa(page)+"/rotate", nil).json(t, &rotated)
	for _, feed := range []string{"/feed.atom", "/feed.rss", "/history"} {
		expect(t, anon.do("GET", p.Path+feed, nil), http.StatusNotFound)
	}
	r = anon.do("GET", rotated.Path+"/feed.rss", nil)
	expect(t, r, http.StatusOK)
	if strings.Contains(string(r.body), p.PublicID) || !strings.Contains(string(r.body), rotated.PublicID) {
		t.Errorf("rotated feed = %s", r.body)
	}
	if body := string(anon.do("GET", rotated.Path, nil).body); strings.Contains(body, p.PublicID) || !strings.Contains(body, rotated.Path+"/feed.atom") {
		t.Errorf("rotated page links")
	}
	expect(t, anon.do("GET", "/status/short/feed.atom", nil), http.StatusNotFound)
}

// rssLink reads a link of an RSS channel, with its namespace.
type rssLink struct {
	XMLName xml.Name
	Href    string `xml:"href,attr"`
	Text    string `xml:",chardata"`
}

// TestPublicLanguages checks every public word exists in every language
// of the public pages, and that Accept-Language picks them.
func TestPublicLanguages(t *testing.T) {
	plural := regexp.MustCompile(`_(one|few|many)$`)
	for _, lang := range publicLangs {
		words, ok := publicText[lang]
		if !ok {
			t.Fatalf("%s: no words", lang)
		}
		for key, en := range publicText["en"] {
			v, ok := words[key]
			if !ok || v == "" {
				t.Errorf("%s: no %s", lang, key)
				continue
			}
			for _, ph := range regexp.MustCompile(`\{[a-z]+\}`).FindAllString(en, -1) {
				if !strings.Contains(v, ph) {
					t.Errorf("%s %s: no %s in %q", lang, key, ph, v)
				}
			}
		}
		for key := range words {
			if _, ok := publicText["en"][key]; !ok && !plural.MatchString(key) {
				t.Errorf("%s: %s is not an English word", lang, key)
			}
		}
	}
	for header, want := range map[string]string{
		"pl-PL,pl;q=0.9,en;q=0.5": "pl", "ja": "ja", "JA-jp": "ja", "nl-BE": "nl", "zh-CN,ja;q=0.8": "ja", "zh": "en", "": "en",
	} {
		r, _ := http.NewRequest("GET", "/", nil)
		r.Header.Set("Accept-Language", header)
		if got := publicLang(r); got != want {
			t.Errorf("%q: %s, want %s", header, got, want)
		}
	}
	for n, want := range map[int]string{1: "uruchomienie", 3: "uruchomienia", 13: "uruchomień", 22: "uruchomienia", 25: "uruchomień"} {
		if got := trCount("pl", "day.runs", n); got != want {
			t.Errorf("pl %d: %s, want %s", n, got, want)
		}
	}
	if trCount("de", "day.runs", 1) != "Läufe" || percent("ja", 99.5) != "99.5%" || percent("pl", 99.5) != "99,5%" {
		t.Error("counts and percentages")
	}

	// A page in Polish and in Japanese.
	v := newV04Env(t, false)
	r := v.do("POST", "/api/status-pages", map[string]any{"title": "Acme", "items": []any{map[string]any{"kind": "job", "job_id": v.backupID, "label": "Backup"}}})
	expect(t, r, 201)
	var p statusPageDTO
	r.json(t, &p)
	anon := &testEnv{t: t, srv: v.srv, server: v.server, client: &http.Client{}}
	for lang, want := range map[string]string{"pl": "Monitorowane przez Croncrow", "ja": "Croncrow で監視"} {
		body := string(anon.do("GET", p.Path, nil, "Accept-Language", lang).body)
		if !strings.Contains(body, `lang="`+lang+`"`) || !strings.Contains(body, want) {
			t.Errorf("%s page lacks %q", lang, want)
		}
	}
}
