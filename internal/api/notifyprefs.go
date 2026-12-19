package api

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/store"
)

// Personal notification preferences: each account chooses, for itself
// only, which alerts reach it by email at its own address and through its
// browsers' web push. Personal email goes only to the account's own
// email, once confirmed with a link sent to it, and never carries a run's
// output.

type notifyPrefsDTO struct {
	store.NotifyPrefs
	// Address is where personal emails go: the account's email.
	Address string `json:"address"`
	// SMTPConfigured: the server can send email at all.
	SMTPConfigured bool `json:"smtp_configured"`
}

func (s *Server) getNotifyPrefs(w http.ResponseWriter, r *http.Request) {
	u := sessionFrom(r.Context()).user
	p, err := s.Store.NotifyPrefsOf(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, notifyPrefsDTO{NotifyPrefs: p, Address: u.Email, SMTPConfigured: s.Config.SMTP.Enabled()})
}

func (s *Server) putNotifyPrefs(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Email         bool     `json:"email"`
		Tags          []string `json:"tags"`
		Severities    []string `json:"severities"`
		QuietStart    string   `json:"quiet_start"`
		QuietEnd      string   `json:"quiet_end"`
		QuietTimezone string   `json:"quiet_timezone"`
		QuietCritical bool     `json:"quiet_critical"`
		// OwnerChannels: where the alerts of the jobs the account owns
		// also go (left out: unchanged).
		OwnerChannels *[]int64 `json:"owner_channels"`
	}
	if !readJSON(w, r, 4096, &b) {
		return
	}
	u := sessionFrom(r.Context()).user
	owned, ok := s.ownerChannels(w, r, u.ID, b.OwnerChannels)
	if !ok {
		return
	}
	tags, err := store.NormalizeTags(b.Tags)
	if err != nil {
		writeError(w, http.StatusBadRequest, "tags: "+err.Error())
		return
	}
	sev := []string{}
	for _, v := range b.Severities {
		if !slices.Contains(store.Severities, v) {
			writeError(w, http.StatusBadRequest, "severities must be among critical, warning and info")
			return
		}
		if !slices.Contains(sev, v) {
			sev = append(sev, v)
		}
	}
	if !store.ValidQuietTime(b.QuietStart) || !store.ValidQuietTime(b.QuietEnd) || (b.QuietStart == "") != (b.QuietEnd == "") {
		writeError(w, http.StatusBadRequest, "quiet_start and quiet_end must both be HH:MM, or both empty")
		return
	}
	tz := strings.TrimSpace(b.QuietTimezone)
	if tz != "" {
		if _, err := time.LoadLocation(tz); err != nil || len(tz) > 64 || tz == "Local" {
			writeError(w, http.StatusBadRequest, "quiet_timezone must be an IANA time zone, like Europe/Paris")
			return
		}
	}
	if b.Email && !s.Config.SMTP.Enabled() {
		writeError(w, http.StatusConflict, "this server has no email configured (CRONCROW_SMTP_*)")
		return
	}
	p := store.NotifyPrefs{UserID: u.ID, Email: b.Email, Tags: tags, Severities: sev, QuietStart: b.QuietStart,
		QuietEnd: b.QuietEnd, QuietTimezone: tz, QuietCritical: b.QuietCritical, OwnerChannels: owned}
	if err := s.Store.SetNotifyPrefs(r.Context(), p); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "user", u.ID, u.Email)
	auditDetail(r, "email %t, severities %s, tags %s, quiet hours %s", b.Email, orNone(strings.Join(sev, ",")),
		orNone(strings.Join(tags, ",")), orNone(strings.Trim(b.QuietStart+"-"+b.QuietEnd, "-")))
	s.getNotifyPrefs(w, r)
}

// --- confirmation of the personal email address ---------------------------

// sendEmailVerification mails a confirmation link to the caller's own
// email: personal email goes to an address only once it is confirmed.
func (s *Server) sendEmailVerification(w http.ResponseWriter, r *http.Request) {
	u := sessionFrom(r.Context()).user
	if !s.Config.SMTP.Enabled() || s.Monitor == nil || s.Monitor.Sender == nil {
		writeError(w, http.StatusConflict, "this server has no email configured (CRONCROW_SMTP_*)")
		return
	}
	base := s.Monitor.Settings(r.Context()).PublicURL
	if base == "" {
		writeError(w, http.StatusConflict, "the server's public URL is not set (CRONCROW_PUBLIC_URL): the link would lead nowhere")
		return
	}
	p, err := s.Store.NotifyPrefsOf(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if p.Verified {
		writeError(w, http.StatusConflict, "this address is already confirmed")
		return
	}
	token := auth.Token("")
	now := time.Now().UTC()
	err = s.Store.CreateEmailVerification(r.Context(), auth.HashToken(token), u.ID, u.Email, now)
	if errors.Is(err, store.ErrTooMany) {
		w.Header().Set("Retry-After", "3600")
		writeError(w, http.StatusTooManyRequests, "too many confirmation links lately: try again later")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	msg := notify.Message{Type: "verification", Title: "Confirm your email address", Time: now,
		Text: "Someone (hopefully you) asked to receive Croncrow alerts at this address.\n" +
			"Open this link within 24 hours to confirm it; ignore this email otherwise:",
		URL: base + "/verify-email/" + token}
	sctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	c := store.Channel{Name: "email confirmation", Type: notify.TypeEmail, Config: map[string]string{"to": u.Email}}
	if err := s.Monitor.Sender.Send(sctx, &c, msg); err != nil {
		s.Log.Warn("confirmation email not sent", "user", u.ID, "err", err)
		writeError(w, http.StatusBadGateway, "the confirmation email could not be sent")
		return
	}
	auditTarget(r, "user", u.ID, u.Email)
	w.WriteHeader(http.StatusAccepted)
}

var verifyBody = template.Must(template.New("verify").Parse(`<h1>{{.Heading}}</h1>
<div class="panel">{{if .Form}}<form method="post" action=""><p>{{.Lead}}</p><button type="submit">{{.Button}}</button></form>{{end}}
{{if .Message}}<p>{{.Message}}</p>{{end}}</div>`))

func (s *Server) renderVerify(w http.ResponseWriter, r *http.Request, status int, form bool, message string) {
	lang := publicLang(r)
	v := struct {
		Heading, Lead, Button, Message string
		Form                           bool
	}{tr(lang, "verify.title"), tr(lang, "verify.lead"), tr(lang, "verify.button"), message, form}
	var b bytes.Buffer
	if err := verifyBody.Execute(&b, v); err != nil {
		s.Log.Error("verification page", "err", err)
	}
	w.Header().Set("Cache-Control", "no-store")
	writePublicPage(w, status, lang, tr(lang, "verify.title"), template.HTML(b.String()), "same-origin")
}

// verifyEmailPage shows a button: a GET changes nothing (mail scanners
// open links).
func (s *Server) verifyEmailPage(w http.ResponseWriter, r *http.Request) {
	if ok, wait := s.ackLimiter.allow(limitKey(s.clientIP(r))); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writePublicPage(w, http.StatusTooManyRequests, publicLang(r), tr(publicLang(r), "verify.title"), "", "no-referrer")
		return
	}
	if !ackTokenFormat.MatchString(r.PathValue("token")) {
		s.renderVerify(w, r, http.StatusNotFound, false, tr(publicLang(r), "verify.invalid"))
		return
	}
	s.renderVerify(w, r, http.StatusOK, true, "")
}

// verifyEmailSubmit confirms the address of a link, once, if it is still
// the account's email. The link grants nothing else.
func (s *Server) verifyEmailSubmit(w http.ResponseWriter, r *http.Request) {
	lang := publicLang(r)
	if ok, wait := s.ackLimiter.allow(limitKey(s.clientIP(r))); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writePublicPage(w, http.StatusTooManyRequests, lang, tr(lang, "verify.title"), "", "no-referrer")
		return
	}
	if !s.sameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	token := r.PathValue("token")
	if !ackTokenFormat.MatchString(token) {
		s.renderVerify(w, r, http.StatusNotFound, false, tr(lang, "verify.invalid"))
		return
	}
	userID, address, err := s.Store.ConfirmEmailVerification(r.Context(), auth.HashToken(token), time.Now().UTC())
	if errors.Is(err, store.ErrNotFound) {
		s.renderVerify(w, r, http.StatusNotFound, false, tr(lang, "verify.invalid"))
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "account.email_verified", "confirmation link", auditNote{targetType: "user", targetID: userID, target: address})
	s.renderVerify(w, r, http.StatusOK, false, tr(lang, "verify.done"))
}

// ownerChannels checks the channels an account wants the alerts of its
// jobs on: channels it sees (those of every team and of its teams), each
// once, at most store.MaxOwnerChannels. Left out (nil), the saved ones
// are kept.
func (s *Server) ownerChannels(w http.ResponseWriter, r *http.Request, userID int64, ids *[]int64) ([]int64, bool) {
	if ids == nil {
		cur, err := s.Store.NotifyPrefsOf(r.Context(), userID)
		if err != nil {
			s.internalError(w, r, err)
			return nil, false
		}
		return cur.OwnerChannels, true
	}
	if len(*ids) > store.MaxOwnerChannels {
		writeError(w, http.StatusBadRequest, "owner_channels: at most 10 channels")
		return nil, false
	}
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return nil, false
	}
	out := []int64{}
	for _, id := range *ids {
		if slices.Contains(out, id) {
			continue
		}
		ch, err := s.Store.ChannelByID(r.Context(), id)
		if err != nil || ch.TeamID != nil && !c.sees(*ch.TeamID) {
			writeError(w, http.StatusBadRequest, "owner_channels: unknown channel")
			return nil, false
		}
		out = append(out, id)
	}
	return out, true
}
