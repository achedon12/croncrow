package api

import (
	"encoding/xml"
	"io"
	"net/http"
	"strings"
	"testing"
)

func (e *testEnv) public(path string) resp {
	e.t.Helper()
	res, err := http.Get(e.srv.URL + path)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, b, res.Header}
}

func TestBadgeSVG(t *testing.T) {
	svg := string(BadgeSVG(`<script>alert("x")</script> & co`, "failing"))
	if strings.Contains(svg, "<script") || !strings.Contains(svg, "&lt;script&gt;") || !strings.Contains(svg, "failing") {
		t.Fatalf("svg = %s", svg)
	}
	if err := xml.Unmarshal([]byte(svg), new(struct{})); err != nil {
		t.Fatalf("not XML: %v", err)
	}
	long := string(BadgeSVG(strings.Repeat("é", 100), "weird"))
	if strings.Count(long, "é") > 4*40 || !strings.Contains(long, "unknown") {
		t.Fatalf("long = %s", long)
	}
}

func TestBadges(t *testing.T) {
	e := newEnv(t)
	e.setup()
	_, id := e.agentJob()
	path := "/api/jobs/" + itoa(id) + "/badge"
	var j jobDTO
	e.do("GET", "/api/jobs/"+itoa(id), nil).json(t, &j)
	if j.BadgeURL != "" {
		t.Fatal("badge on by default")
	}
	r := e.do("POST", path, nil)
	expect(t, r, 200)
	r.json(t, &j)
	if !strings.HasPrefix(j.BadgeURL, e.srv.URL+"/badge/") || !strings.HasSuffix(j.BadgeURL, ".svg") {
		t.Fatalf("badge url = %q", j.BadgeURL)
	}
	file := strings.TrimPrefix(j.BadgeURL, e.srv.URL)
	r = e.public(file)
	expect(t, r, 200)
	if r.header.Get("Content-Type") != "image/svg+xml; charset=utf-8" || r.header.Get("Content-Security-Policy") != "default-src 'none'; frame-ancestors 'none'" ||
		!strings.Contains(string(r.body), "backup") || !strings.Contains(string(r.body), "unknown") || strings.Contains(string(r.body), "web-1") {
		t.Fatalf("badge = %v %s", r.header, r.body)
	}
	// A new id replaces the old one; off removes it.
	expect(t, e.do("POST", path, nil), 200)
	expect(t, e.public(file), 404)
	e.do("GET", "/api/jobs/"+itoa(id), nil).json(t, &j)
	file = strings.TrimPrefix(j.BadgeURL, e.srv.URL)
	expect(t, e.public(file), 200)
	expect(t, e.do("DELETE", path, nil), 200)
	expect(t, e.public(file), 404)
	for _, bad := range []string{"/badge/x.svg", "/badge/AAAAAAAAAAAAAAAAAAAAAA.png", "/badge/AAAAAAAAAAAAAAAAAAAAAA.svg"} {
		expect(t, e.public(bad), 404)
	}
	expect(t, e.do("POST", "/api/jobs/999/badge", nil), 404)
	// A token never sees the badge URL.
	r = e.do("POST", "/api/api-tokens", map[string]any{"name": "t"})
	var tok apiTokenDTO
	r.json(t, &tok)
	expect(t, e.do("POST", path, nil), 200)
	if r := e.bearer("GET", "/api/jobs/"+itoa(id), tok.Token, ""); strings.Contains(string(r.body), "/badge/") {
		t.Fatal("badge URL shown to a token")
	}
}
