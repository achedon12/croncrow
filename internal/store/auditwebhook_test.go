package store

import (
	"errors"
	"testing"
	"time"
)

// TestEachAuditPages checks an export reads past a page, oldest first,
// stops at its limit, and stops when its reader fails.
func TestEachAuditPages(t *testing.T) {
	s := newStore(t)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2*auditPage+10; i++ {
		action := "job.update"
		if i%2 == 1 {
			action = "user.update"
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO audit_log (at, actor, action, target_type, target, details, ip) VALUES (?, 'a', ?, '', '', '', '')`,
			1000+i, action); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	read := func(e *AuditEntry) error { ids = append(ids, e.ID); return nil }
	if err := s.EachAudit(ctx, AuditFilter{}, 2*auditPage+5, read); err != nil || len(ids) != 2*auditPage+5 {
		t.Fatalf("read %d %v", len(ids), err)
	}
	for i := 1; i < len(ids); i++ {
		if ids[i] <= ids[i-1] {
			t.Fatalf("out of order at %d", i)
		}
	}
	ids = nil
	f := AuditFilter{Action: "user.", From: time.Unix(1000, 0), To: time.Unix(1000+2*auditPage, 0)}
	if err := s.EachAudit(ctx, f, 1<<20, read); err != nil || len(ids) != auditPage {
		t.Fatalf("filtered %d %v", len(ids), err)
	}
	if n, err := s.CountAudit(ctx, f); err != nil || n != auditPage {
		t.Fatalf("count %d %v", n, err)
	}
	stop := errors.New("stop")
	n := 0
	err = s.EachAudit(ctx, AuditFilter{}, 1<<20, func(*AuditEntry) error {
		if n++; n == 3 {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) || n != 3 {
		t.Fatalf("stop: %d %v", n, err)
	}
}
