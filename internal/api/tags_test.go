package api

import (
	"fmt"
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

func TestTagsAPI(t *testing.T) {
	e := newEnv(t)
	e.setup()
	key, dumpID := e.agentJob()
	expect(t, e.agent(key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "k-backup", Type: protocol.JobCron, Source: "/etc/crontab", Line: 3, User: "root", Schedule: "30 3 * * *", Command: "/usr/local/bin/backup.sh"},
		{Key: "k-sitemap", Type: protocol.JobCron, Source: "/etc/crontab", Line: 4, User: "root", Schedule: "0 4 * * *", Command: "/usr/local/bin/sitemap.sh"},
	}}), 204)
	var hosts []hostDTO
	e.do("GET", "/api/hosts", nil).json(t, &hosts)
	hostID := hosts[0].ID
	if hosts[0].Tags == nil || len(hosts[0].Tags) != 0 {
		t.Fatalf("host tags = %#v", hosts[0].Tags)
	}
	job := "/api/jobs/" + itoa(dumpID)

	// Validation and limits.
	for _, bad := range []any{
		map[string]any{"tags": "backups"},
		map[string]any{"tags": []any{1}},
		map[string]any{"tags": []string{"Two Words"}},
		map[string]any{"tags": []string{"-x"}},
		map[string]any{"tags": []string{strings.Repeat("x", 33)}},
		map[string]any{"tags": []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}},
	} {
		expect(t, e.do("PATCH", job, bad), 400)
		expect(t, e.do("PATCH", "/api/hosts/"+itoa(hostID), bad), 400)
	}
	expect(t, e.do("PATCH", "/api/hosts/999", map[string]any{"tags": []string{"x"}}), 404)

	var j jobDTO
	r := e.do("PATCH", job, map[string]any{"tags": []string{"Backups", " db ", "backups"}})
	expect(t, r, 200)
	r.json(t, &j)
	if fmt.Sprint(j.Tags, j.EffectiveTags) != "[backups db] [backups db]" {
		t.Fatalf("job tags = %v %v", j.Tags, j.EffectiveTags)
	}
	var h hostDTO
	r = e.do("PATCH", "/api/hosts/"+itoa(hostID), map[string]any{"tags": []string{"web", "db"}})
	expect(t, r, 200)
	r.json(t, &h)
	if fmt.Sprint(h.Tags) != "[db web]" {
		t.Fatalf("host = %+v", h)
	}
	e.do("GET", job, nil).json(t, &j)
	if fmt.Sprint(j.Tags, j.EffectiveTags) != "[backups db] [backups db web]" {
		t.Fatalf("job tags = %v %v", j.Tags, j.EffectiveTags)
	}

	// Known tags, readable with an API token too.
	var tags []store.TagCount
	e.do("GET", "/api/tags", nil).json(t, &tags)
	if fmt.Sprint(tags) != "[{backups 1 0} {db 2 1} {web 2 1}]" {
		t.Fatalf("tags = %v", tags)
	}
	r = e.do("POST", "/api/api-tokens", map[string]any{"name": "dashboards"})
	var tok apiTokenDTO
	r.json(t, &tok)
	expect(t, e.bearer("GET", "/api/tags", tok.Token, ""), 200)
	expect(t, e.bearer("GET", "/api/jobs?tag=backups", tok.Token, ""), 200)

	// Filters.
	count := func(path string) int {
		t.Helper()
		var page paged[jobDTO]
		r := e.do("GET", path, nil)
		expect(t, r, 200)
		r.json(t, &page)
		return page.Total
	}
	for path, want := range map[string]int{"/api/jobs?tag=backups": 1, "/api/jobs?tag=web": 2, "/api/jobs?tag=WEB": 2, "/api/jobs?tag=nope": 0, "/api/jobs?tag=": 2} {
		if got := count(path); got != want {
			t.Errorf("%s: %d jobs, want %d", path, got, want)
		}
	}
	expect(t, e.do("GET", "/api/jobs?tag=no+spaces", nil), 400)
	expect(t, e.do("GET", "/api/overview?tag=-x", nil), 400)
	expect(t, e.do("GET", "/api/calendar?tag=a/b", nil), 400)
	var ov struct {
		Hosts struct{ Total int } `json:"hosts"`
		Jobs  struct{ Total int } `json:"jobs"`
	}
	e.do("GET", "/api/overview?tag=backups", nil).json(t, &ov)
	if ov.Jobs.Total != 1 || ov.Hosts.Total != 1 {
		t.Errorf("overview backups = %+v", ov)
	}
	e.do("GET", "/api/overview?tag=nope", nil).json(t, &ov)
	if ov.Jobs.Total != 0 || ov.Hosts.Total != 0 {
		t.Errorf("overview nope = %+v", ov)
	}
	var cal calendarDTO
	e.do("GET", "/api/calendar?tag=backups", nil).json(t, &cal)
	if len(cal.Hosts) != 1 || len(cal.Hosts[0].Jobs) != 1 || cal.Hosts[0].Jobs[0].ID != dumpID {
		t.Errorf("calendar = %+v", cal)
	}

	// Clearing.
	r = e.do("PATCH", job, map[string]any{"tags": nil})
	expect(t, r, 200)
	r.json(t, &j)
	if len(j.Tags) != 0 || fmt.Sprint(j.EffectiveTags) != "[db web]" {
		t.Fatalf("cleared = %v %v", j.Tags, j.EffectiveTags)
	}
}

func TestTagScopes(t *testing.T) {
	e := newEnv(t)
	e.setup()

	// Silences by tag.
	for _, bad := range []map[string]any{
		{"scope": "tag", "duration_minutes": 60},
		{"scope": "tag", "tag": "Not a tag", "duration_minutes": 60},
	} {
		expect(t, e.do("POST", "/api/silences", bad), 400)
	}
	r := e.do("POST", "/api/silences", map[string]any{"scope": "tag", "tag": "Backups", "duration_minutes": 60, "reason": "storage migration"})
	expect(t, r, 201)
	var si silenceDTO
	r.json(t, &si)
	if si.Scope != "tag" || si.Tag != "backups" || si.HostID != nil || si.JobID != nil || !si.Active {
		t.Fatalf("silence = %+v", si)
	}

	// Channel routing filters.
	for _, bad := range []map[string]any{
		{"name": "x", "type": "webhook", "config": map[string]string{"url": "https://example.com/h"}, "tags": []string{"no spaces"}},
		{"name": "x", "type": "webhook", "config": map[string]string{"url": "https://example.com/h"}, "exclude_tags": []string{strings.Repeat("y", 40)}},
		{"name": "x", "type": "webhook", "config": map[string]string{"url": "https://example.com/h"}, "tags": []string{"db"}, "exclude_tags": []string{"db"}},
	} {
		expect(t, e.do("POST", "/api/channels", bad), 400)
	}
	r = e.do("POST", "/api/channels", map[string]any{"name": "backups by mail", "type": "webhook", "config": map[string]string{"url": "https://example.com/h"},
		"events": []string{"failure"}, "tags": []string{"backups"}, "exclude_tags": []string{"Dev", "legacy"}})
	expect(t, r, 201)
	var c store.Channel
	r.json(t, &c)
	if fmt.Sprint(c.Tags, c.ExcludeTags) != "[backups] [dev legacy]" {
		t.Fatalf("channel = %+v", c)
	}
	// Left out on update: no filter any more.
	r = e.do("PUT", "/api/channels/"+itoa(c.ID), map[string]any{"name": "everything", "type": "webhook", "config": map[string]string{"url": "https://example.com/h"},
		"events": []string{"failure"}})
	expect(t, r, 200)
	r.json(t, &c)
	if len(c.Tags) != 0 || len(c.ExcludeTags) != 0 || c.Tags == nil {
		t.Fatalf("channel = %#v", c)
	}
}
