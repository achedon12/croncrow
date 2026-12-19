package monitor

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/store"
)

// ForecastInterval is how often the disk forecasts of the hosts whose
// forecast alert is on are checked: the samples they come from are taken
// every five minutes, and a trend over days moves slowly.
const ForecastInterval = 15 * time.Minute

// ForecastRecovery is the share of its threshold a file system's forecast
// must climb back above before a raised forecast alert recovers (1.5: a
// 7-day alert recovers past 10.5 days), so that a forecast hovering around
// the threshold does not alert at every check.
const ForecastRecovery = 1.5

// ForecastMinR2 is how well the line must fit the samples for a forecast
// to raise an alert: a file system full already alerts whatever its fit.
const ForecastMinR2 = 0.5

// forecastSoon reports whether a forecast is under a threshold of days.
func forecastSoon(f store.DiskForecast, days int) bool {
	if f.DaysLeft == nil || *f.DaysLeft >= float64(days) {
		return false
	}
	return f.Status == store.ForecastFull || f.R2 != nil && *f.R2 >= ForecastMinR2
}

// forecastBack reports whether a raised forecast alert recovers: off, no
// date any more, or a date ForecastRecovery times the threshold away.
func forecastBack(f store.DiskForecast, days *int) bool {
	return days == nil || f.DaysLeft == nil || *f.DaysLeft >= float64(*days)*ForecastRecovery
}

// CheckDiskForecasts checks the forecasts of the hosts whose disk forecast
// alert is on, or still raised.
func (m *Monitor) CheckDiskForecasts(ctx context.Context) {
	hosts, err := m.Store.HostsForForecast(ctx)
	if err != nil {
		m.log().Error("disk forecasts", "err", err)
		return
	}
	for _, h := range hosts {
		if ctx.Err() != nil {
			return
		}
		m.checkDiskForecast(ctx, h)
	}
}

// checkDiskForecast raises a disk_space alert, once per file system, when
// a file system of the host will be full in fewer days than its setting
// (with a line that fits the samples well enough), and records its
// recovery when it goes back over ForecastRecovery times the setting, has
// no date any more (a cleanup, usage flat or falling), is no longer
// reported, or the alert was turned off.
func (m *Monitor) checkDiskForecast(ctx context.Context, h *store.Host) {
	raised, err := m.Store.DiskForecastAlerting(ctx, h.ID)
	if err != nil {
		m.log().Error("disk forecasts", "host", h.ID, "err", err)
		return
	}
	forecasts, err := m.Store.HostDiskForecasts(ctx, h.ID, store.ForecastWindow, m.now())
	if err != nil {
		m.log().Error("disk forecasts", "host", h.ID, "err", err)
		return
	}
	seen := map[string]bool{}
	for _, f := range forecasts {
		seen[f.Mount] = true
		alerting := slices.Contains(raised, f.Mount)
		switch {
		case !alerting && h.DiskForecastDays != nil && forecastSoon(f, *h.DiskForecastDays):
			m.forecastAlert(ctx, h, f, false)
		case alerting && forecastBack(f, h.DiskForecastDays):
			m.forecastAlert(ctx, h, f, true)
		}
	}
	for _, mount := range raised {
		if !seen[mount] {
			// No longer reported: no status.
			m.forecastAlert(ctx, h, store.DiskForecast{Mount: mount}, true)
		}
	}
}

// forecastAlert records a file system's forecast alert raised (or
// recovered) and sends it.
func (m *Monitor) forecastAlert(ctx context.Context, h *store.Host, f store.DiskForecast, resolved bool) {
	now := m.now().UTC()
	// Recorded first: an alert is sent once, even if the store fails
	// afterwards.
	if err := m.Store.SetDiskForecastAlerting(ctx, h.ID, f.Mount, !resolved, now); err != nil {
		m.log().Error("disk forecasts", "host", h.ID, "err", err)
		return
	}
	threshold := 0
	if h.DiskForecastDays != nil {
		threshold = *h.DiskForecastDays
	}
	a := &store.Alert{Type: store.AlertDiskSpace, HostID: ptr(h.ID), Hostname: h.Hostname, DiskMount: f.Mount,
		Title: forecastTitle(h, f, resolved), Message: forecastText(h, f)}
	if resolved {
		a.ResolvedAt = &now
	}
	info := &notify.DiskForecastInfo{Mount: f.Mount, UsedPercent: f.UsedPercent, DaysLeft: f.DaysLeft, FullAt: f.FullAt,
		GrowthBytesPerDay: f.GrowthBytesPerDay, ThresholdDays: threshold, Resolved: resolved}
	m.raiseWith(ctx, a, true, fmt.Sprintf("/hosts/%d", h.ID), func(msg *notify.Message) { msg.DiskForecast = info })
}

// inDays writes a number of days left ("in about 4 days").
func inDays(days float64) string {
	switch n := math.Round(days); {
	case days < 1:
		return "in less than a day"
	case n == 1:
		return "in about a day"
	default:
		return fmt.Sprintf("in about %.0f days", n)
	}
}

func forecastTitle(h *store.Host, f store.DiskForecast, resolved bool) string {
	switch {
	case resolved && h.DiskForecastDays == nil:
		return fmt.Sprintf("Disk forecast alert turned off for %s on %s", f.Mount, h.Hostname)
	case resolved:
		return fmt.Sprintf("%s on %s no longer expected full within %d days", f.Mount, h.Hostname, *h.DiskForecastDays)
	case f.Status == store.ForecastFull:
		return fmt.Sprintf("%s is full on %s", f.Mount, h.Hostname)
	default:
		return fmt.Sprintf("%s on %s will be full %s", f.Mount, h.Hostname, inDays(*f.DaysLeft))
	}
}

func forecastText(h *store.Host, f store.DiskForecast) string {
	var text string
	switch {
	case f.Status == "":
		text = fmt.Sprintf("%s is no longer reported.", f.Mount)
	case f.Status == store.ForecastUnknown:
		text = fmt.Sprintf("%s is %.0f%% full; too few samples %s to forecast it.", f.Mount, f.UsedPercent, sinceText(f))
	case f.GrowthBytesPerDay == nil || *f.GrowthBytesPerDay <= 0:
		text = fmt.Sprintf("%s is %.0f%% full and no longer filling up.", f.Mount, f.UsedPercent)
	case f.Status == store.ForecastFull:
		text = fmt.Sprintf("%s is %.0f%% full, and grew by %s a day over the last 7 days.", f.Mount, f.UsedPercent, humanBytes(*f.GrowthBytesPerDay))
	case f.FullAt == nil:
		text = fmt.Sprintf("%s is %.0f%% full and grows by %s a day: full in more than a year.", f.Mount, f.UsedPercent, humanBytes(*f.GrowthBytesPerDay))
	default:
		text = fmt.Sprintf("%s is %.0f%% full and grows by %s a day over the last 7 days (R² %.2f): full %s, around %s.",
			f.Mount, f.UsedPercent, humanBytes(*f.GrowthBytesPerDay), *f.R2, inDays(*f.DaysLeft), f.FullAt.Format("2006-01-02 15:04 MST"))
	}
	if h.DiskForecastDays != nil {
		text += fmt.Sprintf("\nThe host's disk forecast alert is set to %d days.", *h.DiskForecastDays)
	}
	return text
}

// sinceText says over which time a forecast's samples are (since the
// last cleanup, if any).
func sinceText(f store.DiskForecast) string {
	if f.Since == nil {
		return "over the last 7 days"
	}
	return "since " + f.Since.Format("2006-01-02 15:04 MST")
}
