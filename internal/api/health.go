package api

import (
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// Host health (0.8.0): what agents 0.8 report of their host at each
// heartbeat, its charts and the disk alert.

// maxHealthBytes bounds a figure of a health report (an exbibyte).
const maxHealthBytes = 1 << 60

// readHealth decodes the health field of a heartbeat. A report that does
// not decode is dropped: the heartbeat goes through without it.
func readHealth(raw json.RawMessage) *protocol.HostHealth {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var h protocol.HostHealth
	if json.Unmarshal(raw, &h) != nil {
		return nil
	}
	return cleanHealth(&h)
}

// cleanHealth keeps the sound parts of a report: at most
// protocol.MaxHealthDisks file systems with a mount point, sizes between
// zero and an exbibyte that add up, memory figures that do too, finite
// load averages. Nil when nothing is left.
func cleanHealth(h *protocol.HostHealth) *protocol.HostHealth {
	out := &protocol.HostHealth{}
	seen := map[string]bool{}
	for _, d := range h.Disks {
		if len(out.Disks) == protocol.MaxHealthDisks {
			break
		}
		d.Mount, d.FSType = cleanText(d.Mount, protocol.MaxMountPath), cleanText(d.FSType, 32)
		if d.Mount == "" || seen[d.Mount] || !sizeOK(d.TotalBytes) || !sizeOK(d.UsedBytes) || !sizeOK(d.AvailableBytes) ||
			d.TotalBytes == 0 || d.UsedBytes > d.TotalBytes || d.AvailableBytes > d.TotalBytes {
			continue
		}
		seen[d.Mount] = true
		out.Disks = append(out.Disks, d)
	}
	if pairOK(h.MemoryTotalBytes, h.MemoryAvailableBytes) {
		out.MemoryTotalBytes, out.MemoryAvailableBytes = h.MemoryTotalBytes, h.MemoryAvailableBytes
	} else if h.MemoryTotalBytes != nil && sizeOK(*h.MemoryTotalBytes) && *h.MemoryTotalBytes > 0 {
		out.MemoryTotalBytes = h.MemoryTotalBytes
	}
	if pairOK(h.SwapTotalBytes, h.SwapFreeBytes) {
		out.SwapTotalBytes, out.SwapFreeBytes = h.SwapTotalBytes, h.SwapFreeBytes
	}
	if loadOK(h.Load1) && loadOK(h.Load5) && loadOK(h.Load15) {
		out.Load1, out.Load5, out.Load15 = h.Load1, h.Load5, h.Load15
	}
	if h.CPUs > 0 && h.CPUs <= 1<<16 {
		out.CPUs = h.CPUs
	}
	if len(out.Disks) == 0 && out.MemoryTotalBytes == nil && out.SwapTotalBytes == nil && out.Load1 == nil {
		return nil
	}
	return out
}

func sizeOK(n int64) bool { return n >= 0 && n <= maxHealthBytes }

// pairOK checks a total and the part of it that is free or available.
func pairOK(total, part *int64) bool {
	return total != nil && part != nil && sizeOK(*total) && sizeOK(*part) && *part <= *total
}

func loadOK(v *float64) bool {
	return v != nil && !math.IsNaN(*v) && *v >= 0 && *v <= 1e6
}

// recordHealth stores a host's health report and checks its disks. A
// failure is logged: the heartbeat goes on.
func (s *Server) recordHealth(r *http.Request, hostID int64, h *protocol.HostHealth) {
	if h == nil {
		return
	}
	if err := s.Store.RecordHostHealth(r.Context(), hostID, h, time.Now()); err != nil {
		s.Log.Error("host health not recorded", "host", hostID, "err", err)
		return
	}
	host, err := s.Store.HostByID(r.Context(), hostID)
	if err != nil {
		return
	}
	s.Monitor.CheckDiskSpace(r.Context(), host, h)
}

// diskDTO is a file system of a health report, with its used percentage.
type diskDTO struct {
	protocol.DiskUsage
	UsedPercent float64 `json:"used_percent"`
}

// healthDTO is a host's latest health report.
type healthDTO struct {
	At                   time.Time `json:"at"`
	Disks                []diskDTO `json:"disks"`
	MemoryTotalBytes     *int64    `json:"memory_total_bytes"`
	MemoryAvailableBytes *int64    `json:"memory_available_bytes"`
	MemoryPercent        *float64  `json:"memory_percent"`
	SwapTotalBytes       *int64    `json:"swap_total_bytes"`
	SwapFreeBytes        *int64    `json:"swap_free_bytes"`
	SwapPercent          *float64  `json:"swap_percent"`
	Load1                *float64  `json:"load1"`
	Load5                *float64  `json:"load5"`
	Load15               *float64  `json:"load15"`
	CPUs                 int       `json:"cpus"`
}

func toHealth(h *protocol.HostHealth, at time.Time) *healthDTO {
	d := &healthDTO{At: at, Disks: make([]diskDTO, 0, len(h.Disks)),
		MemoryTotalBytes: h.MemoryTotalBytes, MemoryAvailableBytes: h.MemoryAvailableBytes, MemoryPercent: store.MemoryPercent(h),
		SwapTotalBytes: h.SwapTotalBytes, SwapFreeBytes: h.SwapFreeBytes, SwapPercent: store.SwapPercent(h),
		Load1: h.Load1, Load5: h.Load5, Load15: h.Load15, CPUs: h.CPUs}
	for _, disk := range h.Disks {
		d.Disks = append(d.Disks, diskDTO{DiskUsage: disk, UsedPercent: math.Round(disk.UsedPercent()*10) / 10})
	}
	return d
}

// healthRanges are the ranges of the health charts, and the buckets their
// samples are averaged over (0: every sample, one every five minutes).
var healthRanges = map[string]struct {
	span, bucket time.Duration
}{
	"24h": {24 * time.Hour, 0},
	"7d":  {7 * 24 * time.Hour, 30 * time.Minute},
	"30d": {30 * 24 * time.Hour, 2 * time.Hour},
}

// forecastWindows are the windows a disk forecast can be read over.
var forecastWindows = map[string]time.Duration{
	"24h": 24 * time.Hour,
	"7d":  store.ForecastWindow,
	"30d": 30 * 24 * time.Hour,
}

// forecastDTO is a file system's forecast, and whether its forecast alert
// is raised.
type forecastDTO struct {
	store.DiskForecast
	Alerting bool `json:"alerting"`
}

type hostHealthDTO struct {
	Range            string               `json:"range"`
	Latest           *healthDTO           `json:"latest"`
	Samples          []store.HealthSample `json:"samples"`
	DiskAlertPercent *int                 `json:"disk_alert_percent"`
	DiskAlerting     bool                 `json:"disk_alerting"`
	// Forecasts: when each file system of the latest report will be
	// full, over ForecastWindow (the alert's) or forecast_window.
	ForecastWindow   string        `json:"forecast_window"`
	Forecasts        []forecastDTO `json:"forecasts"`
	DiskForecastDays *int          `json:"disk_forecast_days"`
}

// hostHealth answers GET /api/hosts/{id}/health?range=24h|7d|30d&forecast_window=24h|7d|30d.
func (s *Server) hostHealth(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r, store.TeamViewer)
	if !ok {
		return
	}
	name := r.URL.Query().Get("range")
	if name == "" {
		name = "24h"
	}
	rg, known := healthRanges[name]
	if !known {
		writeError(w, http.StatusBadRequest, "range must be 24h, 7d or 30d")
		return
	}
	fw := r.URL.Query().Get("forecast_window")
	if fw == "" {
		fw = "7d"
	}
	window, known := forecastWindows[fw]
	if !known {
		writeError(w, http.StatusBadRequest, "forecast_window must be 24h, 7d or 30d")
		return
	}
	out := hostHealthDTO{Range: name, DiskAlertPercent: h.DiskAlertPercent, DiskAlerting: h.DiskAlerting,
		ForecastWindow: fw, Forecasts: []forecastDTO{}, DiskForecastDays: h.DiskForecastDays}
	latest, at, err := s.Store.LatestHostHealth(r.Context(), h.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if latest != nil {
		out.Latest = toHealth(latest, *at)
	}
	out.Samples, err = s.Store.HostHealthSamples(r.Context(), h.ID, time.Now().Add(-rg.span), rg.bucket)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	forecasts, err := s.Store.HostDiskForecasts(r.Context(), h.ID, window, time.Now())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	raised, err := s.Store.DiskForecastAlerting(r.Context(), h.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for _, f := range forecasts {
		out.Forecasts = append(out.Forecasts, forecastDTO{DiskForecast: f, Alerting: slices.Contains(raised, f.Mount)})
	}
	writeJSON(w, http.StatusOK, out)
}

// readForecastDays reads the disk_forecast_days of a host change: null
// clears it, else a whole number of days from 1 to 90.
func readForecastDays(raw json.RawMessage) (*int, bool) {
	if string(raw) == "null" {
		return nil, true
	}
	var d int
	if json.Unmarshal(raw, &d) != nil || d < 1 || d > 90 {
		return nil, false
	}
	return &d, true
}

// readDiskAlert reads the disk_alert_percent of a host change: null clears
// it, else a whole percentage from 1 to 99.
func readDiskAlert(raw json.RawMessage) (*int, bool) {
	if string(raw) == "null" {
		return nil, true
	}
	var p int
	if json.Unmarshal(raw, &p) != nil || p < 1 || p > 99 {
		return nil, false
	}
	return &p, true
}
