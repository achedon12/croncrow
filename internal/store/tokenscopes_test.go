package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// TestUpgradeFrom040TokenScopes upgrades a 0.4.0 database holding a token:
// it keeps reading, with no other scope and no owner, and the audit log
// gains the token column (migrations 026 and 027).
func TestUpgradeFrom040TokenScopes(t *testing.T) {
	dir := openV040(t)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO api_tokens (id, name, prefix, token_hash, created_at) VALUES (3, 'grafana', 'ccro_abcd', 'th', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO audit_log (at, user_id, actor, action) VALUES (0, 1, 'admin@example.com', 'channel.create')`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tok, err := s.APITokenByHash(ctx, "th", time.Now())
	if err != nil || tok.Name != "grafana" || len(tok.Scopes) != 1 || !tok.Has(ScopeRead) || tok.Has(ScopeIncidentsAck) || tok.UserID != nil || tok.OwnerAdmin {
		t.Fatalf("token = %+v %v", tok, err)
	}
	entries, _, err := s.Audit(ctx, AuditFilter{})
	if err != nil || len(entries) != 1 || entries[0].APIToken != "" {
		t.Fatalf("audit = %+v %v", entries, err)
	}
	if err := s.AddAudit(ctx, &AuditEntry{Action: "incident.acknowledge", Actor: "admin@example.com", APIToken: "grafana"}); err != nil {
		t.Fatal(err)
	}
	if entries, _, err = s.Audit(ctx, AuditFilter{Q: "grafana"}); err != nil || len(entries) != 1 || entries[0].APIToken != "grafana" {
		t.Fatalf("audit = %+v %v", entries, err)
	}
}

func TestAPITokenScopesAndOwner(t *testing.T) {
	s := newStore(t)
	admin, err := s.CreateFirstUser(ctx, "admin@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAPIToken(ctx, "ci", "ccro_1234", "h1", []string{ScopeIncidentsAck, ScopeRead}, admin.ID, nil); err != nil {
		t.Fatal(err)
	}
	tok, err := s.APITokenByHash(ctx, "h1", time.Now())
	if err != nil || len(tok.Scopes) != 2 || !tok.Has(ScopeIncidentsAck) || !tok.OwnerAdmin || tok.Owner != "admin@example.com" {
		t.Fatalf("token = %+v %v", tok, err)
	}
	// Once the owner is gone, the token has no admin behind it.
	if _, err := s.DB.Exec(`DELETE FROM users WHERE id = ?`, admin.ID); err != nil {
		t.Fatal(err)
	}
	list, err := s.APITokens(ctx)
	if err != nil || len(list) != 1 || list[0].UserID != nil || list[0].OwnerAdmin {
		t.Fatalf("tokens = %+v %v", list, err)
	}
}

// TestApplyConfigIsAtomic: a failure inside ApplyConfig leaves nothing
// behind.
func TestApplyConfigIsAtomic(t *testing.T) {
	s := newStore(t)
	boom := errors.New("boom")
	err := s.ApplyConfig(ctx, func(tx *ConfigTx) error {
		if err := tx.SaveChannel(ctx, &Channel{Name: "ops", Type: "slack", Config: map[string]string{"url": "https://hooks.slack.com/x"}, Events: []string{"failure"}, Enabled: true}); err != nil {
			return err
		}
		if err := tx.SetSetting(ctx, "retention_days", "12"); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if chs, _ := s.Channels(ctx); len(chs) != 0 {
		t.Fatalf("channels = %+v", chs)
	}
	if v := s.Setting(ctx, "retention_days", ""); v != "" {
		t.Fatalf("setting = %q", v)
	}
	var id int64
	err = s.ApplyConfig(ctx, func(tx *ConfigTx) error {
		c := &Channel{Name: "ops", Type: "slack", Config: map[string]string{}, Events: []string{}, Enabled: true}
		if err := tx.SaveChannel(ctx, c); err != nil {
			return err
		}
		id = c.ID
		return tx.SetSetting(ctx, "retention_days", "12")
	})
	if err != nil || s.Setting(ctx, "retention_days", "") != "12" {
		t.Fatalf("apply: %v", err)
	}
	if err := s.ApplyConfig(ctx, func(tx *ConfigTx) error { return tx.Delete(ctx, "users", 1) }); err == nil {
		t.Fatal("deleted outside the configuration tables")
	}
	if err := s.ApplyConfig(ctx, func(tx *ConfigTx) error { return tx.Delete(ctx, "channels", id) }); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyConfig(ctx, func(tx *ConfigTx) error { return tx.Delete(ctx, "channels", id) }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}
