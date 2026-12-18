package api

import (
	"fmt"
	"testing"
	"time"
)

func TestPendingSignInsOnePerAccount(t *testing.T) {
	e := newEnv(t)
	e.setup()
	setupTOTP(t, e, "correct horse battery")
	for range 4 {
		expect(t, e.fresh().do("POST", "/api/login", map[string]string{"email": "admin@example.com", "password": "correct horse battery"}), 200)
	}
	if n := e.server.loginFlows.size(); n != 1 {
		t.Fatalf("pending sign-ins = %d, want 1", n)
	}
}

func TestPendingSignInsBoundedPerAddress(t *testing.T) {
	f := newTwoFactorFlows()
	exp := time.Now().Add(time.Minute)
	for i := range 100 {
		if !f.putLogin(fmt.Sprint("a", i), &twoFactorFlow{userID: int64(i), expires: exp, ip: "198.51.100.7"}) {
			t.Fatal("refused")
		}
	}
	if n := f.size(); n != maxPendingPerIP {
		t.Fatalf("flows of one address = %d, want %d", n, maxPendingPerIP)
	}
	// The newest ones stay, and other addresses still get in.
	if !f.with("a99", func(*twoFactorFlow) bool { return true }) || f.with("a0", func(*twoFactorFlow) bool { return true }) {
		t.Fatal("the oldest flow of the address must be the one dropped")
	}
	if !f.putLogin("b", &twoFactorFlow{userID: 1000, expires: exp, ip: "203.0.113.9"}) || f.size() != maxPendingPerIP+1 {
		t.Fatal("another address was blocked")
	}
}

func TestPendingFlowsExpireStrictly(t *testing.T) {
	f := newTwoFactorFlows()
	now := time.Now()
	f.now = func() time.Time { return now }
	f.putLogin("k", &twoFactorFlow{userID: 1, expires: now.Add(time.Minute), ip: "x"})
	now = now.Add(time.Minute)
	if f.with("k", func(*twoFactorFlow) bool { return true }) {
		t.Fatal("an expired flow was used")
	}
	f.put("old", &twoFactorFlow{expires: now.Add(time.Second)})
	now = now.Add(time.Hour)
	f.put("new", &twoFactorFlow{expires: now.Add(time.Minute)})
	if f.size() != 1 {
		t.Fatalf("expired flows kept: %d", f.size())
	}
}

func TestPasskeySetupUnaffectedBySignInFlood(t *testing.T) {
	e := newEnv(t)
	e.setup()
	exp := time.Now().Add(time.Hour)
	for i := range maxTwoFactorFlows {
		e.server.loginFlows.putLogin(fmt.Sprint("flood", i), &twoFactorFlow{userID: int64(i + 100), expires: exp, ip: fmt.Sprint("ip", i)})
	}
	if e.server.loginFlows.size() != maxTwoFactorFlows {
		t.Fatal("flood not in place")
	}
	expect(t, e.do("POST", "/api/account/2fa/passkeys/options", map[string]string{"current_password": "correct horse battery"}, "Origin", e.srv.URL), 200)
}

func TestAbandonedSecondStepsCountAgainstTheAddress(t *testing.T) {
	e := newEnv(t)
	e.setup()
	secret, _ := setupTOTP(t, e, "correct horse battery")
	login := map[string]string{"email": "admin@example.com", "password": "correct horse battery"}
	// The setup took one attempt of the address's ten, the second step
	// below takes another.
	for range 7 {
		expect(t, e.fresh().do("POST", "/api/login", login), 200)
	}
	// A second step that succeeds forgives the address.
	b := e.fresh()
	expect(t, b.do("POST", "/api/login", login), 200)
	expect(t, b.do("POST", "/api/login/2fa", map[string]string{"code": codeAfter(secret, 1)}), 204)
	for range 10 {
		expect(t, e.fresh().do("POST", "/api/login", login), 200)
	}
	// Ten abandoned ones are not.
	expect(t, e.fresh().do("POST", "/api/login", login), 429)
}
