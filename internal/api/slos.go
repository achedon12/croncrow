package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/store"
)

// Reliability objectives (0.9.0): everyone who sees an objective's team
// reads it; its editors create, change and delete it. An objective on a
// job belongs to the job's team, one on a tag or a team to that team.

// sloFor loads the objective of the request's {id} for a caller with role
// need in its team (404 for a team they don't see, 403 below need).
func (s *Server) sloFor(w http.ResponseWriter, r *http.Request, need string) (*store.SLO, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	o, err := s.Store.SLOByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "objective not found")
		return nil, false
	}
	if !s.allow(w, r, o.TeamID, need, "objective") {
		return nil, false
	}
	return o, true
}

// listSLOs lists the objectives the caller sees, with where they stand;
// ?team= keeps one team's, ?job= those that cover a job (on it, on one of
// its tags or on its team).
func (s *Server) listSLOs(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.teamParam(w, r)
	if !ok {
		return
	}
	var list []store.SLO
	var err error
	if v := r.URL.Query().Get("job"); v != "" {
		id, perr := strconv.ParseInt(v, 10, 64)
		if perr != nil || id <= 0 {
			writeError(w, http.StatusBadRequest, "job must be a job's id")
			return
		}
		j, jerr := s.Store.JobByID(r.Context(), id)
		if jerr != nil {
			s.notFoundOr(w, r, jerr, "job not found")
			return
		}
		if !s.allow(w, r, j.TeamID, store.TeamViewer, "job") {
			return
		}
		list, err = s.Store.SLOsForJob(r.Context(), j, sc)
	} else {
		list, err = s.Store.SLOs(r.Context(), sc)
	}
	if err == nil {
		err = s.Store.SLOReports(r.Context(), list, time.Now())
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) getSLO(w http.ResponseWriter, r *http.Request) {
	o, ok := s.sloFor(w, r, store.TeamViewer)
	if !ok {
		return
	}
	s.writeSLO(w, r, http.StatusOK, o.ID)
}

// writeSLO answers with an objective as it now stands.
func (s *Server) writeSLO(w http.ResponseWriter, r *http.Request, status int, id int64) {
	o, err := s.Store.SLOByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "objective not found")
		return
	}
	list := []store.SLO{*o}
	if err := s.Store.SLOReports(r.Context(), list, time.Now()); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, status, list[0])
}

type sloHistory struct {
	Points []store.SLOHistoryPoint `json:"points"`
}

// sloHistory returns the days of an objective's window, with the budget
// left at the end of each.
func (s *Server) sloHistory(w http.ResponseWriter, r *http.Request) {
	o, ok := s.sloFor(w, r, store.TeamViewer)
	if !ok {
		return
	}
	points, err := s.Store.SLOHistory(r.Context(), o, time.Now())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sloHistory{Points: points})
}

// sloBody is a new objective, or a change to one: a change keeps what it
// leaves out, and null turns an objective or an alert off.
type sloBody struct {
	Name                 *string         `json:"name"`
	Description          *string         `json:"description"`
	Target               *string         `json:"target"`
	JobID                *int64          `json:"job_id"`
	Tag                  *string         `json:"tag"`
	TeamID               *int64          `json:"team_id"`
	WindowDays           *int            `json:"window_days"`
	SuccessObjective     json.RawMessage `json:"success_objective"`
	PunctualityObjective json.RawMessage `json:"punctuality_objective"`
	AlertBudgetPercent   json.RawMessage `json:"alert_budget_percent"`
	AlertBurnRate        json.RawMessage `json:"alert_burn_rate"`
}

const sloBodyLimit = 8 << 10

// readNullable reads a number that null clears; absent keeps cur.
func readNullable(raw json.RawMessage, cur *float64) (*float64, bool) {
	switch string(raw) {
	case "":
		return cur, true
	case "null":
		return nil, true
	}
	var v float64
	if json.Unmarshal(raw, &v) != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, false
	}
	return &v, true
}

// validObjective checks an objective: a percentage from 50 to 100 with at
// most three decimals.
func validObjective(v *float64) bool {
	if v == nil {
		return true
	}
	scaled := *v * 1000
	return *v >= store.SLOObjectiveMin && *v <= store.SLOObjectiveMax && math.Abs(scaled-math.Round(scaled)) < 1e-6
}

// cleanSLODescription checks a description: at most MaxSLODescLen
// characters, line breaks but no other control characters.
func cleanSLODescription(v string) (string, bool) {
	v = strings.TrimSpace(strings.ReplaceAll(v, "\r\n", "\n"))
	if !utf8.ValidString(v) || utf8.RuneCountInString(v) > store.MaxSLODescLen {
		return "", false
	}
	bad := strings.IndexFunc(v, func(c rune) bool {
		return c != '\n' && unicode.IsControl(c) || c >= 0x202A && c <= 0x202E || c >= 0x2066 && c <= 0x2069
	})
	return v, bad < 0
}

// applySLOBody puts a body's values over in and checks them; it answers
// 400 and returns false when one is wrong.
func applySLOBody(w http.ResponseWriter, b *sloBody, in *store.SLOInput) bool {
	if b.Name != nil {
		in.Name = strings.TrimSpace(*b.Name)
	}
	if in.Name == "" || utf8.RuneCountInString(in.Name) > store.MaxSLONameLen || cleanText(in.Name, 4*store.MaxSLONameLen) != in.Name {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("name is required: at most %d characters, without control characters", store.MaxSLONameLen))
		return false
	}
	if b.Description != nil {
		d, ok := cleanSLODescription(*b.Description)
		if !ok {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("description must be at most %d characters, without control characters", store.MaxSLODescLen))
			return false
		}
		in.Description = d
	}
	if b.WindowDays != nil {
		in.WindowDays = *b.WindowDays
	}
	if !store.ValidSLOWindow(in.WindowDays) {
		writeError(w, http.StatusBadRequest, "window_days must be 7, 30 or 90")
		return false
	}
	var ok bool
	if in.SuccessObjective, ok = readNullable(b.SuccessObjective, in.SuccessObjective); !ok || !validObjective(in.SuccessObjective) {
		writeError(w, http.StatusBadRequest, "success_objective must be a percentage from 50 to 100, with at most 3 decimals, or null")
		return false
	}
	if in.PunctualityObjective, ok = readNullable(b.PunctualityObjective, in.PunctualityObjective); !ok || !validObjective(in.PunctualityObjective) {
		writeError(w, http.StatusBadRequest, "punctuality_objective must be a percentage from 50 to 100, with at most 3 decimals, or null")
		return false
	}
	if in.SuccessObjective == nil && in.PunctualityObjective == nil {
		writeError(w, http.StatusBadRequest, "set a success_objective, a punctuality_objective, or both")
		return false
	}
	var budget *float64
	if in.AlertBudgetPercent != nil {
		v := float64(*in.AlertBudgetPercent)
		budget = &v
	}
	budget, ok = readNullable(b.AlertBudgetPercent, budget)
	if !ok || budget != nil && (*budget != math.Trunc(*budget) || *budget < 0 || *budget > store.SLOBudgetAlertMax) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("alert_budget_percent must be a whole percentage from 0 to %d, or null", store.SLOBudgetAlertMax))
		return false
	}
	in.AlertBudgetPercent = nil
	if budget != nil {
		v := int(*budget)
		in.AlertBudgetPercent = &v
	}
	in.AlertBurnRate, ok = readNullable(b.AlertBurnRate, in.AlertBurnRate)
	if !ok || in.AlertBurnRate != nil && (*in.AlertBurnRate < store.SLOBurnRateMin || *in.AlertBurnRate > store.SLOBurnRateMax) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("alert_burn_rate must be from %g to %g, or null", store.SLOBurnRateMin, store.SLOBurnRateMax))
		return false
	}
	return true
}

// sloTarget works out the target of a body over in: a job the caller
// edits, or a tag or a team where the caller is an editor (team_id may be
// left out when there is only one). It answers and returns false when the
// request must stop.
func (s *Server) sloTarget(w http.ResponseWriter, r *http.Request, b *sloBody, in *store.SLOInput, creating bool) bool {
	changed := creating || b.Target != nil || b.JobID != nil || b.Tag != nil || b.TeamID != nil
	if !changed {
		return true
	}
	if b.Target != nil {
		in.Target = *b.Target
	}
	switch in.Target {
	case store.SLOTargetJob:
		if b.JobID != nil {
			in.JobID = *b.JobID
		}
		if in.JobID <= 0 {
			writeError(w, http.StatusBadRequest, "job_id is required for an objective on a job")
			return false
		}
		j, err := s.Store.JobByID(r.Context(), in.JobID)
		if err != nil {
			s.notFoundOr(w, r, err, "job not found")
			return false
		}
		if !s.allow(w, r, j.TeamID, store.TeamEditor, "job") {
			return false
		}
		in.Tag, in.TeamID = "", 0
		return true
	case store.SLOTargetTag:
		if b.Tag != nil {
			in.Tag = strings.TrimSpace(*b.Tag)
		}
		if !store.ValidTag(in.Tag) {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("tag must be 1 to %d lowercase letters, digits, - or _, starting with a letter or a digit", store.MaxTagLen))
			return false
		}
	case store.SLOTargetTeam:
		in.Tag = ""
	default:
		writeError(w, http.StatusBadRequest, "target must be job, tag or team")
		return false
	}
	asked := b.TeamID
	if asked == nil && !creating && in.TeamID != 0 {
		asked = &in.TeamID
	}
	team, ok := s.newTeamID(w, r, asked, store.TeamEditor)
	if !ok {
		return false
	}
	in.JobID, in.TeamID = 0, team
	return true
}

func (s *Server) createSLO(w http.ResponseWriter, r *http.Request) {
	var b sloBody
	if !readJSON(w, r, sloBodyLimit, &b) {
		return
	}
	in := store.SLOInput{WindowDays: 30}
	if !applySLOBody(w, &b, &in) || !s.sloTarget(w, r, &b, &in, true) {
		return
	}
	in.CreatedBy, _ = actor(r)
	id, err := s.Store.CreateSLO(r.Context(), in)
	switch {
	case errors.Is(err, store.ErrTooMany):
		writeError(w, http.StatusConflict, fmt.Sprintf("too many objectives (at most %d)", store.MaxSLOs))
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "slo", id, in.Name)
	auditDetail(r, "%s", sloSummary(&in))
	s.writeSLO(w, r, http.StatusCreated, id)
}

// sloSummary says what an objective aims at, for the audit log.
func sloSummary(in *store.SLOInput) string {
	target := "team"
	switch in.Target {
	case store.SLOTargetJob:
		target = fmt.Sprintf("job %d", in.JobID)
	case store.SLOTargetTag:
		target = "tag " + in.Tag
	}
	parts := []string{target, fmt.Sprintf("%d days", in.WindowDays)}
	if in.SuccessObjective != nil {
		parts = append(parts, fmt.Sprintf("success %g%%", *in.SuccessObjective))
	}
	if in.PunctualityObjective != nil {
		parts = append(parts, fmt.Sprintf("punctuality %g%%", *in.PunctualityObjective))
	}
	if in.AlertBudgetPercent != nil {
		parts = append(parts, fmt.Sprintf("alert at %d%% of budget left", *in.AlertBudgetPercent))
	}
	if in.AlertBurnRate != nil {
		parts = append(parts, fmt.Sprintf("alert at burn rate %g", *in.AlertBurnRate))
	}
	return strings.Join(parts, ", ")
}

// inputOf is an objective's current values, to change some.
func inputOf(o *store.SLO) store.SLOInput {
	in := store.SLOInput{Name: o.Name, Description: o.Description, Target: o.Target, Tag: o.Tag, WindowDays: o.WindowDays,
		SuccessObjective: o.SuccessObjective, PunctualityObjective: o.PunctualityObjective,
		AlertBudgetPercent: o.AlertBudgetPercent, AlertBurnRate: o.AlertBurnRate}
	if o.JobID != nil {
		in.JobID = *o.JobID
	} else {
		in.TeamID = o.TeamID
	}
	return in
}

// updateSLO changes an objective: an editor of its team, and of the new
// target's team when the target changes.
func (s *Server) updateSLO(w http.ResponseWriter, r *http.Request) {
	o, ok := s.sloFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	var b sloBody
	if !readJSON(w, r, sloBodyLimit, &b) {
		return
	}
	in := inputOf(o)
	if !applySLOBody(w, &b, &in) || !s.sloTarget(w, r, &b, &in, false) {
		return
	}
	if err := s.Store.UpdateSLO(r.Context(), o.ID, in); err != nil {
		s.notFoundOr(w, r, err, "objective not found")
		return
	}
	auditTarget(r, "slo", o.ID, in.Name)
	auditDetail(r, "%s", sloSummary(&in))
	s.writeSLO(w, r, http.StatusOK, o.ID)
}

func (s *Server) deleteSLO(w http.ResponseWriter, r *http.Request) {
	o, ok := s.sloFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	if err := s.Store.DeleteSLO(r.Context(), o.ID); err != nil {
		s.notFoundOr(w, r, err, "objective not found")
		return
	}
	auditTarget(r, "slo", o.ID, o.Name)
	w.WriteHeader(http.StatusNoContent)
}
