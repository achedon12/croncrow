package monitor

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// DiskHysteresis is how far below its threshold every file system of a
// host must go before a raised disk alert recovers (at most half the
// threshold), so that a disk hovering around it does not alert at every
// report.
const DiskHysteresis = 5

// recoverBelow is the used percentage under which a raised disk alert
// recovers.
func recoverBelow(threshold int) float64 {
	return float64(threshold - min(DiskHysteresis, threshold/2))
}

// CheckDiskSpace compares a host's latest health report with its disk
// alert threshold: a file system fuller than it raises a disk_space alert,
// once, and the alert recovers when every file system went back below the
// threshold minus DiskHysteresis. Disk alerts open no incident. A report
// without disks changes nothing.
func (m *Monitor) CheckDiskSpace(ctx context.Context, h *store.Host, health *protocol.HostHealth) {
	if h.DiskAlertPercent == nil || health == nil || len(health.Disks) == 0 {
		return
	}
	threshold := *h.DiskAlertPercent
	var over []protocol.DiskUsage
	recovered := true
	for _, d := range health.Disks {
		p := d.UsedPercent()
		if p >= float64(threshold) {
			over = append(over, d)
		}
		if p >= recoverBelow(threshold) {
			recovered = false
		}
	}
	link := fmt.Sprintf("/hosts/%d", h.ID)
	switch {
	case !h.DiskAlerting && len(over) > 0:
		if err := m.Store.SetHostDiskAlerting(ctx, h.ID, true); err != nil {
			m.log().Error("disk alert", "err", err)
			return
		}
		sort.Slice(over, func(i, j int) bool { return over[i].UsedPercent() > over[j].UsedPercent() })
		lines := make([]string, 0, len(over))
		for _, d := range over {
			lines = append(lines, fmt.Sprintf("%s is %.0f%% full: %s available of %s.", d.Mount, d.UsedPercent(), humanBytes(d.AvailableBytes), humanBytes(d.TotalBytes)))
		}
		title := fmt.Sprintf("Disk space low on %s: %s at %.0f%%", h.Hostname, over[0].Mount, over[0].UsedPercent())
		m.raise(ctx, &store.Alert{
			Type: store.AlertDiskSpace, HostID: ptr(h.ID), Hostname: h.Hostname, Title: title,
			Message: strings.Join(lines, "\n") + fmt.Sprintf("\nThe host's disk alert threshold is %d%%.", threshold),
		}, true, link)
	case h.DiskAlerting && recovered:
		if err := m.Store.SetHostDiskAlerting(ctx, h.ID, false); err != nil {
			m.log().Error("disk alert", "err", err)
			return
		}
		if err := m.Store.ResolveDiskAlerts(ctx, h.ID); err != nil {
			m.log().Error("disk alert", "err", err)
		}
		now := m.now().UTC()
		m.raise(ctx, &store.Alert{
			Type: store.AlertDiskSpace, HostID: ptr(h.ID), Hostname: h.Hostname, ResolvedAt: &now,
			Title:   fmt.Sprintf("Disk space back to normal on %s", h.Hostname),
			Message: fmt.Sprintf("Every file system of %s is below %.0f%% again.", h.Hostname, recoverBelow(threshold)),
		}, true, link)
	}
}

// humanBytes writes a size in bytes with a binary unit ("4.2 GiB").
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 5; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
