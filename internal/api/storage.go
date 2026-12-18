package api

import (
	"context"
	"errors"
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
	ID        int64     `json:"id"`
	Scope     string    `json:"scope"`
	JobID     *int64    `json:"job_id"`
	Job       *jobRef   `json:"job,omitempty"`
	Tag       string    `json:"tag"`
	Days      int       `json:"days"`
	CreatedAt time.Time `json:"created_at"`
}

func retentionOut(r *store.RetentionRule) retentionDTO {
	d := retentionDTO{ID: r.ID, Scope: r.Scope, JobID: r.JobID, Tag: r.Tag, Days: r.Days, CreatedAt: r.CreatedAt}
	if r.JobID != nil {
		d.Job = &jobRef{ID: *r.JobID, Hostname: r.Hostname, Label: r.JobLabel(), Type: r.JobType}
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
	n, err := s.Monitor.PruneNow(ctx)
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
	auditDetail(r, "runs deleted: %d, vacuum: %t", n, b.Vacuum)
	writeJSON(w, http.StatusOK, map[string]any{"deleted_runs": n, "vacuumed": b.Vacuum})
}

// retentionBody is a retention rule as the API takes it.
type retentionBody struct {
	Scope string `json:"scope"`
	JobID *int64 `json:"job_id"`
	Tag   string `json:"tag"`
	Days  int    `json:"days"`
}

// retentionRuleFrom validates a rule. The API and configuration imports
// share it; a storeError is not the client's fault.
func (s *Server) retentionRuleFrom(ctx context.Context, b *retentionBody) (*store.RetentionRule, *store.Job, error) {
	if b.Days < 1 || b.Days > 3650 {
		return nil, nil, errors.New("days must be between 1 and 3650")
	}
	rule := &store.RetentionRule{Scope: b.Scope, Days: b.Days}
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
	}
	return nil, nil, errors.New("scope must be job or tag")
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
	if j != nil {
		auditTarget(r, "job", j.ID, j.Label()+where(j))
	} else {
		auditTarget(r, "tag", 0, rule.Tag)
	}
	err = s.Store.SaveRetentionRule(r.Context(), rule)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "too many retention rules (at most 500)")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditDetail(r, "keep runs %d days", rule.Days)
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
	if rule.JobID != nil {
		auditTarget(r, "job", *rule.JobID, rule.JobLabel())
	} else {
		auditTarget(r, "tag", 0, rule.Tag)
	}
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
