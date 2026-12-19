package monitor

import (
	"testing"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

func disks(percents ...int64) *protocol.HostHealth {
	h := &protocol.HostHealth{}
	for i, p := range percents {
		h.Disks = append(h.Disks, protocol.DiskUsage{Mount: []string{"/", "/var", "/srv"}[i], TotalBytes: 100 << 30, UsedBytes: p << 30, AvailableBytes: (100 - p) << 30})
	}
	return h
}

func TestDiskSpaceAlerts(t *testing.T) {
	e := setup(t)
	check := func(h *protocol.HostHealth) {
		t.Helper()
		host, err := e.s.HostByID(ctx, e.host.ID)
		if err != nil {
			t.Fatal(err)
		}
		e.m.CheckDiskSpace(ctx, host, h)
	}
	// No threshold: nothing.
	check(disks(99))
	if len(e.hook.kinds()) != 0 {
		t.Fatalf("alerted without a threshold: %v", e.hook.kinds())
	}
	p := 90
	if err := e.s.SetHostDiskAlert(ctx, e.host.ID, &p); err != nil {
		t.Fatal(err)
	}
	check(disks(50, 89))
	check(disks(50, 90)) // crosses: one alert
	check(disks(95, 96)) // still over: nothing more
	check(disks(50, 86)) // under the threshold, not under it minus the hysteresis
	check(&protocol.HostHealth{})
	if k := e.hook.kinds(); len(k) != 1 || k[0] != store.AlertDiskSpace {
		t.Fatalf("notified %v", k)
	}
	if m := e.hook.msgs[0]; m.Title != "Disk space low on db-1: /var at 90%" || m.URL != "https://cron.example.com/hosts/"+itoa(e.host.ID) {
		t.Fatalf("message = %+v", m)
	}
	check(disks(50, 84)) // recovered
	check(disks(50, 91)) // and alerts again
	k := e.hook.kinds()
	if len(k) != 3 || e.hook.msgs[1].Title != "Disk space back to normal on db-1" {
		t.Fatalf("notified %v", e.hook.msgs)
	}
	alerts, _, err := e.s.Alerts(ctx, 10, 0)
	if err != nil || len(alerts) != 3 {
		t.Fatalf("alerts = %+v %v", alerts, err)
	}
	// Newest first: the second alert is open, the first resolved.
	if alerts[0].ResolvedAt != nil || alerts[1].ResolvedAt == nil || alerts[2].ResolvedAt == nil {
		t.Fatalf("alerts = %+v", alerts)
	}
	if recoverBelow(4) != 2 || recoverBelow(90) != 85 {
		t.Fatalf("recoverBelow = %v %v", recoverBelow(4), recoverBelow(90))
	}
	if humanBytes(1536) != "1.5 KiB" || humanBytes(10) != "10 B" || humanBytes(5<<30) != "5.0 GiB" {
		t.Fatalf("humanBytes = %s %s %s", humanBytes(1536), humanBytes(10), humanBytes(5<<30))
	}
}

func TestDiskSpaceAlertsAreSilenced(t *testing.T) {
	e := setup(t)
	p := 80
	if err := e.s.SetHostDiskAlert(ctx, e.host.ID, &p); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `INSERT INTO silences (host_id, starts_at, ends_at, reason, created_at) VALUES (?, 0, 9999999999, 'maintenance', 0)`, e.host.ID)
	host, _ := e.s.HostByID(ctx, e.host.ID)
	e.m.CheckDiskSpace(ctx, host, disks(85))
	if len(e.hook.kinds()) != 0 {
		t.Fatalf("notified during a silence: %v", e.hook.kinds())
	}
}
