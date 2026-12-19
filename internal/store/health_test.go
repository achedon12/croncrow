package store

import (
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

func diskReport(mount string, usedPercent int64, load float64) *protocol.HostHealth {
	total, avail := int64(8<<30), int64(2<<30)
	return &protocol.HostHealth{
		Disks:            []protocol.DiskUsage{{Mount: mount, TotalBytes: 100, UsedBytes: usedPercent, AvailableBytes: 100 - usedPercent}},
		MemoryTotalBytes: &total, MemoryAvailableBytes: &avail, Load1: &load, Load5: &load, Load15: &load,
	}
}

func TestHostHealthSamples(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	// One report a minute for an hour: a sample every five minutes.
	for i := 0; i < 60; i++ {
		if err := s.RecordHostHealth(ctx, h.ID, diskReport("/", int64(i), float64(i)), t0.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.HostHealthSamples(ctx, h.ID, t0, 0)
	if err != nil || len(all) != 12 {
		t.Fatalf("samples = %d %v", len(all), err)
	}
	if all[0].Disks["/"] != 0 || all[1].Disks["/"] != 5 || *all[0].Memory != 75 || all[0].Swap != nil || *all[1].Load5 != 5 {
		t.Fatalf("samples = %+v %+v", all[0], all[1])
	}
	// The latest values follow every report.
	latest, at, err := s.LatestHostHealth(ctx, h.ID)
	if err != nil || latest.Disks[0].UsedBytes != 59 || !at.Equal(t0.Add(59*time.Minute)) {
		t.Fatalf("latest = %+v %v %v", latest, at, err)
	}
	// Averaged over 30 minutes: two buckets.
	buckets, err := s.HostHealthSamples(ctx, h.ID, t0, 30*time.Minute)
	if err != nil || len(buckets) != 2 || buckets[0].Disks["/"] != 12.5 || !buckets[1].At.Equal(t0.Add(30*time.Minute)) || *buckets[1].Load1 != 42.5 {
		t.Fatalf("buckets = %+v %v", buckets, err)
	}
	// Retention.
	if n, err := s.PruneHostHealth(ctx, t0.Add(31*time.Minute)); err != nil || n != 7 {
		t.Fatalf("pruned %d %v", n, err)
	}
	// Deleting the host deletes its samples.
	if err := s.DeleteHost(ctx, h.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM host_health_samples`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("samples left: %d %v", n, err)
	}
}

func TestHostDiskAlertSetting(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	p := 90
	if err := s.SetHostDiskAlert(ctx, h.ID, &p); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHostDiskAlerting(ctx, h.ID, true); err != nil {
		t.Fatal(err)
	}
	// The same threshold again keeps the raised alert; another one
	// forgets it.
	if err := s.SetHostDiskAlert(ctx, h.ID, &p); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.HostByID(ctx, h.ID); !got.DiskAlerting || *got.DiskAlertPercent != 90 {
		t.Fatalf("host = %+v", got)
	}
	if err := s.SetHostDiskAlert(ctx, h.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.HostByID(ctx, h.ID); got.DiskAlerting || got.DiskAlertPercent != nil {
		t.Fatalf("host = %+v", got)
	}
}
