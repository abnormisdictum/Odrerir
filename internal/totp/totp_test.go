package totp

import (
	"testing"
	"time"
)

// RFC 6238 Appendix B, SHA-1 vectors (8 digits there; we use the last 6).
func TestRFCVectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	cases := map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 2000000000: "279037"}
	for ts, want := range cases {
		if got := Code(secret, ts/30); got != want {
			t.Errorf("t=%d: got %s want %s", ts, got, want)
		}
	}
}

func TestVerifyRejectsReplay(t *testing.T) {
	s := NewSecret()
	now := time.Now()
	c := Code(s, Step(now))
	step, ok := Verify(s, c, now, 0)
	if !ok {
		t.Fatal("valid code refused")
	}
	if _, ok := Verify(s, c, now, step); ok {
		t.Fatal("replayed code accepted")
	}
	if _, ok := Verify(s, "000000x", now, 0); ok {
		t.Fatal("malformed code accepted")
	}
}
