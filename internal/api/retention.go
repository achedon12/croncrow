package api

import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// Retention policies per team (1.0.0). Server administrators manage every
// rule with the routes of the storage page; a team's admins manage the
// rule of their team (days and output limit) with the team routes below.
// Both preview what a cleanup would then remove before saving.

// previewSlots bounds the previews computed at once: each reads the size
// of the runs' output, like the storage page.
var previewSlots = make(chan struct{}, 2)

// retentionImpactDTO is what a cleanup removes, in all or for a team.
type retentionImpactDTO struct {
	TeamID       *int64 `json:"team_id,omitempty"`
	TeamName     string `json:"team_name,omitempty"`
	Runs         int64  `json:"runs"`
	OutputBytes  int64  `json:"output_bytes"`
	TrimmedRuns  int64  `json:"trimmed_runs"`
	TrimmedBytes int64  `json:"trimmed_bytes"`
	FreedBytes   int64  `json:"freed_bytes"`
}

type retentionPreviewDTO struct {
	RetentionDays int `json:"retention_days"`
	retentionImpactDTO
	Teams []retentionImpactDTO `json:"teams"`
}

func impactOut(i *store.RetentionImpact) retentionImpactDTO {
	return retentionImpactDTO{Runs: i.Runs, OutputBytes: i.OutputBytes, TrimmedRuns: i.TrimmedRuns, TrimmedBytes: i.TrimmedBytes, FreedBytes: i.FreedBytes()}
}

// withDraft is the server's rules with draft in place of the rule of the
// same job, tag or team (nil: the rules as they are). A draft that leaves
// its output limit out keeps the one of the rule it replaces.
func withDraft(rules []store.RetentionRule, draft *store.RetentionRule) []store.RetentionRule {
	if draft == nil {
		return rules
	}
	d := *draft
	out := make([]store.RetentionRule, 0, len(rules)+1)
	for _, r := range rules {
		if r.SameTarget(&d) {
			if d.MaxOutputBytes < 0 {
				d.MaxOutputBytes = r.MaxOutputBytes
			}
			continue
		}
		out = append(out, r)
	}
	d.MaxOutputBytes = max(d.MaxOutputBytes, 0)
	return append(out, d)
}

// previewRetention answers with what the next cleanup would remove under
// the server's rules, draft in place, counted for the teams of only (nil:
// every team, and the total of the whole server).
func (s *Server) previewRetention(w http.ResponseWriter, r *http.Request, draft *store.RetentionRule, only []int64) {
	select {
	case previewSlots <- struct{}{}:
		defer func() { <-previewSlots }()
	default:
		writeError(w, http.StatusTooManyRequests, "too many previews at once, try again")
		return
	}
	ctx := r.Context()
	rules, err := s.Store.RetentionRules(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	days := s.Monitor.Settings(ctx).RetentionDays
	out := retentionPreviewDTO{RetentionDays: days, Teams: []retentionImpactDTO{}}
	if days <= 0 {
		writeJSON(w, http.StatusOK, out)
		return
	}
	now := time.Now()
	byTeam, err := s.Store.PreviewRetention(ctx, withDraft(rules, draft), now.AddDate(0, 0, -days), now)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	teams, err := s.Store.Teams(ctx, store.AllTeams())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	var total store.RetentionImpact
	for _, t := range teams {
		if only != nil && !slices.Contains(only, t.ID) {
			continue
		}
		imp := byTeam[t.ID]
		if imp == nil {
			imp = &store.RetentionImpact{}
		}
		if only != nil {
			total.Add(*imp)
		}
		d := impactOut(imp)
		d.TeamID, d.TeamName = &t.ID, t.Name
		out.Teams = append(out.Teams, d)
	}
	if only == nil {
		for _, imp := range byTeam {
			total.Add(*imp)
		}
	}
	slices.SortStableFunc(out.Teams, func(a, b retentionImpactDTO) int { return cmp.Compare(b.FreedBytes, a.FreedBytes) })
	out.retentionImpactDTO = impactOut(&total)
	writeJSON(w, http.StatusOK, out)
}

// previewRetentionRules previews, for a server administrator, the
// current rules (body {}) or the rule of the body in place of the one it
// replaces.
func (s *Server) previewRetentionRules(w http.ResponseWriter, r *http.Request) {
	var b retentionBody
	if !readJSON(w, r, 2048, &b) {
		return
	}
	var draft *store.RetentionRule
	if b.Scope != "" {
		rule, _, err := s.retentionRuleFrom(r.Context(), &b)
		if err != nil {
			var se storeError
			if errors.As(err, &se) {
				s.internalError(w, r, se.err)
				return
			}
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		draft = rule
	}
	s.previewRetention(w, r, draft, nil)
}

// teamRetentionBody is a team's rule as its admins set it.
type teamRetentionBody struct {
	Days           int    `json:"days"`
	MaxOutputBytes *int64 `json:"max_output_bytes"`
}

func (b *teamRetentionBody) rule(teamID int64) (*store.RetentionRule, error) {
	days, size, err := retentionLimits(&retentionBody{Days: b.Days, MaxOutputBytes: b.MaxOutputBytes})
	if err != nil {
		return nil, err
	}
	return &store.RetentionRule{Scope: store.RetentionTeam, TeamID: &teamID, Days: days, MaxOutputBytes: size}, nil
}

type teamRetentionDTO struct {
	RetentionDays int           `json:"retention_days"`
	Rule          *retentionDTO `json:"rule"`
}

// teamRetention shows a team's rule (null: none) to its members, with the
// global retention it overrides.
func (s *Server) teamRetention(w http.ResponseWriter, r *http.Request) {
	t, ok := s.teamFor(w, r, store.TeamViewer)
	if !ok {
		return
	}
	out := teamRetentionDTO{RetentionDays: s.Monitor.Settings(r.Context()).RetentionDays}
	rule, err := s.Store.TeamRetentionRule(r.Context(), t.ID)
	switch {
	case err == nil:
		d := retentionOut(rule)
		out.Rule = &d
	case !errors.Is(err, store.ErrNotFound):
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// putTeamRetention creates or changes a team's rule: its admins.
func (s *Server) putTeamRetention(w http.ResponseWriter, r *http.Request) {
	t, ok := s.teamFor(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	var b teamRetentionBody
	if !readJSON(w, r, 1024, &b) {
		return
	}
	rule, err := b.rule(t.ID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rule.TeamName = t.Name
	s.saveRetentionRule(w, r, rule, nil)
}

// deleteTeamRetention deletes a team's rule: its admins.
func (s *Server) deleteTeamRetention(w http.ResponseWriter, r *http.Request) {
	t, ok := s.teamFor(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	rule, err := s.Store.TeamRetentionRule(r.Context(), t.ID)
	if err == nil {
		err = s.Store.DeleteRetentionRule(r.Context(), rule.ID)
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "retention rule not found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "team", t.ID, t.Name)
	w.WriteHeader(http.StatusNoContent)
}

// previewTeamRetention previews, for a team's admins, what the next
// cleanup would remove from the team: under the current rules (body {})
// or with the team's rule set as in the body.
func (s *Server) previewTeamRetention(w http.ResponseWriter, r *http.Request) {
	t, ok := s.teamFor(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	var b teamRetentionBody
	if !readJSON(w, r, 1024, &b) {
		return
	}
	var draft *store.RetentionRule
	if b.Days != 0 || b.MaxOutputBytes != nil {
		rule, err := b.rule(t.ID)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		draft = rule
	}
	s.previewRetention(w, r, draft, []int64{t.ID})
}
