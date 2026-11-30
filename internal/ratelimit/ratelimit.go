// Package ratelimit implements in-memory token buckets keyed by caller (API key, client IP, …).
// Limits are per process: with N replicas the effective limit is N×.
package ratelimit

import (
	"math"
	"sync"
	"time"
)

// Limiter is a set of token buckets.
type Limiter struct {
	mu        sync.Mutex
	rate      float64 // tokens per second
	burst     float64
	buckets   map[string]*bucket
	now       func() time.Time
	lastSweep time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

// New returns a limiter refilling rps tokens per second up to burst.
func New(rps float64, burst int) *Limiter {
	return &Limiter{rate: rps, burst: float64(burst), buckets: map[string]*bucket{}, now: time.Now}
}

// WithClock replaces the clock (tests).
func (l *Limiter) WithClock(now func() time.Time) *Limiter {
	l.now = now
	return l
}

func (l *Limiter) take(key string, consume bool) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.lastSweep) > time.Minute {
		l.sweep(now)
	}
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = math.Min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens >= 1 {
		if consume {
			b.tokens--
		}
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
}

// Allow spends a token for key; when none is left it reports how long to wait.
func (l *Limiter) Allow(key string) (bool, time.Duration) { return l.take(key, true) }

// Blocked reports, without spending, whether key currently has no tokens.
func (l *Limiter) Blocked(key string) (bool, time.Duration) {
	ok, wait := l.take(key, false)
	return !ok, wait
}

// Len returns the number of tracked keys (tests).
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

func (l *Limiter) sweep(now time.Time) {
	full := time.Duration(l.burst/l.rate*float64(time.Second)) + time.Minute
	for k, b := range l.buckets {
		if now.Sub(b.last) > full {
			delete(l.buckets, k)
		}
	}
	l.lastSweep = now
}
