package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/achedon12/croncrow/internal/store"
)

// Bounds of escalation rules.
const (
	maxEscalationRules  = 100
	maxEscalationMinute = 1440
)

type escalationBody struct {
	Name            string `json:"name"`
	Match           string `json:"match"`
	ChannelID       *int64 `json:"channel_id"`
	Tag             string `json:"tag"`
	AfterMinutes    int    `json:"after_minutes"`
	TargetChannelID int64  `json:"target_channel_id"`
	Enabled         *bool  `json:"enabled"`
}

// apply validates the body into r.
func (s *Server) applyEscalation(w http.ResponseWriter, r *http.Request, b *escalationBody, rule *store.EscalationRule) bool {
	name := strings.TrimSpace(b.Name)
	if name == "" || len([]rune(name)) > 100 {
		writeError(w, http.StatusBadRequest, "name must be 1 to 100 characters")
		return false
	}
	if b.AfterMinutes < 1 || b.AfterMinutes > maxEscalationMinute {
		writeError(w, http.StatusBadRequest, "after_minutes must be between 1 and 1440")
		return false
	}
	channel := func(id int64) bool {
		_, err := s.Store.ChannelByID(r.Context(), id)
		if errors.Is(err, store.ErrNotFound) {
			return false
		}
		if err != nil {
			s.internalError(w, r, err)
			return false
		}
		return true
	}
	rule.Name, rule.AfterMinutes, rule.Match = name, b.AfterMinutes, b.Match
	rule.ChannelID, rule.Tag = nil, ""
	switch b.Match {
	case store.MatchAll:
	case store.MatchChannel:
		if b.ChannelID == nil || !channel(*b.ChannelID) {
			writeError(w, http.StatusBadRequest, "channel_id must name a channel")
			return false
		}
		rule.ChannelID = b.ChannelID
	case store.MatchTag:
		tag := strings.ToLower(strings.TrimSpace(b.Tag))
		if !store.ValidTag(tag) {
			writeError(w, http.StatusBadRequest, "tag must be a tag (lowercase letters, digits, - and _)")
			return false
		}
		rule.Tag = tag
	default:
		writeError(w, http.StatusBadRequest, "match must be all, channel or tag")
		return false
	}
	if !channel(b.TargetChannelID) {
		writeError(w, http.StatusBadRequest, "target_channel_id must name a channel")
		return false
	}
	if rule.ChannelID != nil && *rule.ChannelID == b.TargetChannelID {
		writeError(w, http.StatusBadRequest, "the target channel must differ from the matched one")
		return false
	}
	rule.TargetChannelID = b.TargetChannelID
	if b.Enabled != nil {
		rule.Enabled = *b.Enabled
	}
	return true
}

func (s *Server) listEscalations(w http.ResponseWriter, r *http.Request) {
	rules, err := s.Store.EscalationRules(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rules)
}

func (s *Server) createEscalation(w http.ResponseWriter, r *http.Request) {
	var b escalationBody
	if !readJSON(w, r, 4096, &b) {
		return
	}
	rule := &store.EscalationRule{Enabled: true}
	if !s.applyEscalation(w, r, &b, rule) {
		return
	}
	if n, err := s.Store.CountEscalationRules(r.Context()); err != nil {
		s.internalError(w, r, err)
		return
	} else if n >= maxEscalationRules {
		writeError(w, http.StatusConflict, "too many escalation rules (at most 100)")
		return
	}
	if err := s.Store.SaveEscalationRule(r.Context(), rule); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditEscalation(r, rule)
	writeJSON(w, http.StatusCreated, rule)
}

func (s *Server) updateEscalation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	rule, err := s.Store.EscalationRuleByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "escalation rule not found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	var b escalationBody
	if !readJSON(w, r, 4096, &b) {
		return
	}
	if !s.applyEscalation(w, r, &b, rule) {
		return
	}
	if err := s.Store.SaveEscalationRule(r.Context(), rule); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditEscalation(r, rule)
	writeJSON(w, http.StatusOK, rule)
}

func (s *Server) deleteEscalation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	rule, err := s.Store.EscalationRuleByID(r.Context(), id)
	if err == nil {
		err = s.Store.DeleteEscalationRule(r.Context(), id)
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "escalation rule not found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "escalation", rule.ID, rule.Name)
	w.WriteHeader(http.StatusNoContent)
}

func auditEscalation(r *http.Request, rule *store.EscalationRule) {
	auditTarget(r, "escalation", rule.ID, rule.Name)
	auditDetail(r, "match: %s %s, after %d minutes, to channel %d, enabled: %t", rule.Match, rule.Tag, rule.AfterMinutes, rule.TargetChannelID, rule.Enabled)
}
