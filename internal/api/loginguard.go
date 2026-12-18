package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// Login throttling. Failed logins are limited per client address and per
// address and email (hard limits, 429). Failures on one email from all
// addresses together only slow down: past loginSoftCap failures in the
// window, that email accepts one attempt per loginBackoff from a browser
// it does not know. A browser that logged in to the account before carries
// a signed device cookie and is not slowed down, so an attacker spreading
// guesses over many addresses can neither lock the admin out nor guess
// fast.
const (
	loginWindow   = 15 * time.Minute
	loginSoftCap  = 20
	loginBackoff  = 10 * time.Second
	deviceCookie  = "croncrow_device"
	deviceDays    = 365
	deviceKeyName = "device_cookie_key"
)

type loginGuard struct {
	mu    sync.Mutex
	fails map[string][]time.Time
	next  map[string]time.Time
}

// allow reports whether an attempt on email from an unknown device may go
// on, and if not how long to wait.
func (g *loginGuard) allow(email string, now time.Time) (bool, time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.prune(email, now)) < loginSoftCap {
		return true, 0
	}
	if n := g.next[email]; now.Before(n) {
		return false, n.Sub(now)
	}
	g.next[email] = now.Add(loginBackoff)
	return true, 0
}

func (g *loginGuard) fail(email string, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.fails == nil {
		g.fails, g.next = map[string][]time.Time{}, map[string]time.Time{}
	}
	if len(g.fails) > 10000 {
		for k := range g.fails {
			g.prune(k, now)
		}
	}
	g.fails[email] = append(g.prune(email, now), now)
}

func (g *loginGuard) reset(email string) {
	g.mu.Lock()
	delete(g.fails, email)
	delete(g.next, email)
	g.mu.Unlock()
}

// prune drops failures older than the window; the caller holds g.mu.
func (g *loginGuard) prune(email string, now time.Time) []time.Time {
	h := g.fails[email]
	i := 0
	for i < len(h) && now.Sub(h[i]) >= loginWindow {
		i++
	}
	h = h[i:]
	if len(h) == 0 {
		delete(g.fails, email)
		delete(g.next, email)
		return nil
	}
	g.fails[email] = h
	return h
}

// deviceKey is the key signing device cookies, created once and kept in
// the settings table.
func (s *Server) deviceKey(ctx context.Context) []byte {
	s.deviceMu.Lock()
	defer s.deviceMu.Unlock()
	if s.deviceKeyCache != nil {
		return s.deviceKeyCache
	}
	if k, err := hex.DecodeString(s.Store.Setting(ctx, deviceKeyName, "")); err == nil && len(k) == 32 {
		s.deviceKeyCache = k
		return k
	}
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	if err := s.Store.SetSetting(ctx, deviceKeyName, hex.EncodeToString(k)); err != nil {
		return k // valid until a restart
	}
	s.deviceKeyCache = k
	return k
}

func (s *Server) deviceMAC(ctx context.Context, payload string) string {
	m := hmac.New(sha256.New, s.deviceKey(ctx))
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// setDeviceCookie marks this browser as one that logged in to u.
func (s *Server) setDeviceCookie(w http.ResponseWriter, r *http.Request, u *store.User) {
	exp := time.Now().Add(deviceDays * 24 * time.Hour)
	payload := strconv.FormatInt(u.ID, 10) + "." + strconv.FormatInt(exp.Unix(), 10)
	http.SetCookie(w, &http.Cookie{
		Name: deviceCookie, Value: payload + "." + s.deviceMAC(r.Context(), payload), Path: "/api/login",
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: s.secureCookie(r), Expires: exp, MaxAge: deviceDays * 24 * 3600,
	})
}

// knownDevice reports whether the request carries a valid device cookie
// for the user.
func (s *Server) knownDevice(r *http.Request, u *store.User) bool {
	c, err := r.Cookie(deviceCookie)
	if err != nil || u == nil {
		return false
	}
	i := strings.LastIndexByte(c.Value, '.')
	if i < 0 {
		return false
	}
	payload, mac := c.Value[:i], c.Value[i+1:]
	id, exp, ok := strings.Cut(payload, ".")
	if !ok || id != strconv.FormatInt(u.ID, 10) {
		return false
	}
	if e, err := strconv.ParseInt(exp, 10, 64); err != nil || time.Now().Unix() > e {
		return false
	}
	return hmac.Equal([]byte(mac), []byte(s.deviceMAC(r.Context(), payload)))
}
