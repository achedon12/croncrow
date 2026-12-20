package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/export"
	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/sshpoll"
	"github.com/achedon12/croncrow/internal/store"
)

// Export destinations (1.0.0): server administrators send the finished
// runs, the incidents' events and the audit log to Grafana Loki or a
// syslog collector (internal/export). A Loki URL is https and public
// unless CRONCROW_EXPORT_ALLOW_PRIVATE is set, which also lets syslog
// reach private addresses; link-local and metadata addresses never. A
// password or token is sealed with CRONCROW_SECRET_KEY together with the
// URL: it is never shown again, and another URL needs it again.

const exportNoKey = "storing a Loki password or token needs CRONCROW_SECRET_KEY: set it to 32 random bytes (openssl rand -base64 32) and restart the server"

// errExportNoKey: a credential was given without CRONCROW_SECRET_KEY.
var errExportNoKey = errors.New(exportNoKey)

// exportManager returns the export, made once.
func (s *Server) exportManager() *export.Manager {
	s.exportOnce.Do(func() {
		var sealer *sshpoll.Sealer
		if s.Config.SecretKey != nil {
			var err error
			if sealer, err = sshpoll.NewSealerFor(s.Config.SecretKey, export.SealPurpose); err != nil {
				s.Log.Error("export: credentials cannot be opened", "err", err)
			}
		}
		s.export = export.New(s.Store, sealer, s.exportPolicy(), s.Log)
		s.export.HTTPTLS = s.Config.exportTLS
	})
	return s.export
}

func (s *Server) exportPolicy() netguard.Policy {
	return netguard.Policy{AllowPrivate: s.Config.ExportAllowPrivate, AllowLoopback: s.Config.exportLoopback}
}

// Exporter is the export, which the monitor tells about the runs.
func (s *Server) Exporter() *export.Manager { return s.exportManager() }

// RunExport delivers the events to the destinations and the audit log to
// its stream until ctx is done, then flushes what it can.
func (s *Server) RunExport(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.auditStream().Run(ctx)
	}()
	s.exportManager().Run(ctx)
	<-done
}

type exportDestinationDTO struct {
	store.ExportDestination
	// SecretSet: a password or token is stored (never shown).
	SecretSet bool `json:"secret_set"`
	// Status: new (nothing sent yet), ok or error (the last delivery
	// failed); Queued: events waiting, in memory and in the backlog.
	Status string `json:"status"`
	Queued int    `json:"queued"`
}

func (s *Server) toExportDestination(ctx context.Context, d *store.ExportDestination) exportDestinationDTO {
	out := exportDestinationDTO{ExportDestination: *d, SecretSet: len(d.Secret) > 0, Queued: s.exportManager().Queued(ctx, d.ID)}
	switch {
	case d.LastErrorAt != nil && (d.LastSuccessAt == nil || d.LastErrorAt.After(*d.LastSuccessAt)):
		out.Status = "error"
	case d.LastSuccessAt != nil:
		out.Status = "ok"
	default:
		out.Status = "new"
	}
	return out
}

type exportBody struct {
	Name    *string `json:"name"`
	Type    *string `json:"type"`
	Enabled *bool   `json:"enabled"`
	// Loki.
	URL      *string `json:"url"`
	Tenant   *string `json:"tenant"`
	Auth     *string `json:"auth"`
	Username *string `json:"username"`
	// Secret: the password (basic) or token (bearer); write only.
	Secret *string `json:"secret"`
	// Syslog.
	Address    *string `json:"address"`
	Transport  *string `json:"transport"`
	CAPEM      *string `json:"ca_pem"`
	ServerName *string `json:"server_name"`
	Facility   *int    `json:"facility"`
	// Filters.
	Kinds         *[]string `json:"kinds"`
	Statuses      *[]string `json:"statuses"`
	Tags          *[]string `json:"tags"`
	TeamFilter    *bool     `json:"team_filter"`
	Teams         *[]int64  `json:"teams"`
	IncludeOutput *bool     `json:"include_output"`
}

// exportBodyLimit leaves room for a CA certificate chain.
const exportBodyLimit = export.MaxCAPEM + 16<<10

func setIf[T any](dst *T, src *T) {
	if src != nil {
		*dst = *src
	}
}

// applyExportBody checks a body and applies it to d. A password or token,
// when given, comes back sealed into d with the URL. Changing the URL to
// another target, or the authentication, without giving it again is
// refused: a secret is only ever sent where it was given for.
func (s *Server) applyExportBody(ctx context.Context, b *exportBody, d *store.ExportDestination) error {
	oldURL, oldAuth := d.URL, d.Auth
	setIf(&d.Name, b.Name)
	setIf(&d.Enabled, b.Enabled)
	setIf(&d.URL, b.URL)
	setIf(&d.Tenant, b.Tenant)
	if b.Auth != nil {
		d.Auth = strings.ToLower(strings.TrimSpace(*b.Auth))
		if d.Auth == "none" {
			d.Auth = export.AuthNone
		}
	}
	setIf(&d.Username, b.Username)
	setIf(&d.Address, b.Address)
	if b.Transport != nil {
		d.Transport = strings.ToLower(strings.TrimSpace(*b.Transport))
	}
	setIf(&d.CAPEM, b.CAPEM)
	setIf(&d.ServerName, b.ServerName)
	setIf(&d.Facility, b.Facility)
	setIf(&d.Kinds, b.Kinds)
	setIf(&d.Statuses, b.Statuses)
	setIf(&d.Tags, b.Tags)
	setIf(&d.TeamFilter, b.TeamFilter)
	setIf(&d.Teams, b.Teams)
	setIf(&d.IncludeOutput, b.IncludeOutput)
	if len(d.Teams) > export.MaxTeams || len(d.Kinds) > 10 || len(d.Statuses) > 10 || len(d.Tags) > 50 {
		return errors.New("too many teams, kinds, statuses or tags")
	}
	if err := export.Validate(d, s.exportPolicy()); err != nil {
		return err
	}
	for _, id := range d.Teams {
		ok, err := s.Store.TeamExists(ctx, id)
		if err != nil {
			return storeError{err}
		}
		if !ok {
			return errors.New("teams: a team does not exist")
		}
	}
	if d.Type != store.ExportLoki || d.Auth == export.AuthNone {
		if b.Secret != nil && *b.Secret != "" {
			return errors.New("secret: only for a Loki with basic or bearer authentication")
		}
		d.Secret = nil
		return nil
	}
	if b.Secret == nil {
		switch {
		case len(d.Secret) == 0:
			return errors.New("secret: the password (basic) or token (bearer) is required")
		case !netguard.SameTarget(oldURL, d.URL):
			return errors.New("secret: changing the URL needs the password or token again")
		case oldAuth != d.Auth:
			return errors.New("secret: changing the authentication needs the password or token again")
		}
		return nil
	}
	if err := export.ValidSecret(*b.Secret); err != nil {
		return err
	}
	sealer := s.exportManager().Sealer
	if sealer == nil {
		return errExportNoKey
	}
	sealed, err := export.SealSecret(sealer, d.URL, *b.Secret)
	if err != nil {
		return storeError{err}
	}
	d.Secret = sealed
	return nil
}

// exportBodyError answers a refused body: 409 without the secret key,
// 500 for the database, 400 otherwise.
func (s *Server) exportBodyError(w http.ResponseWriter, r *http.Request, err error) {
	var se storeError
	switch {
	case errors.Is(err, errExportNoKey):
		writeError(w, http.StatusConflict, err.Error())
	case errors.As(err, &se):
		s.internalError(w, r, se.err)
	default:
		writeError(w, http.StatusBadRequest, err.Error())
	}
}

// exportAudit fills the audit entry of a change of d; secret says what
// happened to its credential ("set", "replaced", "" for nothing). Never
// the credential itself.
func exportAudit(r *http.Request, d *store.ExportDestination, secret string) {
	auditTarget(r, "export_destination", d.ID, d.Name)
	target := d.URL
	if d.Type == store.ExportSyslog {
		target = d.Transport + "://" + d.Address
	}
	auditDetail(r, "%s %s, enabled %t", d.Type, logsafe.String(target), d.Enabled)
	if len(d.Kinds) > 0 {
		auditDetail(r, "kinds: %s", strings.Join(d.Kinds, ", "))
	}
	if d.TeamFilter {
		auditDetail(r, "teams: %v", d.Teams)
	}
	if d.IncludeOutput {
		auditDetail(r, "with run output")
	}
	if secret != "" {
		auditDetail(r, "%s: %s", d.Auth, secret)
	}
}

func (s *Server) listExportDestinations(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ExportDestinations(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]exportDestinationDTO, 0, len(list))
	for i := range list {
		out = append(out, s.toExportDestination(r.Context(), &list[i]))
	}
	writeJSON(w, http.StatusOK, paged[exportDestinationDTO]{Items: out, Total: len(out)})
}

func (s *Server) exportDestination(w http.ResponseWriter, r *http.Request) (*store.ExportDestination, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	d, err := s.Store.ExportDestinationByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "export destination not found")
		return nil, false
	}
	return d, true
}

func (s *Server) getExportDestination(w http.ResponseWriter, r *http.Request) {
	if d, ok := s.exportDestination(w, r); ok {
		writeJSON(w, http.StatusOK, s.toExportDestination(r.Context(), d))
	}
}

func (s *Server) saveExportError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrExportNameTaken), errors.Is(err, store.ErrTooManyExportDestinations):
		writeError(w, http.StatusConflict, err.Error())
	default:
		s.notFoundOr(w, r, err, "export destination not found")
	}
}

func (s *Server) createExportDestination(w http.ResponseWriter, r *http.Request) {
	var b exportBody
	if !readJSON(w, r, exportBodyLimit, &b) {
		return
	}
	d := &store.ExportDestination{Enabled: true, Facility: 16, Teams: []int64{}}
	if b.Type != nil {
		d.Type = strings.ToLower(strings.TrimSpace(*b.Type))
	}
	if d.Type == store.ExportSyslog {
		d.Transport = export.TransportTCP
	}
	if err := s.applyExportBody(r.Context(), &b, d); err != nil {
		s.exportBodyError(w, r, err)
		return
	}
	if err := s.Store.CreateExportDestination(r.Context(), d, time.Now()); err != nil {
		s.saveExportError(w, r, err)
		return
	}
	secret := ""
	if len(d.Secret) > 0 {
		secret = "set"
	}
	exportAudit(r, d, secret)
	s.reloadExport(r)
	created, err := s.Store.ExportDestinationByID(r.Context(), d.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.toExportDestination(r.Context(), created))
}

func (s *Server) patchExportDestination(w http.ResponseWriter, r *http.Request) {
	d, ok := s.exportDestination(w, r)
	if !ok {
		return
	}
	var b exportBody
	if !readJSON(w, r, exportBodyLimit, &b) {
		return
	}
	if b.Type != nil && strings.ToLower(strings.TrimSpace(*b.Type)) != d.Type {
		writeError(w, http.StatusBadRequest, "type: a destination's type cannot change; make another one")
		return
	}
	if err := s.applyExportBody(r.Context(), &b, d); err != nil {
		s.exportBodyError(w, r, err)
		return
	}
	if err := s.Store.UpdateExportDestination(r.Context(), d, time.Now()); err != nil {
		s.saveExportError(w, r, err)
		return
	}
	secret := ""
	if b.Secret != nil && len(d.Secret) > 0 {
		secret = "replaced"
	}
	exportAudit(r, d, secret)
	s.reloadExport(r)
	updated, err := s.Store.ExportDestinationByID(r.Context(), d.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.toExportDestination(r.Context(), updated))
}

func (s *Server) deleteExportDestination(w http.ResponseWriter, r *http.Request) {
	d, ok := s.exportDestination(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteExportDestination(r.Context(), d.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "export_destination", d.ID, d.Name)
	s.reloadExport(r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testExportDestination(w http.ResponseWriter, r *http.Request) {
	d, ok := s.exportDestination(w, r)
	if !ok {
		return
	}
	err := s.exportManager().Test(r.Context(), d)
	res := struct {
		OK    bool   `json:"ok"`
		Error string `json:"error,omitempty"`
	}{OK: err == nil}
	auditTarget(r, "export_destination", d.ID, d.Name)
	if err != nil {
		res.Error = logsafe.Err(err)
		auditDetail(r, "test failed: %s", res.Error)
	} else {
		auditDetail(r, "test event sent")
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) reloadExport(r *http.Request) {
	if err := s.exportManager().Reload(r.Context()); err != nil {
		s.Log.Error("export: destinations not reloaded", "err", err)
	}
}
