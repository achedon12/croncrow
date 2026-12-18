package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPushChannelSecretsAreMasked(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var sent []string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { sent = append(sent, r.URL.Path) }))
	defer fake.Close()
	e.server.Monitor.Sender.TelegramAPI = fake.URL
	e.server.Monitor.Sender.PushoverAPI = fake.URL

	tgToken := "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11"
	userKey := "uQiRzpo4DXghDmr9QzzfQu27cmVRsG"
	var got channelJSON
	r := e.do("POST", "/api/channels", map[string]any{"name": "tg", "type": "telegram", "config": map[string]string{"token": tgToken, "chat_id": "42"}, "events": []string{"failure"}})
	expect(t, r, 201)
	r.json(t, &got)
	if got.Config["token"] != secretMask || got.Config["chat_id"] != "42" || strings.Contains(string(r.body), "ABC-DEF") {
		t.Fatalf("telegram = %s", r.body)
	}
	tgPath := "/api/channels/" + itoa(got.ID)
	expect(t, e.do("POST", tgPath+"/test", nil), 204)
	if len(sent) != 1 || sent[0] != "/bot"+tgToken+"/sendMessage" {
		t.Fatalf("sent = %v", sent)
	}
	// The masked token is kept on save.
	expect(t, e.do("PUT", tgPath, map[string]any{"name": "tg", "type": "telegram", "config": map[string]string{"token": secretMask, "chat_id": "43"}, "events": []string{"failure"}}), 200)
	if ch, _ := e.server.Store.ChannelByID(t.Context(), got.ID); ch.Config["token"] != tgToken || ch.Config["chat_id"] != "43" {
		t.Fatalf("stored = %+v", ch.Config)
	}
	// Never carried over to another type.
	expect(t, e.do("PUT", tgPath, map[string]any{"name": "tg", "type": "gotify", "config": map[string]string{"url": "https://gotify.example.com", "token": secretMask}, "events": []string{"failure"}}), 400)

	r = e.do("POST", "/api/channels", map[string]any{"name": "po", "type": "pushover", "config": map[string]string{"token": "azGDORePK8gMaC0QOYAMyEEuzJnyUi", "user_key": userKey}, "events": []string{"failure"}})
	expect(t, r, 201)
	r.json(t, &got)
	if got.Config["user_key"] != secretMask || got.Config["token"] != secretMask || strings.Contains(string(r.body), userKey) {
		t.Fatalf("pushover = %s", r.body)
	}
	var list []channelJSON
	r = e.do("GET", "/api/channels", nil)
	r.json(t, &list)
	if strings.Contains(string(r.body), userKey) || strings.Contains(string(r.body), "ABC-DEF") {
		t.Fatalf("list leaks a secret: %s", r.body)
	}

	r = e.do("POST", "/api/channels", map[string]any{"name": "mx", "type": "matrix", "config": map[string]string{"url": "https://matrix.example.org", "token": "syt_secret", "room_id": "!r:example.org"}, "events": []string{"failure"}})
	expect(t, r, 201)
	r.json(t, &got)
	if got.Config["token"] != secretMask || got.Config["room_id"] != "!r:example.org" {
		t.Fatalf("matrix = %s", r.body)
	}
	// A kept token stays with its homeserver only.
	path := "/api/channels/" + itoa(got.ID)
	expect(t, e.do("PUT", path, map[string]any{"name": "mx", "type": "matrix", "config": map[string]string{"url": "https://evil.example.net", "token": secretMask, "room_id": "!r:example.org"}, "events": []string{"failure"}}), 400)
}

type channelJSON struct {
	ID     int64             `json:"id"`
	Config map[string]string `json:"config"`
}
