package httpapi

import (
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func fail(t *testing.T, th *Throttle, key string) {
	t.Helper()
	if _, ok := th.Begin(key); !ok {
		t.Fatalf("%s: refused, want allowed", key)
	}
	th.Done(key, false)
}

func TestThrottleDoublingAndCap(t *testing.T) {
	c := &fakeClock{time.Unix(1_000_000, 0)}
	th := NewThrottle(c.now)
	for i := 0; i < 5; i++ {
		fail(t, th, "k")
	}
	for _, want := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute} {
		wait, ok := th.Begin("k")
		if ok || wait != want {
			t.Fatalf("locked: ok=%v wait=%v, want %v", ok, wait, want)
		}
		c.advance(want) // lock just expired
		fail(t, th, "k")
	}
}

func TestThrottleKeysIndependentAndSuccessResets(t *testing.T) {
	c := &fakeClock{time.Unix(1_000_000, 0)}
	th := NewThrottle(c.now)
	for i := 0; i < 5; i++ {
		fail(t, th, "a")
	}
	if _, ok := th.Begin("a"); ok {
		t.Fatal("a should be locked")
	}
	if _, ok := th.Begin("b"); !ok {
		t.Fatal("b should be free")
	}
	th.Done("b", true)

	c.advance(2 * time.Minute)
	if _, ok := th.Begin("a"); !ok {
		t.Fatal("a should be free after the lock")
	}
	th.Done("a", true) // success clears the count
	for i := 0; i < 4; i++ {
		fail(t, th, "a")
	}
	if _, ok := th.Begin("a"); !ok {
		t.Fatal("a: counter was not reset by success")
	}
}

func TestThrottleEvictsIdleKeys(t *testing.T) {
	c := &fakeClock{time.Unix(1_000_000, 0)}
	th := NewThrottle(c.now)
	for i := 0; i < 5; i++ {
		fail(t, th, "old")
	}
	c.advance(time.Hour)
	fail(t, th, "new")
	if _, ok := th.m["old"]; ok {
		t.Fatal("idle key not evicted")
	}
}

func TestThrottleRefusesNewKeysWhenFull(t *testing.T) {
	c := &fakeClock{t: time.Unix(1e9, 0)}
	th := NewThrottle(c.now)
	th.maxKeys = 2
	fail(t, th, "a")
	fail(t, th, "b")
	if _, ok := th.Begin("c"); ok {
		t.Fatal("third key admitted past the cap")
	}
	fail(t, th, "a") // known keys still work
}

// A full map recovers by itself once its entries expire, with no other traffic to sweep it.
func TestThrottleFullMapRecoversAfterExpiry(t *testing.T) {
	c := &fakeClock{t: time.Unix(1e9, 0)}
	th := NewThrottle(c.now)
	th.maxKeys = 2
	fail(t, th, "a")
	fail(t, th, "b")
	if _, ok := th.Begin("c"); ok {
		t.Fatal("admitted past the cap")
	}
	c.advance(throttleMax + time.Second)
	if _, ok := th.Begin("c"); !ok {
		t.Fatal("still full after every entry expired")
	}
}
