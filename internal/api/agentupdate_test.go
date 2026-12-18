package api

import (
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
	"github.com/achedon12/croncrow/internal/version"
)

func (e *testEnv) agentUpdate(id int64) agentUpdateDTO {
	e.t.Helper()
	var d agentUpdateDTO
	r := e.do("GET", "/api/hosts/"+itoa(id)+"/agent-update", nil)
	expect(e.t, r, 200)
	r.json(e.t, &d)
	return d
}

func (e *testEnv) auditActionsList() []string {
	e.t.Helper()
	var list paged[store.AuditEntry]
	e.do("GET", "/api/audit?per_page=200", nil).json(e.t, &list)
	out := []string{}
	for _, a := range list.Items {
		out = append(out, a.Action)
	}
	return out
}

func TestAgentUpdate(t *testing.T) {
	e := newEnv(t)
	e.setup()
	_, key := e.enroll()
	beat := func(info protocol.HostInfo, st *protocol.UpdateStatus) protocol.HeartbeatResponse {
		t.Helper()
		info.Hostname, info.Timezone = "web-1", "UTC"
		r := e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: info, Update: st})
		expect(t, r, 200)
		var hb protocol.HeartbeatResponse
		r.json(t, &hb)
		return hb
	}
	// A 0.4.0 agent: no self_update field, never updated.
	beat(protocol.HostInfo{AgentVersion: "0.4.0"}, nil)
	var hosts []hostDTO
	e.do("GET", "/api/hosts", nil).json(t, &hosts)
	id := hosts[0].ID

	// A development server has no release to offer.
	if d := e.agentUpdate(id); d.CanUpdate || d.Reason != "unreleased" {
		t.Fatalf("dev server: %+v", d)
	}
	version.Version = "0.5.0"
	defer func() { version.Version = "dev" }()
	if d := e.agentUpdate(id); d.CanUpdate || d.Reason != "disabled" || d.TargetVersion != "0.5.0" {
		t.Fatalf("old agent: %+v", d)
	}
	expect(t, e.do("POST", "/api/hosts/"+itoa(id)+"/agent-update", nil), 409)

	beat(protocol.HostInfo{AgentVersion: "0.5.0", SelfUpdate: true}, nil)
	if d := e.agentUpdate(id); d.CanUpdate || d.Reason != "current" || !d.SelfUpdate {
		t.Fatalf("current agent: %+v", d)
	}
	beat(protocol.HostInfo{AgentVersion: "0.4.1", SelfUpdate: true}, nil)
	if d := e.agentUpdate(id); !d.CanUpdate || d.Update != nil {
		t.Fatalf("outdated agent: %+v", d)
	}

	// Admins only: not a viewer, not an API token, not cross-site.
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer", "password": "long enough pw"}), 201)
	viewer := e.as("v@example.com", "long enough pw")
	expect(t, viewer.do("POST", "/api/hosts/"+itoa(id)+"/agent-update", nil), 403)
	expect(t, viewer.do("GET", "/api/hosts/"+itoa(id)+"/agent-update", nil), 200)
	r := e.do("POST", "/api/api-tokens", map[string]any{"name": "ro"})
	var tok apiTokenDTO
	r.json(t, &tok)
	expect(t, e.bearer("POST", "/api/hosts/"+itoa(id)+"/agent-update", tok.Token, ""), 401)
	expect(t, e.bearer("GET", "/api/hosts/"+itoa(id)+"/agent-update", tok.Token, ""), 200)
	expect(t, e.do("POST", "/api/hosts/"+itoa(id)+"/agent-update", nil, "Origin", "https://evil.example"), 403)
	expect(t, e.do("POST", "/api/hosts/999999/agent-update", nil), 404)

	r = e.do("POST", "/api/hosts/"+itoa(id)+"/agent-update", nil)
	expect(t, r, 202)
	var d agentUpdateDTO
	r.json(t, &d)
	if d.CanUpdate || d.Reason != "in_progress" || d.Update == nil || d.Update.State != protocol.UpdatePending ||
		d.Update.Version != "0.5.0" || d.Update.RequestedBy != "admin@example.com" {
		t.Fatalf("requested: %+v %+v", d, d.Update)
	}
	expect(t, e.do("POST", "/api/hosts/"+itoa(id)+"/agent-update", nil), 409)
	if !contains(e.auditActionsList(), "host.agent_update") {
		t.Errorf("audit = %v", e.auditActionsList())
	}

	// Delivered once, with the version only.
	hb := beat(protocol.HostInfo{AgentVersion: "0.4.1", SelfUpdate: true}, nil)
	if len(hb.Instructions) != 1 || hb.Instructions[0].Type != protocol.InstructionSelfUpdate || hb.Instructions[0].Version != "0.5.0" {
		t.Fatalf("instructions = %+v", hb.Instructions)
	}
	if strings.Contains(string(e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1",
		AgentVersion: "0.4.1", SelfUpdate: true}}).body), "self_update\"") {
		t.Error("the instruction was sent twice")
	}

	// Progress: a report about another version is ignored, messages are
	// bounded, and the new version running means done.
	beat(protocol.HostInfo{AgentVersion: "0.4.1", SelfUpdate: true}, &protocol.UpdateStatus{Version: "0.9.0", State: protocol.UpdateFailed, Message: "x"})
	if u := e.agentUpdate(id).Update; u.State != protocol.UpdatePending {
		t.Errorf("other version: %+v", u)
	}
	beat(protocol.HostInfo{AgentVersion: "0.4.1", SelfUpdate: true}, &protocol.UpdateStatus{Version: "0.5.0", State: protocol.UpdateVerifying,
		Message: "checking\nthe " + strings.Repeat("é", 400)})
	if u := e.agentUpdate(id).Update; u.State != protocol.UpdateVerifying || len(u.Message) > 300 || strings.Contains(u.Message, "\n") {
		t.Errorf("verifying: %+v", u)
	}
	beat(protocol.HostInfo{AgentVersion: "0.4.1", SelfUpdate: true}, &protocol.UpdateStatus{Version: "0.5.0", State: "bogus"})
	if u := e.agentUpdate(id).Update; u.State != protocol.UpdateVerifying {
		t.Errorf("unknown state stored: %+v", u)
	}
	beat(protocol.HostInfo{AgentVersion: "0.5.0", SelfUpdate: true}, nil)
	if d := e.agentUpdate(id); d.Update.State != protocol.UpdateDone || d.Reason != "current" {
		t.Errorf("done: %+v %+v", d, d.Update)
	}

	// A refusal from the agent fails the update, with its message.
	version.Version = "0.6.0"
	expect(t, e.do("POST", "/api/hosts/"+itoa(id)+"/agent-update", nil), 202)
	hb = beat(protocol.HostInfo{AgentVersion: "0.5.0", SelfUpdate: true}, nil)
	expect(t, e.agent(key, "/instructions/"+itoa(hb.Instructions[0].ID)+"/result",
		protocol.InstructionResult{OK: false, Error: "the binary belongs to the croncrow-agent package"}), 204)
	if u := e.agentUpdate(id).Update; u.State != protocol.UpdateFailed || !strings.Contains(u.Message, "package") {
		t.Errorf("refused: %+v", u)
	}
	// Failed: it can be requested again.
	if d := e.agentUpdate(id); !d.CanUpdate {
		t.Errorf("after a failure: %+v", d)
	}
}
