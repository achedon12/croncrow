package api

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/store"
)

// Web push subscriptions: every signed-in user manages the browsers they
// turned notifications on in; admins see and remove everyone's.

// pushLabelMax bounds a device's label.
const pushLabelMax = 100

type pushSubscriptionDTO struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
	// Endpoint is only returned to its owner, so their browser can find
	// itself in the list.
	Endpoint      string     `json:"endpoint,omitempty"`
	Service       string     `json:"service"`
	UserID        int64      `json:"user_id"`
	UserEmail     string     `json:"user_email,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	LastSuccessAt *time.Time `json:"last_success_at"`
	Failures      int        `json:"failures"`
}

func pushDTO(p store.PushSubscription, own bool) pushSubscriptionDTO {
	d := pushSubscriptionDTO{ID: p.ID, Label: p.Label, Service: urlHost(p.Endpoint), UserID: p.UserID,
		CreatedAt: p.CreatedAt, LastSuccessAt: p.LastSuccessAt, Failures: p.Failures}
	if own {
		d.Endpoint = p.Endpoint
	} else {
		d.UserEmail = p.UserEmail
	}
	return d
}

func (s *Server) webPush(w http.ResponseWriter) *notify.WebPush {
	if s.Monitor == nil || s.Monitor.Sender == nil || s.Monitor.Sender.WebPush == nil {
		writeError(w, http.StatusServiceUnavailable, "web push is not available on this server")
		return nil
	}
	return s.Monitor.Sender.WebPush
}

// pushKey returns the VAPID public key browsers subscribe with, creating
// the key pair on first use. The private key never leaves the server.
func (s *Server) pushKey(w http.ResponseWriter, r *http.Request) {
	wp := s.webPush(w)
	if wp == nil {
		return
	}
	key, err := wp.PublicKey(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	subject := VAPIDSubject(s.Config.WebPushSubject, s.Monitor.Settings(r.Context()).PublicURL)
	writeJSON(w, http.StatusOK, map[string]any{"public_key": key, "subject_set": subject != fallbackVAPIDSubject})
}

func (s *Server) listPushSubscriptions(w http.ResponseWriter, r *http.Request, userID int64) {
	subs, err := s.Store.PushSubscriptions(r.Context(), userID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]pushSubscriptionDTO, 0, len(subs))
	for _, p := range subs {
		out = append(out, pushDTO(p, userID != 0))
	}
	writeJSON(w, http.StatusOK, out)
}

// myPushSubscriptions lists the caller's devices.
func (s *Server) myPushSubscriptions(w http.ResponseWriter, r *http.Request) {
	s.listPushSubscriptions(w, r, sessionFrom(r.Context()).user.ID)
}

// allPushSubscriptions lists every account's devices (admins).
func (s *Server) allPushSubscriptions(w http.ResponseWriter, r *http.Request) {
	s.listPushSubscriptions(w, r, 0)
}

// createPushSubscription registers the caller's browser, as its
// PushSubscription.toJSON() gives it, with an optional label. Sending the
// same endpoint again updates it.
func (s *Server) createPushSubscription(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
		Label string `json:"label"`
	}
	if !readJSON(w, r, 8*1024, &b) {
		return
	}
	if err := notify.ValidatePushEndpoint(b.Endpoint); err != nil {
		if errors.Is(err, notify.ErrBlockedAddress) {
			err = errors.New("endpoint: destination address not allowed")
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := notify.ValidatePushKeys(b.Keys.P256dh, b.Keys.Auth); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	label := cleanLabel(b.Label)
	if label == "" {
		label = deviceLabel(r.UserAgent())
	}
	p := &store.PushSubscription{UserID: sessionFrom(r.Context()).user.ID, Endpoint: b.Endpoint,
		P256dh: strings.TrimRight(b.Keys.P256dh, "="), Auth: strings.TrimRight(b.Keys.Auth, "="), Label: label}
	if err := s.Store.SavePushSubscription(r.Context(), p, notify.PushPerUser, notify.PushTotal); err != nil {
		if errors.Is(err, store.ErrPushLimit) {
			writeError(w, http.StatusConflict, "too many devices: remove one first (at most 20 per account, 1000 per server)")
			return
		}
		s.internalError(w, r, err)
		return
	}
	s.Log.Info("web push device added", "user", p.UserID, "service", logsafe.String(urlHost(p.Endpoint)), "label", logsafe.String(p.Label))
	writeJSON(w, http.StatusCreated, pushDTO(*p, true))
}

// deleteMyPushSubscription removes one of the caller's devices.
func (s *Server) deleteMyPushSubscription(w http.ResponseWriter, r *http.Request) {
	s.deletePushSubscription(w, r, sessionFrom(r.Context()).user.ID)
}

// deleteAnyPushSubscription removes anyone's device (admins).
func (s *Server) deleteAnyPushSubscription(w http.ResponseWriter, r *http.Request) {
	s.deletePushSubscription(w, r, 0)
}

func (s *Server) deletePushSubscription(w http.ResponseWriter, r *http.Request, userID int64) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeletePushSubscription(r.Context(), id, userID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "device not found")
			return
		}
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// cleanLabel keeps printable characters, collapses spaces and bounds the
// length.
func cleanLabel(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > pushLabelMax {
		s = string(r[:pushLabelMax])
	}
	return s
}

// deviceLabel names a device from its User-Agent: browser and system, like
// "Firefox on Android".
func deviceLabel(ua string) string {
	browser := "Browser"
	for _, b := range []struct{ token, name string }{
		{"Edg/", "Edge"}, {"OPR/", "Opera"}, {"SamsungBrowser/", "Samsung Internet"}, {"Firefox/", "Firefox"},
		{"FxiOS/", "Firefox"}, {"CriOS/", "Chrome"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"},
	} {
		if strings.Contains(ua, b.token) {
			browser = b.name
			break
		}
	}
	system := ""
	for _, o := range []struct{ token, name string }{
		{"Android", "Android"}, {"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Mac OS X", "macOS"}, {"Windows", "Windows"},
		{"CrOS", "ChromeOS"}, {"Linux", "Linux"},
	} {
		if strings.Contains(ua, o.token) {
			system = o.name
			break
		}
	}
	if system == "" {
		return browser
	}
	return browser + " on " + system
}
