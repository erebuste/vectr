package httpapi

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestWindowLimiterConcurrent(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newWindowLimiter(func() time.Time { return now })
	var allowed atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Go(func() {
			if ok, _ := l.Allow("user", 2, time.Minute); ok {
				allowed.Add(1)
			}
		})
	}
	wg.Wait()
	if got := allowed.Load(); got != 2 {
		t.Fatalf("concurrent admissions = %d, want 2", got)
	}
	now = now.Add(59900 * time.Millisecond)
	if ok, wait := l.Allow("user", 2, time.Minute); ok || wait != 100*time.Millisecond {
		t.Fatalf("before boundary: %v %v", ok, wait)
	}
	now = now.Add(100 * time.Millisecond)
	if ok, wait := l.Allow("user", 2, time.Minute); !ok || wait != 0 {
		t.Fatalf("at boundary: %v %v", ok, wait)
	}
}

func TestWindowLimiterSweepsIdle(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newWindowLimiter(func() time.Time { return now })
	for i := 0; i < 100; i++ {
		l.Allow(fmt.Sprint(i), 1, time.Minute)
	}
	now = now.Add(59 * time.Second)
	l.Allow("active", 1, time.Minute)
	now = now.Add(2 * time.Second)
	l.Allow("new", 1, time.Minute)
	if len(l.entries) != 2 {
		t.Fatalf("retained %d keys, want active and new only", len(l.entries))
	}
	if ok, _ := l.Allow("active", 1, time.Minute); ok {
		t.Fatal("sweep discarded an active window")
	}
}

func TestWindowLimiterLiveWindow(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newWindowLimiter(func() time.Time { return now })
	l.Allow("user", 1, time.Minute)
	now = now.Add(30 * time.Second)
	if ok, wait := l.Allow("user", 1, 2*time.Minute); ok || wait != 90*time.Second {
		t.Fatalf("extended window: %v %v", ok, wait)
	}
	if ok, _ := l.Allow("user", 1, time.Second); !ok {
		t.Fatal("shortened window did not expire")
	}
}
