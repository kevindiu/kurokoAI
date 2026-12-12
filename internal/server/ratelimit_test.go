package server

import (
	"testing"
	"time"
)

func TestSlidingRateLimiter(t *testing.T) {
	rl := NewSlidingRateLimiter(3, 50*time.Millisecond)
	for i := range 3 {
		if !rl.Allow("app-a") {
			t.Fatalf("expected call %d to be allowed", i+1)
		}
	}
	if rl.Allow("app-a") {
		t.Fatalf("expected 4th call within window to be rate-limited")
	}
	if !rl.Allow("app-b") {
		t.Fatalf("expected independent key app-b to be allowed")
	}
	time.Sleep(60 * time.Millisecond)
	if !rl.Allow("app-a") {
		t.Fatalf("expected app-a to be allowed after window elapsed")
	}
}
