package ratelimit

import (
	"testing"
	"time"
)

func TestBurstThenRefuse(t *testing.T) {
	l := New(3, time.Hour)
	for i := 0; i < 3; i++ {
		if !l.Allow("a") {
			t.Fatalf("refused event %d", i)
		}
	}
	if l.Allow("a") {
		t.Fatal("allowed past burst")
	}
	if !l.Allow("b") {
		t.Fatal("keys are not independent")
	}
}
