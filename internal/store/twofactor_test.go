package store

import (
	"testing"
	"time"
)

func TestUpgradeFrom040TwoFactor(t *testing.T) {
	s, err := Open(openV040(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sess, err := s.SessionByHash(ctx, "sh")
	if err != nil || sess.UserID != 1 || sess.Method != "" {
		t.Fatalf("0.4 session = %+v %v", sess, err)
	}
	tf, err := s.TwoFactorOf(ctx, 1)
	if err != nil || tf.Enabled() || tf.RecoveryCodesLeft != 0 {
		t.Fatalf("two-factor = %+v %v", tf, err)
	}

	if err := s.SetTOTPPending(ctx, 1, "SECRET"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.ConfirmTOTP(ctx, 1, "OTHER", 10); err != nil || ok {
		t.Fatalf("confirm with another secret: %v %v", ok, err)
	}
	if ok, err := s.ConfirmTOTP(ctx, 1, "SECRET", 10); err != nil || !ok {
		t.Fatalf("confirm: %v %v", ok, err)
	}
	for step, want := range map[int64]bool{10: false, 9: false, 11: true} {
		if ok, _ := s.UseTOTPStep(ctx, 1, step); ok != want {
			t.Fatalf("step %d: %v", step, ok)
		}
	}
	if err := s.ReplaceRecoveryCodes(ctx, 1, []string{"h1", "h2"}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.UseRecoveryCode(ctx, 1, "h1"); !ok {
		t.Fatal("code refused")
	}
	if ok, _ := s.UseRecoveryCode(ctx, 1, "h1"); ok {
		t.Fatal("code used twice")
	}
	if ok, _ := s.UseRecoveryCode(ctx, 2, "h2"); ok {
		t.Fatal("another account's code accepted")
	}
	p := &Passkey{UserID: 1, CredentialID: []byte{1, 2}, PublicKey: []byte{3}, Name: "key"}
	if err := s.AddPasskey(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := s.AddPasskey(ctx, &Passkey{UserID: 2, CredentialID: []byte{1, 2}, PublicKey: []byte{3}, Name: "dup"}); err != ErrPasskeyExists {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := s.DeletePasskey(ctx, 2, p.ID); err != ErrNotFound {
		t.Fatalf("another account deleted the passkey: %v", err)
	}
	tf, _ = s.TwoFactorOf(ctx, 1)
	if !tf.TOTP || tf.Passkeys != 1 || tf.RecoveryCodesLeft != 1 {
		t.Fatalf("two-factor = %+v", tf)
	}
	if users, _ := s.TwoFactorUsers(ctx); !users[1] || users[2] {
		t.Fatalf("users = %v", users)
	}
	if err := s.ResetTwoFactor(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if tf, _ = s.TwoFactorOf(ctx, 1); tf.Enabled() || tf.RecoveryCodesLeft != 0 {
		t.Fatalf("after reset = %+v", tf)
	}
}

func TestUpgradeFrom040NotifyPrefs(t *testing.T) {
	s, err := Open(openV040(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p, err := s.NotifyPrefsOf(ctx, 2)
	if err != nil || p.Set || len(p.Severities) != 3 || !p.QuietCritical {
		t.Fatalf("defaults = %+v %v", p, err)
	}
	if err := s.SetNotifyPrefs(ctx, NotifyPrefs{UserID: 2, Email: true, Tags: []string{"db"}, Severities: []string{SeverityCritical}}); err != nil {
		t.Fatal(err)
	}
	all, err := s.AllNotifyPrefs(ctx)
	if err != nil || len(all) != 1 || all[0].Address != "viewer@example.com" || !all[0].Email || all[0].Tags[0] != "db" {
		t.Fatalf("all = %+v %v", all, err)
	}
	if all[0].SendsEmail() {
		t.Fatal("unconfirmed address used")
	}
	now := time.Now()
	if err := s.CreateEmailVerification(ctx, "h1", 2, "Viewer@example.com", now); err != nil {
		t.Fatal(err)
	}
	if id, _, err := s.ConfirmEmailVerification(ctx, "h1", now); err != nil || id != 2 {
		t.Fatalf("confirm: %d %v", id, err)
	}
	if all, _ = s.AllNotifyPrefs(ctx); !all[0].SendsEmail() {
		t.Fatalf("confirmed address not used: %+v", all[0])
	}
	if err := s.DeleteUser(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if all, _ = s.AllNotifyPrefs(ctx); len(all) != 0 {
		t.Fatal("preferences outlived their account")
	}
}
