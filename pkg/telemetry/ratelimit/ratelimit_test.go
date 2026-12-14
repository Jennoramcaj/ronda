package ratelimit

import (
	"strconv"
	"testing"
	"time"
)

func TestBucketRefills(t *testing.T) {
	now := time.Unix(0, 0)
	l := New(10)
	l.now = func() time.Time { return now }

	for i := range 3 {
		if ok, _ := l.Allow("k", 3); !ok {
			t.Fatalf("request %d refused within the burst", i)
		}
	}
	ok, wait := l.Allow("k", 3)
	if ok || wait != 20*time.Second {
		t.Fatalf("4th request: ok %v, wait %v; want refused, 20s", ok, wait)
	}
	now = now.Add(20 * time.Second)
	if ok, _ := l.Allow("k", 3); !ok {
		t.Fatal("no token after the refill time")
	}
	if ok, _ := l.Allow("other", 3); !ok {
		t.Fatal("keys share a bucket")
	}
}

func TestKeysAreBounded(t *testing.T) {
	now := time.Unix(0, 0)
	l := New(100)
	l.now = func() time.Time { return now }
	for i := range 10000 {
		l.Allow(strconv.Itoa(i), 5)
		if l.Len() > 100 {
			t.Fatalf("%d buckets after %d keys", l.Len(), i)
		}
	}
	now = now.Add(time.Minute)
	l.Prune()
	if l.Len() != 0 {
		t.Errorf("%d idle buckets left after Prune", l.Len())
	}
}

func TestAllowNTakesAllOrNothing(t *testing.T) {
	now := time.Unix(0, 0)
	l := New(10)
	l.now = func() time.Time { return now }
	if ok, _ := l.AllowN("k", 60, 50); !ok {
		t.Fatal("50 of 60 refused")
	}
	if ok, wait := l.AllowN("k", 60, 20); ok || wait != 10*time.Second {
		t.Fatalf("20 more with 10 left: ok %v, wait %v; want refused, 10s", ok, wait)
	}
	if ok, _ := l.AllowN("k", 60, 10); !ok {
		t.Fatal("the 10 left refused: a refusal took tokens")
	}
	if ok, _ := l.AllowN("big", 60, 61); ok {
		t.Fatal("more than the bucket holds passed")
	}
}

// A flood of new keys filling the limiter evicts its own keys: a key out of
// tokens stays limited. The old pruning cleared every bucket at once.
func TestALimitedKeyStaysLimitedUnderAFloodOfKeys(t *testing.T) {
	now := time.Unix(0, 0)
	l := New(100)
	l.now = func() time.Time { return now }
	for range 60 {
		l.Allow("limited", 60)
	}
	if ok, _ := l.Allow("limited", 60); ok {
		t.Fatal("the 61st request passed")
	}
	for i := range 10 * 100 { // the cap, ten times over, with new keys, within a millisecond
		now = now.Add(time.Microsecond)
		l.Allow("flood-"+strconv.Itoa(i), 60)
		if l.Len() > 100 {
			t.Fatalf("%d buckets", l.Len())
		}
	}
	if ok, _ := l.Allow("limited", 60); ok {
		t.Error("the limited key passed after the flood")
	}
}

// With every bucket out of tokens, a new key evicts the one that refills first.
func TestEvictionPicksTheBucketClosestToFull(t *testing.T) {
	now := time.Unix(0, 0)
	l := New(2)
	l.now = func() time.Time { return now }
	l.AllowN("slow", 60, 60)    // empty, full in a minute
	l.AllowN("quick", 600, 600) // empty, full in a minute too, but...
	now = now.Add(30 * time.Second)
	l.Allow("slow", 60)   // half full: full again in 31 s
	l.Allow("quick", 600) // half full: full again in 30.1 s
	l.Allow("new", 60)
	if _, ok := l.buckets["quick"]; ok {
		t.Error("the bucket closest to full is still there")
	}
	if _, ok := l.buckets["slow"]; !ok {
		t.Error("the bucket further from full was evicted")
	}
}

func TestExhaustedTakesNoToken(t *testing.T) {
	now := time.Unix(0, 0)
	l := New(10)
	l.now = func() time.Time { return now }
	if l.Exhausted("k", 2) {
		t.Fatal("a new key is exhausted")
	}
	l.Allow("k", 2)
	l.Allow("k", 2)
	if !l.Exhausted("k", 2) || !l.Exhausted("k", 2) {
		t.Fatal("an empty bucket is not exhausted")
	}
	now = now.Add(30 * time.Second)
	if l.Exhausted("k", 2) {
		t.Fatal("a refilled token is not seen")
	}
	if ok, _ := l.Allow("k", 2); !ok {
		t.Fatal("Exhausted took the token")
	}
}
