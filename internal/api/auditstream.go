package api

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/export"
	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/store"
)

// The audit log stream and export (1.0.0). Server administrators stream
// every audit entry to a webhook, signed with HMAC-SHA256 (see
// internal/export's AuditStream), and download the audit log of a period
// as CSV or JSON. The webhook's URL follows the export's rules (https
// and public unless CRONCROW_EXPORT_ALLOW_PRIVATE is set); its signing
// secret is generated (shown once) or given, sealed with
// CRONCROW_SECRET_KEY together with the URL, never shown again, and
// another URL needs it again.

// Bounds of an export of the audit log.
const (
	// AuditExportMaxRows is the most entries of an export: the oldest of
	// the period, X-Croncrow-Truncated says when there were more.
	AuditExportMaxRows = 100000
	// AuditExportMaxDays is the longest period of an export.
	AuditExportMaxDays = 366
)

// auditStream returns the stream, made once. It opens the secrets with
// the export's sealer, and follows the export's address policy.
func (s *Server) auditStream() *export.AuditStream {
	s.auditStreamOnce.Do(func() {
		m := s.exportManager()
		s.auditStreamer = export.NewAuditStream(s.Store, m.Sealer, s.exportPolicy(), s.Log)
		s.auditStreamer.HTTPTLS = s.Config.exportTLS
	})
	return s.auditStreamer
}

type auditWebhookDTO struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
	// SecretSet: a signing secret is stored (never shown again).
	SecretSet       bool       `json:"secret_set"`
	LastDeliveredID *int64     `json:"last_delivered_id"`
	LastDeliveredAt *time.Time `json:"last_delivered_at"`
	LastError       string     `json:"last_error"`
	LastErrorAt     *time.Time `json:"last_error_at"`
	// Status: off, new (nothing delivered yet), ok or error (the last
	// delivery failed); Pending: the entries not delivered yet.
	Status  string `json:"status"`
	Pending int    `json:"pending"`
	// Secret is the generated secret, in the answer that made it only.
	Secret string `json:"secret,omitempty"`
}

func (s *Server) toAuditWebhook(r *http.Request, wh *store.AuditWebhook) (auditWebhookDTO, error) {
	out := auditWebhookDTO{Enabled: wh.Enabled, URL: wh.URL, SecretSet: len(wh.Secret) > 0, LastDeliveredID: wh.LastDeliveredID,
		LastDeliveredAt: wh.LastDeliveredAt, LastError: wh.LastError, LastErrorAt: wh.LastErrorAt}
	switch {
	case !wh.Enabled:
		out.Status = "off"
	case wh.LastErrorAt != nil && (wh.LastDeliveredAt == nil || !wh.LastErrorAt.Before(*wh.LastDeliveredAt)):
		out.Status = "error"
	case wh.LastDeliveredAt != nil:
		out.Status = "ok"
	default:
		out.Status = "new"
	}
	if wh.Enabled {
		cur, ok, err := s.Store.EventCursor(r.Context(), export.CursorAuditStream)
		if err != nil {
			return out, err
		}
		if ok {
			if out.Pending, err = s.Store.CountAuditAfter(r.Context(), cur); err != nil {
				return out, err
			}
		}
	}
	return out, nil
}

func (s *Server) writeAuditWebhook(w http.ResponseWriter, r *http.Request, wh *store.AuditWebhook, secret string) {
	out, err := s.toAuditWebhook(r, wh)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out.Secret = secret
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getAuditWebhook(w http.ResponseWriter, r *http.Request) {
	wh, err := s.Store.AuditWebhook(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.writeAuditWebhook(w, r, wh, "")
}

type auditWebhookBody struct {
	Enabled *bool   `json:"enabled"`
	URL     *string `json:"url"`
	// Secret: the signing secret to use; write only. GenerateSecret makes
	// a new one instead, returned once.
	Secret         *string `json:"secret"`
	GenerateSecret bool    `json:"generate_secret"`
}

// webhookTarget is what the audit log says of a URL: its scheme and
// host, never its path or query, which may hold a token.
func webhookTarget(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return logsafe.String(u.Scheme + "://" + u.Host)
}

func (s *Server) putAuditWebhook(w http.ResponseWriter, r *http.Request) {
	var b auditWebhookBody
	if !readJSON(w, r, 8<<10, &b) {
		return
	}
	wh, err := s.Store.AuditWebhook(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	oldURL := wh.URL
	setIf(&wh.Enabled, b.Enabled)
	setIf(&wh.URL, b.URL)
	u, err := export.ParseWebhookURL(wh.URL, s.exportPolicy())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	wh.URL = u
	secret, how := "", ""
	switch {
	case b.GenerateSecret && b.Secret != nil:
		writeError(w, http.StatusBadRequest, "secret: give one or generate one, not both")
		return
	case b.GenerateSecret:
		secret, how = export.GenerateWebhookSecret(), "generated"
	case b.Secret != nil:
		if err := export.ValidWebhookSecret(*b.Secret); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		secret, how = *b.Secret, "given"
	case len(wh.Secret) == 0:
		writeError(w, http.StatusBadRequest, "secret: generate a signing secret or give one")
		return
	case !netguard.SameTarget(oldURL, wh.URL):
		writeError(w, http.StatusBadRequest, "secret: changing the URL needs the signing secret again (give it or generate a new one)")
		return
	}
	if secret != "" {
		sealer := s.exportManager().Sealer
		if sealer == nil {
			writeError(w, http.StatusConflict, "storing the signing secret needs CRONCROW_SECRET_KEY: set it to 32 random bytes (openssl rand -base64 32) and restart the server")
			return
		}
		sealed, err := export.SealSecret(sealer, wh.URL, secret)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		wh.Secret = sealed
	}
	if err := s.Store.SaveAuditWebhook(r.Context(), wh, time.Now()); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "audit_webhook", 0, "audit log stream")
	auditDetail(r, "%s, enabled %t", webhookTarget(wh.URL), wh.Enabled)
	if how != "" {
		auditDetail(r, "signing secret %s", how)
	}
	s.auditStream().Wake()
	saved, err := s.Store.AuditWebhook(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if how != "generated" {
		secret = ""
	}
	s.writeAuditWebhook(w, r, saved, secret)
}

func (s *Server) deleteAuditWebhook(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteAuditWebhook(r.Context(), export.CursorAuditStream); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "audit_webhook", 0, "audit log stream")
	s.auditStream().Wake()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testAuditWebhook(w http.ResponseWriter, r *http.Request) {
	wh, err := s.Store.AuditWebhook(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if wh.URL == "" {
		writeError(w, http.StatusNotFound, "no audit log stream is set")
		return
	}
	err = s.auditStream().Test(r.Context(), wh)
	res := struct {
		OK    bool   `json:"ok"`
		Error string `json:"error,omitempty"`
	}{OK: err == nil}
	auditTarget(r, "audit_webhook", 0, "audit log stream")
	if err != nil {
		res.Error = logsafe.Err(err)
		auditDetail(r, "test failed: %s", res.Error)
	} else {
		auditDetail(r, "test entry delivered")
	}
	writeJSON(w, http.StatusOK, res)
}

// --- export -------------------------------------------------------------------

// auditCSVHeader names the columns of the CSV export.
var auditCSVHeader = []string{"id", "at", "actor", "user_id", "api_token", "action", "target_type", "target_id", "target", "details", "ip"}

func optID(v *int64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatInt(*v, 10)
}

// exportAuditLog streams the audit log of a period as CSV or JSON (an
// array), oldest first, and records the export itself.
func (s *Server) exportAuditLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	format := q.Get("format")
	if format != "csv" && format != "json" {
		writeError(w, http.StatusBadRequest, "format must be csv or json")
		return
	}
	if q.Get("from") == "" || q.Get("to") == "" {
		writeError(w, http.StatusBadRequest, "from and to are required (RFC 3339 times)")
		return
	}
	f, msg := auditFilterOf(r)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if !f.To.After(f.From) {
		writeError(w, http.StatusBadRequest, "to must be after from")
		return
	}
	if f.To.Sub(f.From) > AuditExportMaxDays*24*time.Hour {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("the period is %d days at most", AuditExportMaxDays))
		return
	}
	// The export holds what was recorded when it was asked for, not its
	// own entry.
	top, err := s.Store.MaxAuditID(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	f.MaxID = top
	total := 0
	if top > 0 {
		if total, err = s.Store.CountAudit(r.Context(), f); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	// each streams the entries (none in an empty audit log).
	each := func(fn func(*store.AuditEntry) error) error {
		if top == 0 {
			return nil
		}
		return s.Store.EachAudit(r.Context(), f, AuditExportMaxRows, fn)
	}
	n := min(total, AuditExportMaxRows)
	note := auditNote{targetType: "audit_log", target: "audit log"}
	note.details = append(note.details, fmt.Sprintf("%s, %s to %s, %d entries", format, f.From.UTC().Format(time.RFC3339),
		f.To.UTC().Format(time.RFC3339), n))
	var filters []string
	if f.Q != "" {
		filters = append(filters, "q="+strconv.Quote(logsafe.String(f.Q)))
	}
	if f.Action != "" {
		filters = append(filters, "action="+logsafe.String(f.Action))
	}
	if f.UserID > 0 {
		filters = append(filters, "user="+strconv.FormatInt(f.UserID, 10))
	}
	if len(filters) > 0 {
		note.details = append(note.details, "filters: "+strings.Join(filters, " "))
	}
	s.audit(r, "audit.export", "", note)

	name := fmt.Sprintf("croncrow-audit-%s-%s.%s", f.From.UTC().Format("20060102"), f.To.UTC().Format("20060102"), format)
	h := w.Header()
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Croncrow-Total", strconv.Itoa(total))
	if total > AuditExportMaxRows {
		h.Set("X-Croncrow-Truncated", "true")
	}
	bw := bufio.NewWriterSize(w, 32<<10)
	if format == "csv" {
		h.Set("Content-Type", "text/csv; charset=utf-8")
		cw := csv.NewWriter(bw)
		_ = cw.Write(auditCSVHeader)
		err = each(func(e *store.AuditEntry) error {
			return cw.Write([]string{strconv.FormatInt(e.ID, 10), e.At.UTC().Format(time.RFC3339), csvCell(e.Actor), optID(e.UserID),
				csvCell(e.APIToken), csvCell(e.Action), csvCell(e.TargetType), optID(e.TargetID), csvCell(e.Target), csvCell(e.Details), csvCell(e.IP)})
		})
		cw.Flush()
		if err == nil {
			err = cw.Error()
		}
	} else {
		h.Set("Content-Type", "application/json")
		_, _ = bw.WriteString("[")
		first := true
		err = each(func(e *store.AuditEntry) error {
			b, err := json.Marshal(e)
			if err != nil {
				return err
			}
			if !first {
				_, _ = bw.WriteString(",")
			}
			first = false
			_, _ = bw.WriteString("\n")
			_, err = bw.Write(b)
			return err
		})
		_, _ = bw.WriteString("\n]\n")
	}
	if ferr := bw.Flush(); err == nil {
		err = ferr
	}
	if err != nil && !errors.Is(err, r.Context().Err()) {
		s.Log.Warn("audit log export cut short", "err", logsafe.Err(err))
	}
}
