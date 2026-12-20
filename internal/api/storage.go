package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/achedon12/croncrow/internal/backup"
	"github.com/achedon12/croncrow/internal/store"
)

// storageTopJobs bounds the jobs listed on the storage page.
const storageTopJobs = 50

type usageDTO struct {
	HostID      int64      `json:"host_id"`
	Hostname    string     `json:"hostname"`
	JobID       *int64     `json:"job_id,omitempty"`
	Label       string     `json:"label,omitempty"`
	Runs        int64      `json:"runs"`
	OutputBytes int64      `json:"output_bytes"`
	OldestRunAt *time.Time `json:"oldest_run_at"`
}

type storageDTO struct {
	DatabaseBytes int64          `json:"database_bytes"`
	FreeBytes     int64          `json:"free_bytes"`
	WALBytes      int64          `json:"wal_bytes"`
	BackupsBytes  int64          `json:"backups_bytes"`
	Backups       int            `json:"backups"`
	Runs          int64          `json:"runs"`
	OutputBytes   int64          `json:"output_bytes"`
	OldestRunAt   *time.Time     `json:"oldest_run_at"`
	Alerts        int64          `json:"alerts"`
	OldestAlertAt *time.Time     `json:"oldest_alert_at"`
	Incidents     int64          `json:"incidents"`
	AuditEntries  int64          `json:"audit_entries"`
	OldestAuditAt *time.Time     `json:"oldest_audit_at"`
	RetentionDays int            `json:"retention_days"`
	Hosts         []usageDTO     `json:"hosts"`
	Jobs          []usageDTO     `json:"jobs"`
	Rules         []retentionDTO `json:"rules"`
}

type retentionDTO struct {
	ID             int64      `json:"id"`
	Scope          string     `json:"scope"`
	JobID          *int64     `json:"job_id"`
	Job            *jobRef    `json:"job,omitempty"`
	Tag            string     `json:"tag"`
	TeamID         *int64     `json:"team_id"`
	Team           *teamNames `json:"team,omitempty"`
	Days           int        `json:"days"`
	MaxOutputBytes int64      `json:"max_output_bytes"`
	CreatedAt      time.Time  `json:"created_at"`
}

// teamNames is a team as a rule shows it.
type teamNames struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func retentionOut(r *store.RetentionRule) retentionDTO {
	d := retentionDTO{ID: r.ID, Scope: r.Scope, JobID: r.JobID, Tag: r.Tag, TeamID: r.TeamID, Days: r.Days, MaxOutputBytes: r.MaxOutputBytes, CreatedAt: r.CreatedAt}
	if r.JobID != nil {
		d.Job = &jobRef{ID: *r.JobID, Hostname: r.Hostname, Label: r.JobLabel(), Type: r.JobType}
	}
	if r.TeamID != nil {
		d.Team = &teamNames{ID: *r.TeamID, Name: r.TeamName}
	}
	return d
}

func (s *Server) storage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, err := s.Store.Storage(ctx, storageTopJobs)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	rules, err := s.Store.RetentionRules(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := storageDTO{
		DatabaseBytes: st.PageSize * st.PageCount, FreeBytes: st.PageSize * st.FreePages,
		Runs: st.Runs, OutputBytes: st.OutputBytes, OldestRunAt: st.OldestRunAt,
		Alerts: st.Alerts, OldestAlertAt: st.OldestAlertAt, Incidents: st.Incidents,
		AuditEntries: st.AuditEntries, OldestAuditAt: st.OldestAuditAt,
		RetentionDays: s.Monitor.Settings(ctx).RetentionDays,
		Hosts:         []usageDTO{}, Jobs: []usageDTO{}, Rules: []retentionDTO{},
	}
	if s.Config.DataDir != "" {
		if fi, err := os.Stat(filepath.Join(s.Config.DataDir, "croncrow.db-wal")); err == nil {
			out.WALBytes = fi.Size()
		}
	}
	if s.Backups != nil {
		if list, err := s.Backups.List(); err == nil {
			out.Backups = len(list)
			for _, b := range list {
				out.BackupsBytes += b.Size
			}
		}
	}
	for _, h := range st.Hosts {
		out.Hosts = append(out.Hosts, usageDTO{HostID: h.HostID, Hostname: h.Hostname, Runs: h.Runs, OutputBytes: h.OutputBytes, OldestRunAt: h.OldestRunAt})
	}
	for i := range st.Jobs {
		j := &st.Jobs[i]
		label := (&store.Job{Type: j.JobType, Command: j.JobCommand, Unit: j.JobUnit, Description: j.JobDesc}).Label()
		out.Jobs = append(out.Jobs, usageDTO{HostID: j.HostID, Hostname: j.Hostname, JobID: j.JobID, Label: label,
			Runs: j.Runs, OutputBytes: j.OutputBytes, OldestRunAt: j.OldestRunAt})
	}
	for i := range rules {
		out.Rules = append(out.Rules, retentionOut(&rules[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

// cleanMu keeps manual cleanups one at a time.
var cleanMu sync.Mutex

// cleanStorage applies the retention policy now, then gives the freed
// space back to the system when asked (VACUUM: the database is locked
// while it runs).
func (s *Server) cleanStorage(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Vacuum bool `json:"vacuum"`
	}
	if !readJSON(w, r, 1024, &b) {
		return
	}
	if !cleanMu.TryLock() {
		writeError(w, http.StatusConflict, "a cleanup is already running")
		return
	}
	defer cleanMu.Unlock()
	ctx := r.Context()
	n, trimmed, err := s.Monitor.Clean(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if b.Vacuum {
		err = s.Store.Vacuum(ctx)
	} else {
		err = s.Store.Checkpoint(ctx)
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditDetail(r, "runs deleted: %d, outputs cut: %d, vacuum: %t", n, trimmed, b.Vacuum)
	writeJSON(w, http.StatusOK, map[string]any{"deleted_runs": n, "trimmed_runs": trimmed, "vacuumed": b.Vacuum})
}

// retentionBody is a retention rule as the API takes it. MaxOutputBytes
// left out keeps the limit of the rule being changed.
type retentionBody struct {
	Scope          string `json:"scope"`
	JobID          *int64 `json:"job_id"`
	Tag            string `json:"tag"`
	TeamID         *int64 `json:"team_id"`
	Days           int    `json:"days"`
	MaxOutputBytes *int64 `json:"max_output_bytes"`
	// newTeam: TeamID is a team a configuration import is about to make.
	newTeam bool
}

// retentionLimits checks a rule's days and output limit: days from 1 to
// 3650, or 0 when the rule sets an output limit, from 1 KiB to 10 MiB (0:
// none). The limit is -1 when the body leaves it out.
func retentionLimits(b *retentionBody) (int, int64, error) {
	size := int64(-1)
	if b.MaxOutputBytes != nil {
		size = *b.MaxOutputBytes
		if size != 0 && (size < store.MinRetentionOutput || size > store.MaxRetentionOutput) {
			return 0, 0, fmt.Errorf("max_output_bytes must be 0 or from %d to %d", store.MinRetentionOutput, store.MaxRetentionOutput)
		}
	}
	if (b.Days != 0 || size <= 0) && (b.Days < 1 || b.Days > 3650) {
		return 0, 0, errors.New("days must be between 1 and 3650")
	}
	return b.Days, size, nil
}

// retentionRuleFrom validates a rule. The API and configuration imports
// share it; a storeError is not the client's fault.
func (s *Server) retentionRuleFrom(ctx context.Context, b *retentionBody) (*store.RetentionRule, *store.Job, error) {
	days, size, err := retentionLimits(b)
	if err != nil {
		return nil, nil, err
	}
	rule := &store.RetentionRule{Scope: b.Scope, Days: days, MaxOutputBytes: size}
	switch b.Scope {
	case store.RetentionJob:
		if b.JobID == nil {
			return nil, nil, errors.New("job_id is required")
		}
		j, err := s.Store.JobByID(ctx, *b.JobID)
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, errors.New("job_id must name a job")
		}
		if err != nil {
			return nil, nil, storeError{err}
		}
		rule.JobID = &j.ID
		return rule, j, nil
	case store.RetentionTag:
		tag := strings.ToLower(strings.TrimSpace(b.Tag))
		if !store.ValidTag(tag) {
			return nil, nil, errors.New("tag must be 1 to 32 lowercase letters, digits, - or _")
		}
		rule.Tag = tag
		return rule, nil, nil
	case store.RetentionTeam:
		if b.TeamID == nil {
			return nil, nil, errors.New("team_id is required")
		}
		rule.TeamID = b.TeamID
		if b.newTeam {
			return rule, nil, nil
		}
		t, err := s.Store.TeamByID(ctx, *b.TeamID)
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, errors.New("team_id must name a team")
		}
		if err != nil {
			return nil, nil, storeError{err}
		}
		rule.TeamName = t.Name
		return rule, nil, nil
	}
	return nil, nil, errors.New("scope must be job, tag or team")
}

// retentionDetail says what a rule keeps, for the audit log.
func retentionDetail(r *store.RetentionRule) string {
	var parts []string
	if r.Days > 0 {
		parts = append(parts, fmt.Sprintf("keep runs %d days", r.Days))
	}
	if r.MaxOutputBytes > 0 {
		parts = append(parts, fmt.Sprintf("keep %d bytes of output per run", r.MaxOutputBytes))
	}
	return strings.Join(parts, ", ")
}

// auditRule names a rule's job, tag or team in the audit log.
func auditRule(r *http.Request, rule *store.RetentionRule, j *store.Job) {
	switch {
	case j != nil:
		auditTarget(r, "job", j.ID, j.Label()+where(j))
	case rule.JobID != nil:
		auditTarget(r, "job", *rule.JobID, rule.JobLabel())
	case rule.TeamID != nil:
		auditTarget(r, "team", *rule.TeamID, rule.TeamName)
	default:
		auditTarget(r, "tag", 0, rule.Tag)
	}
}

func (s *Server) createRetentionRule(w http.ResponseWriter, r *http.Request) {
	var b retentionBody
	if !readJSON(w, r, 2048, &b) {
		return
	}
	rule, j, err := s.retentionRuleFrom(r.Context(), &b)
	if err != nil {
		var se storeError
		if errors.As(err, &se) {
			s.internalError(w, r, se.err)
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.saveRetentionRule(w, r, rule, j)
}

// saveRetentionRule saves a validated rule and answers with it.
func (s *Server) saveRetentionRule(w http.ResponseWriter, r *http.Request, rule *store.RetentionRule, j *store.Job) {
	auditRule(r, rule, j)
	err := s.Store.SaveRetentionRule(r.Context(), rule)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, fmt.Sprintf("too many retention rules (at most %d)", store.MaxRetentionRules))
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditDetail(r, "%s", retentionDetail(rule))
	saved, err := s.Store.RetentionRuleByID(r.Context(), rule.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, retentionOut(saved))
}

func (s *Server) deleteRetentionRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	rule, err := s.Store.RetentionRuleByID(r.Context(), id)
	if err == nil {
		err = s.Store.DeleteRetentionRule(r.Context(), id)
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "retention rule not found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditRule(r, rule, nil)
	w.WriteHeader(http.StatusNoContent)
}

// --- backups ------------------------------------------------------------------

func (s *Server) backupsOff(w http.ResponseWriter) bool {
	if s.Backups == nil {
		writeError(w, http.StatusNotFound, "backups are not available on this server")
		return true
	}
	return false
}

func (s *Server) listBackups(w http.ResponseWriter, r *http.Request) {
	if s.backupsOff(w) {
		return
	}
	list, err := s.Backups.List()
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) createBackup(w http.ResponseWriter, r *http.Request) {
	if s.backupsOff(w) {
		return
	}
	info, err := s.Backups.Create(r.Context())
	if errors.Is(err, backup.ErrBusy) {
		writeError(w, http.StatusConflict, "a backup is already being made")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	st := s.Monitor.Settings(r.Context())
	if err := s.Backups.Prune(max(st.BackupKeep, 1)); err != nil {
		s.Log.Error("backup retention", "err", err)
	}
	auditTarget(r, "backup", 0, info.Name)
	writeJSON(w, http.StatusCreated, info)
}

// downloadBackup streams a backup file. It holds every secret of the
// server: admins only, recorded in the audit log, never cached.
func (s *Server) downloadBackup(w http.ResponseWriter, r *http.Request) {
	if s.backupsOff(w) {
		return
	}
	name := r.PathValue("name")
	p, err := s.Backups.Path(name)
	if err != nil {
		writeError(w, http.StatusNotFound, "backup not found")
		return
	}
	f, err := os.Open(p)
	if err != nil {
		writeError(w, http.StatusNotFound, "backup not found")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "backup.download", "", auditNote{targetType: "backup", target: name})
	h := w.Header()
	h.Set("Content-Type", "application/vnd.sqlite3")
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, st.ModTime(), io.ReadSeeker(f))
}

func (s *Server) deleteBackup(w http.ResponseWriter, r *http.Request) {
	if s.backupsOff(w) {
		return
	}
	name := r.PathValue("name")
	if err := s.Backups.Delete(name); err != nil {
		if errors.Is(err, backup.ErrNotFound) {
			writeError(w, http.StatusNotFound, "backup not found")
			return
		}
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "backup", 0, name)
	w.WriteHeader(http.StatusNoContent)
}
