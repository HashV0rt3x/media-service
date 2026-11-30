package ratelimit

import (
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	l := New(2, 3).WithClock(func() time.Time { return now }) // 2 tokens/s, burst 3

	for i := 0; i < 3; i++ {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("burst request %d rejected", i)
		}
	}
	ok, wait := l.Allow("a")
	if ok || wait != 500*time.Millisecond {
		t.Fatalf("4th: ok=%v wait=%v", ok, wait)
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("keys must be independent")
	}
	now = now.Add(500 * time.Millisecond)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("token not refilled")
	}
	if blocked, _ := l.Blocked("a"); !blocked {
		t.Fatal("blocked() should report empty bucket")
	}
	now = now.Add(10 * time.Second)
	if blocked, _ := l.Blocked("a"); blocked {
		t.Fatal("bucket should refill (and never exceed burst)")
	}
	for i := 0; i < 3; i++ {
		l.Allow("a")
	}
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("refill exceeded burst")
	}
	// Idle buckets are swept.
	now = now.Add(time.Hour)
	l.Allow("c")
	if l.Len() != 1 {
		t.Fatalf("idle buckets not swept: %d left", l.Len())
	}
}
