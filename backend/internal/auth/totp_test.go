package auth

import (
	"testing"
	"time"
)

func TestTOTPRFC6238Vector(t *testing.T) {
	// RFC 6238 test vector (SHA-1, secret "12345678901234567890"), 8 digits 94287082 → 6 digits 287082
	secret := b32.EncodeToString([]byte("12345678901234567890"))
	if got := TOTPCode(secret, time.Unix(59, 0)); got != "287082" {
		t.Fatalf("got %s", got)
	}
}

func TestTOTPWindow(t *testing.T) {
	s := NewTOTPSecret()
	now := time.Now()
	if _, ok := VerifyTOTP(s, TOTPCode(s, now.Add(-30*time.Second)), now); !ok {
		t.Fatal("previous window should be accepted")
	}
	if _, ok := VerifyTOTP(s, TOTPCode(s, now.Add(-5*time.Minute)), now); ok {
		t.Fatal("old code accepted")
	}
	if _, ok := VerifyTOTP(s, "12345", now); ok {
		t.Fatal("short code accepted")
	}
}
