package totp

import (
	"testing"
	"time"
)

// RFC 6238 appendix B test vectors (SHA-1, secret "12345678901234567890"), last 6 digits.
func TestRFCVectors(t *testing.T) {
	secret := b32.EncodeToString([]byte("12345678901234567890"))
	for ts, want := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 2000000000: "279037"} {
		got, err := Code(secret, Step(time.Unix(ts, 0)))
		if err != nil || got != want {
			t.Errorf("t=%d: %s %v, want %s", ts, got, err, want)
		}
	}
}

func TestVerifyWindow(t *testing.T) {
	secret, _ := NewSecret()
	now := time.Unix(1_700_000_000, 0)
	for _, off := range []int64{-1, 0, 1} {
		c, _ := Code(secret, Step(now)+off)
		if s, ok := Verify(secret, c, now); !ok || s != Step(now)+off {
			t.Errorf("offset %d: %d %v", off, s, ok)
		}
	}
	c, _ := Code(secret, Step(now)+2)
	if _, ok := Verify(secret, c, now); ok {
		t.Error("two steps away must fail")
	}
	if _, ok := Verify(secret, "12345", now); ok {
		t.Error("short code")
	}
}
