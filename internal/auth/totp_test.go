package auth

import (
	"strings"
	"testing"
	"time"
)

// The RFC 6238 test vector for SHA-1 (secret "12345678901234567890").
func TestTOTPVector(t *testing.T) {
	secret := b32.EncodeToString([]byte("12345678901234567890"))
	for at, want := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 2000000000: "279037"} {
		if got := TOTPCode(secret, time.Unix(at, 0)); got != want {
			t.Errorf("TOTPCode(%d) = %s, want %s", at, got, want)
		}
	}
}

func TestVerifyTOTP(t *testing.T) {
	secret := NewTOTPSecret()
	now := time.Unix(1_800_000_000, 0)
	code := TOTPCode(secret, now)
	if step, ok := VerifyTOTP(secret, code, now); !ok || step != now.Unix()/30 {
		t.Fatalf("current code refused: %d %v", step, ok)
	}
	if _, ok := VerifyTOTP(secret, TOTPCode(secret, now.Add(-30*time.Second)), now); !ok {
		t.Fatal("the previous step must be accepted")
	}
	if _, ok := VerifyTOTP(secret, TOTPCode(secret, now.Add(-90*time.Second)), now); ok {
		t.Fatal("a code three steps old must be refused")
	}
	if _, ok := VerifyTOTP(secret, code[:3]+" "+code[3:], now); !ok {
		t.Fatal("spaces must be ignored")
	}
	for _, bad := range []string{"", "12345", "1234567", "abcdef"} {
		if _, ok := VerifyTOTP(secret, bad, now); ok {
			t.Fatalf("%q accepted", bad)
		}
	}
	if u := TOTPURL("Croncrow", "a@b.c", secret); !strings.HasPrefix(u, "otpauth://totp/Croncrow:a@b.c?") || !strings.Contains(u, "secret="+secret) {
		t.Fatalf("url = %s", u)
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes := NewRecoveryCodes()
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 11 || c[5] != '-' || seen[c] {
			t.Fatalf("bad code %q", c)
		}
		seen[c] = true
	}
	if HashRecoveryCode(codes[0]) != HashRecoveryCode(" "+strings.ToUpper(strings.ReplaceAll(codes[0], "-", ""))) {
		t.Fatal("normalisation")
	}
}
