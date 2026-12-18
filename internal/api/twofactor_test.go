package api

import (
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/webauthn"
	"github.com/achedon12/croncrow/internal/webauthn/webauthntest"
)

// codeAfter is the authenticator code steps time steps from now (the
// current step is spent by the setup).
func codeAfter(secret string, steps int) string {
	return auth.TOTPCode(secret, time.Now().Add(time.Duration(steps)*30*time.Second))
}

// fresh is a new browser without any cookie.
func (e *testEnv) fresh() *testEnv {
	jar, _ := cookiejar.New(nil)
	return &testEnv{t: e.t, srv: e.srv, server: e.server, client: &http.Client{Jar: jar}}
}

// signedIn reads the CSRF token of the browser's session.
func (e *testEnv) signedIn() *testEnv {
	var s sessionDTO
	expect(e.t, e.do("GET", "/api/session", nil), 200)
	e.do("GET", "/api/session", nil).json(e.t, &s)
	e.csrf = s.CSRFToken
	return e
}

// setupTOTP turns an authenticator app on for the browser's account and
// returns its secret and recovery codes.
func setupTOTP(t *testing.T, b *testEnv, password string) (string, []string) {
	t.Helper()
	var setup totpSetupDTO
	r := b.do("POST", "/api/account/2fa/totp", map[string]string{"current_password": password})
	expect(t, r, 200)
	r.json(t, &setup)
	if setup.Secret == "" || len(setup.QR) < 21 || len(setup.QR[0]) != len(setup.QR) {
		t.Fatalf("setup = %+v", setup)
	}
	var codes recoveryCodesDTO
	r = b.do("POST", "/api/account/2fa/totp/confirm", map[string]string{"code": auth.TOTPCode(setup.Secret, time.Now())})
	expect(t, r, 200)
	r.json(t, &codes)
	return setup.Secret, codes.RecoveryCodes
}

func TestTwoFactorTOTPAndRecoveryCodes(t *testing.T) {
	e := newEnv(t)
	e.setup()
	// Many sign-ins from one address: the limits have their own test.
	e.server.loginLimiter = auth.NewLimiter(1000, time.Minute)
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer", "password": "long enough pw"}), 201)
	v := e.as("v@example.com", "long enough pw")

	var st twoFactorDTO
	v.do("GET", "/api/account/2fa", nil).json(t, &st)
	if st.TOTP || !st.Available || st.Required || len(st.Passkeys) != 0 {
		t.Fatalf("state = %+v", st)
	}
	expect(t, v.do("POST", "/api/account/2fa/totp", map[string]string{"current_password": "wrong password"}), 403)
	expect(t, v.do("POST", "/api/account/2fa/totp/confirm", map[string]string{"code": "123456"}), 409)
	expect(t, v.do("POST", "/api/account/2fa/totp", map[string]string{"current_password": "long enough pw"}), 200)
	expect(t, v.do("POST", "/api/account/2fa/totp/confirm", map[string]string{"code": "000000"}), 400)
	secret, codes := setupTOTP(t, v, "long enough pw")
	if len(codes) != auth.RecoveryCodeCount {
		t.Fatalf("recovery codes = %v", codes)
	}
	var users []userDTO
	e.do("GET", "/api/users", nil).json(t, &users)
	if !users[1].TwoFactor || users[0].TwoFactor {
		t.Fatalf("users = %+v", users)
	}

	// The password alone no longer opens a session.
	b := e.fresh()
	r := b.do("POST", "/api/login", map[string]string{"email": "v@example.com", "password": "long enough pw"})
	expect(t, r, 200)
	var pending map[string]twoFactorMethods
	r.json(t, &pending)
	if m := pending["two_factor"]; !m.TOTP || m.Passkey || !m.Recovery {
		t.Fatalf("methods = %+v", pending)
	}
	expect(t, b.do("GET", "/api/session", nil), 401)
	expect(t, b.do("POST", "/api/login/2fa", map[string]string{"code": "000000"}), 401)
	// The code of the step used at setup is spent: the next one works.
	expect(t, b.do("POST", "/api/login/2fa", map[string]string{"code": auth.TOTPCode(secret, time.Now())}), 401)
	next := auth.TOTPCode(secret, time.Now().Add(30*time.Second))
	expect(t, b.do("POST", "/api/login/2fa", map[string]string{"code": next}), 204)
	b.signedIn()
	// The pending sign-in is gone, and the same code is refused next time.
	expect(t, b.do("POST", "/api/login/2fa", map[string]string{"code": next}), 410)
	c := e.fresh()
	expect(t, c.do("POST", "/api/login", map[string]string{"email": "v@example.com", "password": "long enough pw"}), 200)
	expect(t, c.do("POST", "/api/login/2fa", map[string]string{"code": next}), 401)

	// A recovery code works once.
	expect(t, c.do("POST", "/api/login/2fa", map[string]string{"recovery_code": codes[0]}), 204)
	d := e.fresh()
	expect(t, d.do("POST", "/api/login", map[string]string{"email": "v@example.com", "password": "long enough pw"}), 200)
	expect(t, d.do("POST", "/api/login/2fa", map[string]string{"recovery_code": codes[0]}), 401)
	v.do("GET", "/api/account/2fa", nil).json(t, &st)
	if !st.TOTP || st.RecoveryCodesLeft != auth.RecoveryCodeCount-1 {
		t.Fatalf("state = %+v", st)
	}

	// Too many wrong codes end the pending sign-in.
	f := e.fresh()
	expect(t, f.do("POST", "/api/login", map[string]string{"email": "v@example.com", "password": "long enough pw"}), 200)
	for range twoFactorAttempts {
		expect(t, f.do("POST", "/api/login/2fa", map[string]string{"code": "000000"}), 401)
	}
	expect(t, f.do("POST", "/api/login/2fa", map[string]string{"recovery_code": codes[1]}), 410)

	// New codes replace the old ones.
	var fresh recoveryCodesDTO
	r = v.do("POST", "/api/account/2fa/recovery-codes", map[string]string{"current_password": "long enough pw"})
	expect(t, r, 200)
	r.json(t, &fresh)
	g := e.fresh()
	expect(t, g.do("POST", "/api/login", map[string]string{"email": "v@example.com", "password": "long enough pw"}), 200)
	expect(t, g.do("POST", "/api/login/2fa", map[string]string{"recovery_code": codes[2]}), 401)
	expect(t, g.do("POST", "/api/login/2fa", map[string]string{"recovery_code": fresh.RecoveryCodes[0]}), 204)

	// Turning the app off needs the password; the codes go with it.
	expect(t, v.do("DELETE", "/api/account/2fa/totp", map[string]string{"current_password": "nope nope nope"}), 403)
	expect(t, v.do("DELETE", "/api/account/2fa/totp", map[string]string{"current_password": "long enough pw"}), 204)
	v.do("GET", "/api/account/2fa", nil).json(t, &st)
	if st.TOTP || st.RecoveryCodesLeft != 0 {
		t.Fatalf("state = %+v", st)
	}
	expect(t, e.fresh().do("POST", "/api/login", map[string]string{"email": "v@example.com", "password": "long enough pw"}), 204)

	// Everything was recorded, no secret with it.
	var audit struct {
		Items []struct {
			Action  string `json:"action"`
			Details string `json:"details"`
		} `json:"items"`
	}
	e.do("GET", "/api/audit", nil).json(t, &audit)
	seen := map[string]bool{}
	for _, a := range audit.Items {
		seen[a.Action] = true
	}
	for _, a := range []string{"account.totp_on", "account.totp_off", "account.recovery_codes"} {
		if !seen[a] {
			t.Errorf("%s not in the audit log: %+v", a, audit.Items)
		}
	}
}

func TestTwoFactorPasskeys(t *testing.T) {
	e := newEnv(t)
	e.setup()
	origin := e.srv.URL
	u, _ := url.Parse(origin)
	rpID := u.Hostname()
	key := webauthntest.New()

	expect(t, e.do("POST", "/api/account/2fa/passkeys/options", map[string]string{"current_password": "correct horse battery"}), 400) // no Origin
	var opts passkeyCreationOptions
	r := e.do("POST", "/api/account/2fa/passkeys/options", map[string]string{"current_password": "correct horse battery"}, "Origin", origin)
	expect(t, r, 200)
	r.json(t, &opts)
	if opts.RPID != rpID || opts.UserName != "admin@example.com" || len(opts.Algorithms) == 0 {
		t.Fatalf("options = %+v", opts)
	}
	ch, _ := webauthn.DecodeID(opts.Challenge)
	cd, att := key.Register(rpID, origin, ch)
	body := map[string]string{"name": "YubiKey", "client_data_json": webauthntest.B64(cd), "attestation_object": webauthntest.B64(att)}
	expect(t, e.do("POST", "/api/account/2fa/passkeys", body, "Origin", origin), 201)
	// The challenge is spent.
	expect(t, e.do("POST", "/api/account/2fa/passkeys", body, "Origin", origin), 409)
	var st twoFactorDTO
	e.do("GET", "/api/account/2fa", nil).json(t, &st)
	if len(st.Passkeys) != 1 || st.Passkeys[0].Name != "YubiKey" || st.RecoveryCodesLeft != auth.RecoveryCodeCount {
		t.Fatalf("state = %+v", st)
	}

	b := e.fresh()
	r = b.do("POST", "/api/login", map[string]string{"email": "admin@example.com", "password": "correct horse battery"})
	expect(t, r, 200)
	expect(t, b.do("POST", "/api/login/2fa/passkey", map[string]string{"id": "x"}, "Origin", origin), 400)
	var ro passkeyRequestOptions
	r = b.do("POST", "/api/login/2fa/passkey/options", nil, "Origin", origin)
	expect(t, r, 200)
	r.json(t, &ro)
	if len(ro.AllowCredentials) != 1 || ro.AllowCredentials[0] != webauthntest.B64(key.ID) {
		t.Fatalf("request options = %+v", ro)
	}
	ch, _ = webauthn.DecodeID(ro.Challenge)
	// Signed for another site: refused, and the challenge is spent.
	cd, ad, sig := key.Sign("evil.example", origin, ch)
	assertion := map[string]string{"id": webauthntest.B64(key.ID), "client_data_json": webauthntest.B64(cd),
		"authenticator_data": webauthntest.B64(ad), "signature": webauthntest.B64(sig)}
	expect(t, b.do("POST", "/api/login/2fa/passkey", assertion, "Origin", origin), 401)
	r = b.do("POST", "/api/login/2fa/passkey/options", nil, "Origin", origin)
	r.json(t, &ro)
	ch, _ = webauthn.DecodeID(ro.Challenge)
	cd, ad, sig = key.Sign(rpID, origin, ch)
	assertion = map[string]string{"id": webauthntest.B64(key.ID), "client_data_json": webauthntest.B64(cd),
		"authenticator_data": webauthntest.B64(ad), "signature": webauthntest.B64(sig)}
	expect(t, b.do("POST", "/api/login/2fa/passkey", assertion, "Origin", origin), 204)
	b.signedIn()
	expect(t, b.do("GET", "/api/jobs", nil), 200)

	// Removing it needs the password.
	id := st.Passkeys[0].ID
	path := "/api/account/2fa/passkeys/" + itoa(id)
	expect(t, e.do("DELETE", path, map[string]string{"current_password": "nope nope nope"}), 403)
	expect(t, e.do("DELETE", path, map[string]string{"current_password": "correct horse battery"}), 204)
	expect(t, e.do("DELETE", path, map[string]string{"current_password": "correct horse battery"}), 404)
}

func TestRequireTwoFactor(t *testing.T) {
	e := newEnv(t)
	e.setup()
	expect(t, e.do("PUT", "/api/settings", map[string]bool{"require_2fa": true}), 409)
	setupTOTP(t, e, "correct horse battery")
	expect(t, e.do("PUT", "/api/settings", map[string]bool{"require_2fa": true}), 200)

	expect(t, e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer", "password": "long enough pw"}), 201)
	v := e.as("v@example.com", "long enough pw")
	var s sessionDTO
	v.do("GET", "/api/session", nil).json(t, &s)
	if !s.TwoFactorSetupRequired {
		t.Fatalf("session = %+v", s)
	}
	r := v.do("GET", "/api/jobs", nil)
	expect(t, r, 403)
	expect(t, v.do("GET", "/api/account/2fa", nil), 200)
	setupTOTP(t, v, "long enough pw")
	expect(t, v.do("GET", "/api/jobs", nil), 200)
	// The last factor cannot go while the server requires one.
	expect(t, v.do("DELETE", "/api/account/2fa/totp", map[string]string{"current_password": "long enough pw"}), 409)

	// An admin resets the factors of someone who lost them: their
	// sessions end, and they set one up again at the next sign-in.
	var users []userDTO
	e.do("GET", "/api/users", nil).json(t, &users)
	expect(t, v.do("POST", "/api/users/"+itoa(users[1].ID)+"/2fa/reset", nil), 403)
	expect(t, e.do("POST", "/api/users/"+itoa(users[0].ID)+"/2fa/reset", nil), 409)
	expect(t, e.do("POST", "/api/users/"+itoa(users[1].ID)+"/2fa/reset", nil), 204)
	expect(t, v.do("GET", "/api/session", nil), 401)
	v = e.as("v@example.com", "long enough pw")
	expect(t, v.do("GET", "/api/jobs", nil), 403)
}
