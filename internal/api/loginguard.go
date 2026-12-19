package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// Login throttling. Attempts are limited per client address (IPv6
// grouped by /64), and per address and email (hard limits, 429). On top of
// that, each email has a backoff for browsers it does not know: after n
// consecutive failures, the next attempt waits 2^(n-1) seconds (at most
// loginMaxBackoff), and after loginDailyCap failures in a day the email
// takes no more attempts from unknown browsers that day. A browser that
// logged in to the account before carries a signed device cookie and skips
// the backoff, so the admin is never locked out of their own browser while
// guesses spread over many addresses stay slow. A successful login resets
// the email's backoff.
const (
	loginWindow     = 15 * time.Minute
	loginMaxBackoff = 15 * time.Minute
	loginDailyCap   = 100
	deviceCookie    = "croncrow_device"
	deviceDays      = 365
	deviceKeyName   = "device_cookie_key"
)

type loginAccount struct {
	inFlight    bool      // an unknown-browser attempt is being checked
	consecutive int       // failures since the last success
	next        time.Time // no attempt from an unknown browser before
	day         time.Time // start of the daily window
	dayFails    int
}

type loginGuard struct {
	mu       sync.Mutex
	accounts map[string]*loginAccount
}

func loginDelay(failures int) time.Duration {
	if failures <= 0 {
		return 0
	}
	if failures > 20 {
		return loginMaxBackoff
	}
	return min(time.Duration(1<<(failures-1))*time.Second, loginMaxBackoff)
}

// allow reports whether an attempt on email from an unknown browser may
// go on, and if not how long to wait. An allowed attempt is reserved under
// the lock: only one such attempt per email is checked at a time, and it
// takes the backoff slot, so parallel attempts cannot all get through
// before a failure is recorded. Each allowed attempt must end with
// fail(email, now, true) or reset(email).
func (g *loginGuard) allow(email string, now time.Time) (bool, time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	a := g.account(email, now)
	if now.Sub(a.day) >= 24*time.Hour {
		a.day, a.dayFails = now, 0
	}
	if a.dayFails >= loginDailyCap {
		return false, a.day.Add(24 * time.Hour).Sub(now)
	}
	if a.inFlight {
		return false, time.Second
	}
	if now.Before(a.next) {
		return false, a.next.Sub(now)
	}
	a.inFlight = true
	a.next = now.Add(loginDelay(a.consecutive))
	return true, 0
}

// account returns the email's entry, creating it; the caller holds g.mu.
func (g *loginGuard) account(email string, now time.Time) *loginAccount {
	if g.accounts == nil {
		g.accounts = map[string]*loginAccount{}
	}
	a := g.accounts[email]
	if a == nil {
		if len(g.accounts) >= 10000 {
			for k, o := range g.accounts {
				if !o.inFlight && now.Sub(o.day) >= 24*time.Hour && !now.Before(o.next) {
					delete(g.accounts, k)
				}
			}
		}
		a = &loginAccount{day: now}
		g.accounts[email] = a
	}
	return a
}

// fail records a failed attempt; reserved is true when allow let it in.
func (g *loginGuard) fail(email string, now time.Time, reserved bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	a := g.account(email, now)
	if reserved {
		a.inFlight = false
	}
	if now.Sub(a.day) >= 24*time.Hour {
		a.day, a.dayFails = now, 0
	}
	a.consecutive++
	a.dayFails++
	if n := now.Add(loginDelay(a.consecutive)); n.After(a.next) {
		a.next = n
	}
}

// release ends an attempt that allow let in without counting it as a
// failure, when it could not be checked (the directory was unreachable).
func (g *loginGuard) release(email string, reserved bool) {
	if !reserved {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if a := g.accounts[email]; a != nil {
		a.inFlight = false
	}
}

func (g *loginGuard) reset(email string) {
	g.mu.Lock()
	delete(g.accounts, email)
	g.mu.Unlock()
}

// limitKey groups client addresses for rate limits: an IPv4 address on
// its own, an IPv6 address by its /64, which one machine usually holds
// whole.
func limitKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap()
	if a.Is6() {
		p, _ := a.Prefix(64)
		return p.String()
	}
	return a.String()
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
