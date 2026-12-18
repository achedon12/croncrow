package api

import "testing"

func TestAnonymousStatsAPI(t *testing.T) {
	e := newEnv(t)
	expect(t, e.do("GET", "/api/stats", nil), 401)
	e.setup()
	// Development builds are off until told to; turn the default on.
	e.server.Stats.ByDefault = true
	var st statsDTO
	e.do("GET", "/api/stats", nil).json(t, &st)
	if !st.Enabled || !st.Notice || st.Source != "default" || st.Body == nil || st.Body.Project != "croncrow" || st.URL != "https://stats.leoderoin.fr/v1/ping" || st.Last != nil {
		t.Fatalf("stats = %+v", st)
	}
	expect(t, e.do("PUT", "/api/stats", map[string]any{}), 400)
	r := e.do("PUT", "/api/stats", map[string]any{"enabled": false})
	expect(t, r, 200)
	r.json(t, &st)
	if st.Enabled || st.Notice || st.Body != nil || st.Source != "owner" {
		t.Fatalf("off = %+v", st)
	}
	expect(t, e.do("PUT", "/api/stats", map[string]any{"enabled": true}), 200)
	expect(t, e.do("POST", "/api/stats/dismiss", nil), 204)

	e.server.Stats.Env.FromEnv = true
	expect(t, e.do("PUT", "/api/stats", map[string]any{"enabled": false}), 409)
	e.do("GET", "/api/stats", nil).json(t, &st)
	if st.Source != "env" || st.Notice {
		t.Fatalf("env = %+v", st)
	}
}

func TestStatsConfig(t *testing.T) {
	if _, err := ConfigFromEnv(func(k string) string {
		if k == "CRONCROW_STATS_URL" {
			return "http://stats.example.com"
		}
		return ""
	}); err == nil {
		t.Fatal("a plain http stats URL was accepted")
	}
}
