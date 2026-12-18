package api

import (
	"bufio"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/store"
	"github.com/achedon12/croncrow/internal/version"
)

// metricsAuthorized checks the bearer token in constant time (hashes
// first, so its length does not show either).
func (s *Server) metricsAuthorized(r *http.Request) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || got == "" {
		return false
	}
	a, b := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(s.Config.MetricsToken))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

// labelEscaper escapes a label value for the text exposition format.
var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

type metricsWriter struct {
	w *bufio.Writer
}

func (m *metricsWriter) family(name, typ, help string) {
	fmt.Fprintf(m.w, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
}

func (m *metricsWriter) sample(name string, value float64, labels ...string) {
	// bufio.Writer errors stick: the one that matters is Flush's, checked
	// at the end.
	var b strings.Builder
	b.WriteString(name)
	if len(labels) > 0 {
		b.WriteByte('{')
		for i := 0; i+1 < len(labels); i += 2 {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, `%s="%s"`, labels[i], labelEscaper.Replace(labels[i+1]))
		}
		b.WriteByte('}')
	}
	b.WriteByte(' ')
	b.WriteString(strconv.FormatFloat(value, 'f', -1, 64))
	b.WriteByte('\n')
	_, _ = m.w.WriteString(b.String())
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// metrics serves Prometheus metrics, when CRONCROW_METRICS_TOKEN is set,
// to requests that bear it.
func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	if s.Config.MetricsToken == "" {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if !s.metricsAuthorized(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="croncrow metrics"`)
		writeError(w, http.StatusUnauthorized, "missing or wrong metrics token")
		return
	}
	ctx := r.Context()
	hosts, err := s.Store.Hosts(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	jobs, err := s.Store.Jobs(ctx, store.JobFilter{})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	success, err := s.Store.JobTimes(ctx, store.StatusSuccess)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	missed, err := s.Store.MissedCountsSince(ctx, time.Now().Add(-24*time.Hour))
	if err != nil {
		s.internalError(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	m := &metricsWriter{w: bufio.NewWriter(w)}
	defer func() {
		if err := m.w.Flush(); err != nil {
			s.Log.Debug("metrics: response cut short", "err", err)
		}
	}()

	m.family("croncrow_build_info", "gauge", "The version of the Croncrow server.")
	m.sample("croncrow_build_info", 1, "version", version.Version)

	m.family("croncrow_host_up", "gauge", "Whether the host's agent reports (1) or is offline (0).")
	for i := range hosts {
		h := &hosts[i]
		m.sample("croncrow_host_up", b2f(!h.Offline), "host_id", strconv.FormatInt(h.ID, 10), "host", h.Hostname)
	}
	m.family("croncrow_host_last_seen_timestamp_seconds", "gauge", "When the host's agent last reported.")
	for i := range hosts {
		h := &hosts[i]
		if h.LastSeenAt != nil {
			m.sample("croncrow_host_last_seen_timestamp_seconds", float64(h.LastSeenAt.Unix()), "host_id", strconv.FormatInt(h.ID, 10), "host", h.Hostname)
		}
	}

	labels := make([][]string, len(jobs))
	for i := range jobs {
		j := &jobs[i]
		host := j.Hostname
		if j.IsPush() {
			host = ""
		}
		labels[i] = []string{"job_id", strconv.FormatInt(j.ID, 10), "host", host, "job", j.Label(), "type", j.Type}
	}
	m.family("croncrow_job_status", "gauge", "The job's status, as the status label of a sample set to 1: ok, failing, missed, running or unknown.")
	for i := range jobs {
		m.sample("croncrow_job_status", 1, append(labels[i], "status", jobs[i].Status)...)
	}
	m.family("croncrow_job_last_run_timestamp_seconds", "gauge", "When the job's latest run started.")
	for i := range jobs {
		if jobs[i].LastRunAt != nil {
			m.sample("croncrow_job_last_run_timestamp_seconds", float64(jobs[i].LastRunAt.Unix()), labels[i]...)
		}
	}
	m.family("croncrow_job_last_success_timestamp_seconds", "gauge", "When the job's latest successful run started.")
	for i := range jobs {
		if t, ok := success[jobs[i].ID]; ok {
			m.sample("croncrow_job_last_success_timestamp_seconds", float64(t), labels[i]...)
		}
	}
	m.family("croncrow_job_last_duration_seconds", "gauge", "How long the job's latest finished run took.")
	for i := range jobs {
		if d := jobs[i].LastDurationMs; d != nil {
			m.sample("croncrow_job_last_duration_seconds", float64(*d)/1000, labels[i]...)
		}
	}
	m.family("croncrow_job_missed_runs_24h", "gauge", "Runs of the job missed in the last 24 hours.")
	for i := range jobs {
		m.sample("croncrow_job_missed_runs_24h", float64(missed[jobs[i].ID]), labels[i]...)
	}
}
