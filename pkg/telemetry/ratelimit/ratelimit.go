// Package ratelimit implements in-memory token buckets keyed by string,
// with a bounded number of keys.
package ratelimit

import (
	"container/heap"
	"math"
	"sync"
	"time"
)

type bucket struct {
	key    string
	tokens float64
	last   time.Time
	perMin int
	fullAt time.Time // when the bucket has refilled completely: forgetting it from then changes nothing
	index  int       // in the heap
}

// Limiter keeps at most max buckets. When a new key finds it full, it drops
// the buckets already refilled and, if that's not enough, the one closest to
// refilled: the one whose limit forgetting changes least. A flood of new
// keys, each a bucket that refills in a fraction of a second, so evicts its
// own keys, never a key that is out of tokens. A plain LRU would evict the
// limited key, idle while the flood arrives, and lift its limit.
type Limiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	byFull  fullHeap
	max     int
	now     func() time.Time
}

// New returns a limiter that keeps at most maxKeys buckets.
func New(maxKeys int) *Limiter {
	return &Limiter{buckets: map[string]*bucket{}, max: max(1, maxKeys), now: time.Now}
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
		if len(l.buckets) >= l.max {
			delete(l.buckets, heap.Pop(&l.byFull).(*bucket).key)
		}
		b = &bucket{key: key, tokens: float64(perMinute), last: now, perMin: perMinute}
		l.buckets[key] = b
		heap.Push(&l.byFull, b)
	}
	rate := float64(perMinute) / 60 // tokens per second
	b.tokens = math.Min(float64(perMinute), b.tokens+now.Sub(b.last).Seconds()*rate)
	b.last, b.perMin = now, perMinute
	allowed, wait := true, time.Duration(0)
	if b.tokens >= float64(n) {
		b.tokens -= float64(n)
	} else {
		allowed, wait = false, time.Duration((float64(n)-b.tokens)/rate*float64(time.Second))
	}
	b.fullAt = now.Add(time.Duration((float64(perMinute) - b.tokens) / rate * float64(time.Second)))
	heap.Fix(&l.byFull, b.index)
	return allowed, wait
}

// Exhausted tells whether key's bucket has less than a token left, without
// taking one: a key never seen has a full bucket.
func (l *Limiter) Exhausted(key string, perMinute int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		return perMinute <= 0
	}
	refilled := b.tokens + l.now().Sub(b.last).Seconds()*float64(perMinute)/60
	return refilled < 1
}

// prune drops the buckets that have refilled completely.
func (l *Limiter) prune(now time.Time) {
	for len(l.byFull) > 0 && !l.byFull[0].fullAt.After(now) {
		delete(l.buckets, heap.Pop(&l.byFull).(*bucket).key)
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

// fullHeap orders buckets by fullAt, the soonest first.
type fullHeap []*bucket

func (h fullHeap) Len() int           { return len(h) }
func (h fullHeap) Less(i, j int) bool { return h[i].fullAt.Before(h[j].fullAt) }
func (h fullHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index, h[j].index = i, j
}
func (h *fullHeap) Push(x any) {
	b := x.(*bucket)
	b.index = len(*h)
	*h = append(*h, b)
}
func (h *fullHeap) Pop() any {
	old := *h
	b := old[len(old)-1]
	old[len(old)-1] = nil
	*h = old[:len(old)-1]
	return b
}
