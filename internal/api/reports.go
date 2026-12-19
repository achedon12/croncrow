package api

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// Report periods, in days.
var reportPeriods = map[int]bool{7: true, 30: true, 90: true}

// reportTop is how many jobs the slowest and most failing lists hold.
const reportTop = 10

type reportCounts struct {
	Runs    int `json:"runs"`
	Success int `json:"success"`
	Failed  int `json:"failed"`
	Missed  int `json:"missed"`
	Unknown int `json:"unknown"`
	// SuccessRate: successes among the runs with an outcome and the missed
	// ones; OnTimeRate: the runs that started among those expected (the
	// started ones and the missed ones). nil without data.
	SuccessRate *float64 `json:"success_rate"`
	OnTimeRate  *float64 `json:"on_time_rate"`
}

func (c *reportCounts) add(o reportCounts) {
	c.Runs += o.Runs
	c.Success += o.Success
	c.Failed += o.Failed
	c.Missed += o.Missed
	c.Unknown += o.Unknown
}

func (c *reportCounts) rates() {
	c.SuccessRate, c.OnTimeRate = nil, nil
	if d := c.Success + c.Failed + c.Missed; d > 0 {
		v := float64(c.Success) / float64(d)
		c.SuccessRate = &v
	}
	if d := c.Runs + c.Missed; d > 0 {
		v := float64(c.Runs) / float64(d)
		c.OnTimeRate = &v
	}
}

type jobReportDTO struct {
	JobID    int64    `json:"job_id"`
	HostID   int64    `json:"host_id"`
	Hostname string   `json:"hostname"`
	Label    string   `json:"label"`
	Type     string   `json:"type"`
	Push     bool     `json:"push"`
	Removed  bool     `json:"removed"`
	Tags     []string `json:"tags"`
	reportCounts
	MedianMs *int64 `json:"median_ms"`
	P95Ms    *int64 `json:"p95_ms"`
	MaxMs    *int64 `json:"max_ms"`
}

type groupReportDTO struct {
	Key    string `json:"key"`
	HostID *int64 `json:"host_id,omitempty"`
	Push   bool   `json:"push,omitempty"`
	Jobs   int    `json:"jobs"`
	reportCounts
}

type reportDTO struct {
	Days          int              `json:"days"`
	From          time.Time        `json:"from"`
	To            time.Time        `json:"to"`
	RetentionDays int              `json:"retention_days"`
	Totals        reportCounts     `json:"totals"`
	Jobs          []jobReportDTO   `json:"jobs"`
	Hosts         []groupReportDTO `json:"hosts"`
	Tags          []groupReportDTO `json:"tags"`
	Slowest       []jobReportDTO   `json:"slowest"`
	MostFailing   []jobReportDTO   `json:"most_failing"`
}

// buildReport computes the reliability report of the period asked for,
// limited to a tag or a host when asked.
func (s *Server) buildReport(w http.ResponseWriter, r *http.Request) (*reportDTO, bool) {
	q := r.URL.Query()
	days := 30
	if v := q.Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || !reportPeriods[n] {
			writeError(w, http.StatusBadRequest, "days must be 7, 30 or 90")
			return nil, false
		}
		days = n
	}
	tag, ok := queryTag(w, r)
	if !ok {
		return nil, false
	}
	var hostID int64
	if v := q.Get("host"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusBadRequest, "host must be an id")
			return nil, false
		}
		hostID = id
	}
	now := time.Now().UTC()
	from := now.AddDate(0, 0, -days)
	sc, ok := s.teamParam(w, r)
	if !ok {
		return nil, false
	}
	reports, err := s.Store.JobReports(r.Context(), from, sc)
	if err != nil {
		s.internalError(w, r, err)
		return nil, false
	}
	out := &reportDTO{Days: days, From: from, To: now, RetentionDays: s.Monitor.Settings(r.Context()).RetentionDays,
		Jobs: []jobReportDTO{}, Hosts: []groupReportDTO{}, Tags: []groupReportDTO{}}
	hosts := map[int64]*groupReportDTO{}
	tags := map[string]*groupReportDTO{}
	for i := range reports {
		jr := &reports[i]
		effective := jr.EffectiveTags()
		if tag != "" && !store.HasAnyTag(effective, []string{tag}) {
			continue
		}
		if hostID != 0 && jr.HostID != hostID {
			continue
		}
		c := reportCounts{Runs: jr.Runs, Success: jr.Success, Failed: jr.Failed, Missed: jr.Missed, Unknown: jr.Unknown}
		c.rates()
		if effective == nil {
			effective = []string{}
		}
		d := jobReportDTO{JobID: jr.JobID, HostID: jr.HostID, Hostname: jr.Hostname, Label: jr.JobLabel(), Type: jr.JobType,
			Push: jr.JobType == store.JobPush, Removed: jr.Removed, Tags: effective, reportCounts: c,
			MedianMs: jr.MedianMs, P95Ms: jr.P95Ms, MaxMs: jr.MaxMs}
		out.Jobs = append(out.Jobs, d)
		out.Totals.add(c)
		h := hosts[jr.HostID]
		if h == nil {
			id := jr.HostID
			h = &groupReportDTO{Key: jr.Hostname, HostID: &id, Push: d.Push}
			hosts[jr.HostID] = h
		}
		h.Jobs++
		h.add(c)
		for _, t := range effective {
			g := tags[t]
			if g == nil {
				g = &groupReportDTO{Key: t}
				tags[t] = g
			}
			g.Jobs++
			g.add(c)
		}
	}
	out.Totals.rates()
	for _, h := range hosts {
		h.rates()
		out.Hosts = append(out.Hosts, *h)
	}
	for _, g := range tags {
		g.rates()
		out.Tags = append(out.Tags, *g)
	}
	sort.Slice(out.Hosts, func(a, b int) bool { return out.Hosts[a].Key < out.Hosts[b].Key })
	sort.Slice(out.Tags, func(a, b int) bool { return out.Tags[a].Key < out.Tags[b].Key })
	sort.SliceStable(out.Jobs, func(a, b int) bool {
		if out.Jobs[a].Hostname != out.Jobs[b].Hostname {
			return out.Jobs[a].Hostname < out.Jobs[b].Hostname
		}
		return out.Jobs[a].Label < out.Jobs[b].Label
	})
	slow := make([]jobReportDTO, 0, len(out.Jobs))
	failing := make([]jobReportDTO, 0, len(out.Jobs))
	for _, j := range out.Jobs {
		if j.P95Ms != nil {
			slow = append(slow, j)
		}
		if j.Failed+j.Missed > 0 {
			failing = append(failing, j)
		}
	}
	sort.SliceStable(slow, func(a, b int) bool { return *slow[a].P95Ms > *slow[b].P95Ms })
	sort.SliceStable(failing, func(a, b int) bool {
		return failing[a].Failed+failing[a].Missed > failing[b].Failed+failing[b].Missed
	})
	out.Slowest, out.MostFailing = slow[:min(reportTop, len(slow))], failing[:min(reportTop, len(failing))]
	return out, true
}

func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	rep, ok := s.buildReport(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

// csvCell keeps a value a spreadsheet would read as a formula as text.
func csvCell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

func rateCell(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v*100, 'f', 2, 64)
}

func msCell(v *int64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatInt(*v, 10)
}

// reportCSV exports a report: its jobs (default), hosts or tags.
func (s *Server) reportCSV(w http.ResponseWriter, r *http.Request) {
	group := r.URL.Query().Get("group")
	switch group {
	case "":
		group = "jobs"
	case "jobs", "hosts", "tags":
	default:
		writeError(w, http.StatusBadRequest, "group must be jobs, hosts or tags")
		return
	}
	rep, ok := s.buildReport(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="croncrow-report-%s-%dd-%s.csv"`, group, rep.Days, rep.To.Format("2006-01-02")))
	cw := csv.NewWriter(w)
	counts := func(c reportCounts) []string {
		return []string{strconv.Itoa(c.Runs), strconv.Itoa(c.Success), strconv.Itoa(c.Failed), strconv.Itoa(c.Missed), strconv.Itoa(c.Unknown),
			rateCell(c.SuccessRate), rateCell(c.OnTimeRate)}
	}
	head := []string{"runs", "success", "failed", "missed", "unknown", "success_rate_percent", "on_time_rate_percent"}
	switch group {
	case "jobs":
		_ = cw.Write(append(append([]string{"job_id", "host", "job", "type", "tags"}, head...), "median_ms", "p95_ms", "max_ms"))
		for _, j := range rep.Jobs {
			row := []string{strconv.FormatInt(j.JobID, 10), csvCell(j.Hostname), csvCell(j.Label), j.Type, csvCell(strings.Join(j.Tags, " "))}
			_ = cw.Write(append(append(row, counts(j.reportCounts)...), msCell(j.MedianMs), msCell(j.P95Ms), msCell(j.MaxMs)))
		}
	default:
		list, name := rep.Hosts, "host"
		if group == "tags" {
			list, name = rep.Tags, "tag"
		}
		_ = cw.Write(append([]string{name, "jobs"}, head...))
		for _, g := range list {
			_ = cw.Write(append([]string{csvCell(g.Key), strconv.Itoa(g.Jobs)}, counts(g.reportCounts)...))
		}
	}
	cw.Flush()
}
