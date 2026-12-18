package api

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// Personal notification preferences: each account chooses, for itself
// only, which alerts reach it by email at its own address and through its
// browsers' web push.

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
	}
	if !readJSON(w, r, 4096, &b) {
		return
	}
	u := sessionFrom(r.Context()).user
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
		QuietEnd: b.QuietEnd, QuietTimezone: tz, QuietCritical: b.QuietCritical}
	if err := s.Store.SetNotifyPrefs(r.Context(), p); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "user", u.ID, u.Email)
	auditDetail(r, "email %t, severities %s, tags %s, quiet hours %s", b.Email, orNone(strings.Join(sev, ",")),
		orNone(strings.Join(tags, ",")), orNone(strings.Trim(b.QuietStart+"-"+b.QuietEnd, "-")))
	s.getNotifyPrefs(w, r)
}
