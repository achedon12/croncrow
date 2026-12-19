package api

import (
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// Trend charts: a job's run durations and output sizes over time, with
// the unusual runs marked, and a host's failures by weekday and hour.

// trendWindow is the number of earlier runs a run is compared with, and
// trendMinBaseline the fewest needed to call anything unusual.
const (
	trendWindow      = 30
	trendMinBaseline = 8
)

// Anomaly directions.
const (
	anomalyHigh = "high"
	anomalyLow  = "low"
)

type trendPointDTO struct {
	store.TrendPoint
	// DurationAnomaly and OutputAnomaly are "high", "low" or "": how the
	// value compares with the job's previous runs.
	DurationAnomaly string `json:"duration_anomaly"`
	OutputAnomaly   string `json:"output_anomaly"`
}

type trendDTO struct {
	Days   int             `json:"days"`
	Points []trendPointDTO `json:"points"`
	// Medians over the whole range (null without values).
	DurationMedianMs  *int64 `json:"duration_median_ms"`
	OutputMedianBytes *int64 `json:"output_median_bytes"`
	// Anomalies: the number of runs with either mark.
	Anomalies int `json:"anomalies"`
}

func median(v []float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// anomaly compares v with the values before it, by median and median
// absolute deviation, which a few odd runs in the baseline do not move.
// floor is the smallest difference worth showing (a 2 s job taking 3 s
// is not news).
func anomaly(baseline []float64, v, floor float64) string {
	if len(baseline) < trendMinBaseline {
		return ""
	}
	m := median(baseline)
	dev := make([]float64, len(baseline))
	for i, b := range baseline {
		dev[i] = math.Abs(b - m)
	}
	spread := math.Max(1.4826*median(dev), m*0.05)
	switch {
	case v > m+4*spread && v > m*1.5 && v-m >= floor:
		return anomalyHigh
	case v < m-4*spread && v < m/2 && m-v >= floor:
		return anomalyLow
	}
	return ""
}

// markTrend flags each point against the trendWindow values before it.
func markTrend(points []store.TrendPoint) trendDTO {
	out := trendDTO{Points: make([]trendPointDTO, len(points))}
	var durs, sizes []float64
	for i, p := range points {
		d := trendPointDTO{TrendPoint: p}
		if p.DurationMs != nil {
			v := float64(*p.DurationMs)
			d.DurationAnomaly = anomaly(lastN(durs, trendWindow), v, 1000)
			// A run compared when it ended keeps what was found then, as
			// its run list shows it.
			if p.Scored {
				d.DurationAnomaly = map[string]string{store.AnomalyLong: anomalyHigh, store.AnomalyShort: anomalyLow}[p.Anomaly]
			}
			durs = append(durs, v)
		}
		// Missed runs have no output to speak of.
		if p.Status != store.StatusMissed {
			v := float64(p.OutputBytes)
			d.OutputAnomaly = anomaly(lastN(sizes, trendWindow), v, 512)
			sizes = append(sizes, v)
		}
		if d.DurationAnomaly != "" || d.OutputAnomaly != "" {
			out.Anomalies++
		}
		out.Points[i] = d
	}
	if len(durs) > 0 {
		m := int64(median(durs))
		out.DurationMedianMs = &m
	}
	if len(sizes) > 0 {
		m := int64(median(sizes))
		out.OutputMedianBytes = &m
	}
	return out
}

func lastN(v []float64, n int) []float64 {
	if len(v) > n {
		return v[len(v)-n:]
	}
	return v
}

// trendDays reads ?days=: 7, 30 (default) or 90.
func trendDays(w http.ResponseWriter, r *http.Request) (int, bool) {
	switch v := r.URL.Query().Get("days"); v {
	case "":
		return 30, true
	case "7", "30", "90":
		n, _ := strconv.Atoi(v)
		return n, true
	}
	writeError(w, http.StatusBadRequest, "days must be 7, 30 or 90")
	return 0, false
}

func (s *Server) jobTrends(w http.ResponseWriter, r *http.Request) {
	days, ok := trendDays(w, r)
	if !ok {
		return
	}
	j := s.loadJob(w, r, store.TeamViewer)
	if j == nil {
		return
	}
	points, err := s.Store.JobTrend(r.Context(), j.ID, time.Now().AddDate(0, 0, -days))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := markTrend(points)
	out.Days = days
	writeJSON(w, http.StatusOK, out)
}

type heatmapDTO struct {
	Days     int    `json:"days"`
	Timezone string `json:"timezone"`
	// Runs and Failed are indexed [weekday][hour], weekday 0 being
	// Monday; Failed counts failed and missed runs.
	Runs   [7][24]int `json:"runs"`
	Failed [7][24]int `json:"failed"`
}

func (s *Server) hostHeatmap(w http.ResponseWriter, r *http.Request) {
	days, ok := trendDays(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	loc := s.Monitor.Settings(r.Context()).DigestZone()
	if tz := strings.TrimSpace(r.URL.Query().Get("tz")); tz != "" {
		l, err := time.LoadLocation(tz)
		if err != nil || len(tz) > 64 || tz == "Local" {
			writeError(w, http.StatusBadRequest, "tz must be an IANA time zone, like Europe/Paris")
			return
		}
		loc = l
	}
	if _, ok := s.hostFor(w, r, store.TeamViewer); !ok {
		return
	}
	sc, ok := s.scopeOf(w, r)
	if !ok {
		return
	}
	buckets, err := s.Store.HostRunBuckets(r.Context(), id, time.Now().AddDate(0, 0, -days), sc)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := heatmapDTO{Days: days, Timezone: loc.String()}
	for _, b := range buckets {
		t := time.Unix(b.Start, 0).In(loc)
		day := (int(t.Weekday()) + 6) % 7
		out.Runs[day][t.Hour()] += b.Runs
		out.Failed[day][t.Hour()] += b.Failed
	}
	writeJSON(w, http.StatusOK, out)
}
