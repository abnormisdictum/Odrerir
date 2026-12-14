// Package ratelimit limits how often one key (an IP address, a session)
// may do something, with a token bucket per key held in memory.
package ratelimit

import (
	"sync"
	"time"
)

// Limiter allows burst events at once, refilled at one per interval.
type Limiter struct {
	mu       sync.Mutex
	burst    float64
	interval time.Duration
	buckets  map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

// New returns a limiter.
func New(burst int, interval time.Duration) *Limiter {
	l := &Limiter{burst: float64(burst), interval: interval, buckets: map[string]*bucket{}}
	go l.sweep()
	return l
}

// Allow takes one token for key and reports whether one was available.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = min(l.burst, b.tokens+float64(now.Sub(b.last))/float64(l.interval))
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// sweep drops buckets that have refilled, so memory stays bounded.
func (l *Limiter) sweep() {
	full := time.Duration(l.burst) * l.interval
	for range time.Tick(time.Minute) {
		l.mu.Lock()
		for k, b := range l.buckets {
			if time.Since(b.last) > full {
				delete(l.buckets, k)
			}
		}
		l.mu.Unlock()
	}
}
