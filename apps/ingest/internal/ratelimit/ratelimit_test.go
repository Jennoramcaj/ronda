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
