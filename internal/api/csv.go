package api

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// At most this many runs in one export (newest first), in pages of 500.
const (
	maxCSVRuns  = 50000
	csvPageSize = 500
)

var unsafeFileChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// runsCSV exports a job's runs (without their output), newest first.
func (s *Server) runsCSV(w http.ResponseWriter, r *http.Request) {
	j := s.loadJob(w, r, store.TeamViewer)
	if j == nil {
		return
	}
	name := unsafeFileChars.ReplaceAllString(j.Label(), "-")
	if len(name) > 60 {
		name = name[:60]
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="croncrow-runs-%d-%s.csv"`, j.ID, name))
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "status", "source", "scheduled_at", "started_at", "ended_at", "duration_ms", "exit_code", "output_size", "output_truncated",
		"cpu_user_ms", "cpu_system_ms", "max_rss_bytes", "io_read_bytes", "io_write_bytes",
		"duration_anomaly", "expected_duration_ms"})
	num := func(v *int64) string {
		if v == nil {
			return ""
		}
		return strconv.FormatInt(*v, 10)
	}
	ts := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	for offset := 0; offset < maxCSVRuns; offset += csvPageSize {
		runs, _, err := s.Store.RunsForJob(r.Context(), j.ID, csvPageSize, offset)
		if err != nil {
			// Headers are gone: cut the file short, and say so in the log.
			s.Log.Error("runs export", "job", j.ID, "err", err)
			break
		}
		for i := range runs {
			run := &runs[i]
			dur, code := "", ""
			if run.DurationMs != nil {
				dur = strconv.FormatInt(*run.DurationMs, 10)
			}
			if run.ExitCode != nil {
				code = strconv.Itoa(*run.ExitCode)
			}
			_ = cw.Write([]string{strconv.FormatInt(run.ID, 10), run.Status, run.Source, ts(run.ScheduledAt), ts(&run.StartedAt), ts(run.EndedAt),
				dur, code, strconv.Itoa(run.OutputSize), strconv.FormatBool(run.OutputTruncated),
				num(run.CPUUserMs), num(run.CPUSystemMs), num(run.MaxRSSBytes), num(run.IOReadBytes), num(run.IOWriteBytes),
				anomalyText(run.DurationAnomaly), num(run.ExpectedDurationMs)})
		}
		if len(runs) < csvPageSize {
			break
		}
	}
	cw.Flush()
}

// anomalyText is a run's duration anomaly for the export ("" for none).
func anomalyText(a *string) string {
	if a == nil {
		return ""
	}
	return *a
}
