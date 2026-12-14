// Package ratelimit implements in-memory token buckets keyed by string,
// with a bounded number of keys.
package ratelimit

import (
	"math"
	"sync"
	"time"
)

type bucket struct {
	tokens float64
	last   time.Time
	perMin int
}

type Limiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	max     int
	now     func() time.Time
}

// New returns a limiter that keeps at most maxKeys buckets.
func New(maxKeys int) *Limiter {
	return &Limiter{buckets: map[string]*bucket{}, max: maxKeys, now: time.Now}
}

// Allow takes one token from key's bucket, which holds perMinute tokens and
// refills at perMinute per minute. When the bucket is empty it returns how
// long until the next token.
func (l *Limiter) Allow(key string, perMinute int) (bool, time.Duration) {
	return l.AllowN(key, perMinute, 1)
}

// AllowN takes n tokens at once, or none: more than the bucket holds never
// passes.
func (l *Limiter) AllowN(key string, perMinute, n int) (bool, time.Duration) {
	if perMinute <= 0 || n > perMinute {
		return false, time.Minute
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.max {
			l.prune(now)
		}
		b = &bucket{tokens: float64(perMinute), last: now, perMin: perMinute}
		l.buckets[key] = b
	}
	rate := float64(perMinute) / 60 // tokens per second
	b.tokens = math.Min(float64(perMinute), b.tokens+now.Sub(b.last).Seconds()*rate)
	b.last, b.perMin = now, perMinute
	if b.tokens >= float64(n) {
		b.tokens -= float64(n)
		return true, 0
	}
	return false, time.Duration((float64(n) - b.tokens) / rate * float64(time.Second))
}

// prune drops the buckets that have refilled completely: forgetting them
// changes nothing. If every bucket is still in use it drops them all.
// ponytail: under a flood of distinct keys this resets every limit at once
// (fail open, memory stays bounded); an LRU would keep the busiest buckets.
func (l *Limiter) prune(now time.Time) {
	for k, b := range l.buckets {
		if b.tokens+now.Sub(b.last).Minutes()*float64(b.perMin) >= float64(b.perMin) {
			delete(l.buckets, k)
		}
	}
	if len(l.buckets) >= l.max {
		clear(l.buckets)
	}
}

// Prune drops idle buckets; call it periodically.
func (l *Limiter) Prune() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(l.now())
}

// Len returns the number of buckets in memory.
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}
