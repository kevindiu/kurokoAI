package server

import (
	"sync"
	"time"
)

// SlidingRateLimiter enforces a per-key request cap over a sliding time window
// (protects /internal/ai and /internal/notify against runaway loops in generated apps).
type SlidingRateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	hits   map[string][]time.Time
}

func NewSlidingRateLimiter(limit int, window time.Duration) *SlidingRateLimiter {
	return &SlidingRateLimiter{
		limit:  limit,
		window: window,
		hits:   make(map[string][]time.Time),
	}
}

// SetLimit hot-reloads the maximum requests allowed per window without restarting the server.
func (l *SlidingRateLimiter) SetLimit(limit int) {
	if limit <= 0 {
		return
	}
	l.mu.Lock()
	l.limit = limit
	l.mu.Unlock()
}

func (l *SlidingRateLimiter) Allow(key string) bool {
	now := time.Now()
	cutoff := now.Add(-l.window)

	l.mu.Lock()
	defer l.mu.Unlock()

	var kept []time.Time
	for _, ts := range l.hits[key] {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= l.limit {
		l.hits[key] = kept
		return false
	}
	kept = append(kept, now)
	l.hits[key] = kept
	return true
}
