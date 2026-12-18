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

// escalationFrom validates the body into rule; known says whether a
// channel id exists. The API and configuration imports share it.
func escalationFrom(b *escalationBody, rule *store.EscalationRule, known func(int64) bool) error {
	name := strings.TrimSpace(b.Name)
	if name == "" || len([]rune(name)) > 100 {
		return errors.New("name must be 1 to 100 characters")
	}
	if b.AfterMinutes < 1 || b.AfterMinutes > maxEscalationMinute {
		return errors.New("after_minutes must be between 1 and 1440")
	}
	rule.Name, rule.AfterMinutes, rule.Match = name, b.AfterMinutes, b.Match
	rule.ChannelID, rule.Tag = nil, ""
	switch b.Match {
	case store.MatchAll:
	case store.MatchChannel:
		if b.ChannelID == nil || !known(*b.ChannelID) {
			return errors.New("channel_id must name a channel")
		}
		rule.ChannelID = b.ChannelID
	case store.MatchTag:
		tag := strings.ToLower(strings.TrimSpace(b.Tag))
		if !store.ValidTag(tag) {
			return errors.New("tag must be a tag (lowercase letters, digits, - and _)")
		}
		rule.Tag = tag
	default:
		return errors.New("match must be all, channel or tag")
	}
	if !known(b.TargetChannelID) {
		return errors.New("target_channel_id must name a channel")
	}
	if rule.ChannelID != nil && *rule.ChannelID == b.TargetChannelID {
		return errors.New("the target channel must differ from the matched one")
	}
	rule.TargetChannelID = b.TargetChannelID
	if b.Enabled != nil {
		rule.Enabled = *b.Enabled
	}
	return nil
}

// applyEscalation validates the body into rule, against the channels
// that exist, and answers 400 when it is wrong.
func (s *Server) applyEscalation(w http.ResponseWriter, r *http.Request, b *escalationBody, rule *store.EscalationRule) bool {
	channels, err := s.Store.Channels(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	ids := map[int64]bool{}
	for _, c := range channels {
		ids[c.ID] = true
	}
	if err := escalationFrom(b, rule, func(id int64) bool { return ids[id] }); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return false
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
