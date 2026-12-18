package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTeamsAndMattermostChannels(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var hits []string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits = append(hits, r.URL.Path) }))
	defer fake.Close()

	for _, c := range []struct{ typ, path string }{{"mattermost", "/hooks/abcdefghijklmnopqrstuvwxyz"}, {"teams", "/workflows/0123456789abcdef/triggers/manual/paths/invoke"}} {
		hook := fake.URL + c.path + "?sig=s3cr3t"
		if c.typ == "teams" {
			// Teams wants https: the test server is plain http.
			expect(t, e.do("POST", "/api/channels", map[string]any{"name": c.typ, "type": c.typ, "config": map[string]string{"url": hook}, "events": []string{"failure"}}), 400)
			continue
		}
		var got channelJSON
		r := e.do("POST", "/api/channels", map[string]any{"name": c.typ, "type": c.typ, "config": map[string]string{"url": hook, "channel": "ops"}, "events": []string{"failure"}})
		expect(t, r, 201)
		r.json(t, &got)
		if strings.Contains(string(r.body), "abcdefghij") || strings.Contains(string(r.body), "s3cr3t") || !strings.HasSuffix(got.Config["url"], "/"+secretMask) {
			t.Fatalf("%s: the URL shows: %s", c.typ, r.body)
		}
		path := "/api/channels/" + itoa(got.ID)
		expect(t, e.do("POST", path+"/test", nil), 204)
		if len(hits) != 1 || hits[0] != c.path {
			t.Fatalf("hits = %v", hits)
		}
		// Left out, or sent back masked, the URL is kept.
		expect(t, e.do("PUT", path, map[string]any{"name": "mm", "type": c.typ, "config": map[string]string{"channel": "dev"}, "events": []string{"failure"}}), 200)
		expect(t, e.do("PUT", path, map[string]any{"name": "mm", "type": c.typ, "config": map[string]string{"url": got.Config["url"], "channel": "dev"}, "events": []string{"failure"}}), 200)
		if ch, _ := e.server.Store.ChannelByID(t.Context(), got.ID); ch.Config["url"] != hook || ch.Config["channel"] != "dev" {
			t.Fatalf("stored = %+v", ch.Config)
		}
	}
	r := e.do("POST", "/api/channels", map[string]any{"name": "t", "type": "teams", "events": []string{"failure"},
		"config": map[string]string{"url": "https://prod-27.westeurope.logic.azure.com:443/workflows/0123456789abcdef0123/triggers/manual/paths/invoke?api-version=2016-06-01&sig=s3cr3t"}})
	expect(t, r, 201)
	if strings.Contains(string(r.body), "s3cr3t") || strings.Contains(string(r.body), "0123456789abcdef0123") {
		t.Fatalf("teams URL shows: %s", r.body)
	}
	r = e.do("POST", "/api/channels", map[string]any{"name": "o", "type": "teams", "events": []string{"failure"},
		"config": map[string]string{"url": "https://contoso.webhook.office.com/webhookb2/abc"}})
	expect(t, r, 400)
	if !strings.Contains(string(r.body), "retired") {
		t.Fatalf("body = %s", r.body)
	}
}
