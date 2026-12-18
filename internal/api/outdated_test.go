package api

import (
	"testing"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/version"
)

func TestAgentOutdated(t *testing.T) {
	for _, c := range []struct {
		agent, server string
		want          bool
	}{
		{"0.1.0", "0.2.0", true},
		{"v0.1.9", "0.2.0", true},
		{"0.2.0", "0.2.0", false},
		{"0.3.0", "0.2.0", false},
		{"0.2.0-rc.1", "0.2.0", false},
		{"0.9.9", "1.0.0", true},
		{"1.0.10", "1.0.9", false},
		{"dev", "0.2.0", false},
		{"0.1.0", "dev", false},
		{"", "0.2.0", false},
		{"1.2", "1.3.0", false},
	} {
		if got := agentOutdated(c.agent, c.server); got != c.want {
			t.Errorf("agentOutdated(%q, %q) = %v", c.agent, c.server, got)
		}
	}
}

func TestOutdatedAgentHost(t *testing.T) {
	e := newEnv(t)
	e.setup()
	_, key := e.enroll()
	expect(t, e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1", Timezone: "UTC", AgentVersion: "0.1.0"}}), 200)
	var hosts []hostDTO
	e.do("GET", "/api/hosts", nil).json(t, &hosts)
	if hosts[0].AgentOutdated || hosts[0].UpgradeCommand != "" {
		t.Fatalf("a development server flags agents: %+v", hosts[0])
	}
	version.Version = "0.2.0"
	defer func() { version.Version = "dev" }()
	e.do("GET", "/api/hosts", nil).json(t, &hosts)
	if !hosts[0].AgentOutdated || hosts[0].UpgradeCommand != "curl -fsSL '"+e.srv.URL+"/install.sh' | sudo sh" {
		t.Fatalf("host = %+v", hosts[0])
	}
	var h hostDTO
	e.do("GET", "/api/hosts/"+itoa(hosts[0].ID), nil).json(t, &h)
	if !h.AgentOutdated {
		t.Fatal("host page")
	}
}
