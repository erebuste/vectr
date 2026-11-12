package httpapi

import (
	"sync"
	"time"
)

const (
	throttleFree = 5 // failures allowed before the first lock
	throttleBase = time.Minute
	throttleMax  = 15 * time.Minute
	throttleKeys = 100_000 // ponytail: fail closed for new keys when full; per-key LRU if real users ever hit it
)

type attempt struct {
	fails       int
	inflight    int
	lockedUntil time.Time
	lastFail    time.Time
}

// Throttle counts failures per string key. After 5 failures the key is locked for 1 minute,
// doubling per further failure up to 15 minutes. Attempts are reserved with Begin before the
// password is checked, so parallel requests cannot all slip past the limit.
// In memory: a restart clears it.
type Throttle struct {
	now       func() time.Time
	mu        sync.Mutex
	m         map[string]*attempt
	maxKeys   int           // new keys are refused while this many are tracked
	free      int           // failures allowed before the first lock
	max       time.Duration // longest lock
	lastSweep time.Time
}

func NewThrottle(now func() time.Time) *Throttle {
	return &Throttle{now: now, m: map[string]*attempt{}, maxKeys: throttleKeys, free: throttleFree, max: throttleMax}
}

// Begin reserves an attempt. If it returns ok=false the caller must refuse, and wait is how long
// to tell the user. Every successful Begin must be followed by exactly one Done or Cancel.
func (t *Throttle) Begin(key string) (wait time.Duration, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	a := t.m[key]
	if a == nil {
		if len(t.m) >= t.maxKeys {
			t.sweep(t.now()) // a full map must recover once its entries expire, even with no other traffic
		}
		if len(t.m) >= t.maxKeys {
			return throttleBase, false
		}
		a = &attempt{}
		t.m[key] = a
	}
	if d := a.lockedUntil.Sub(t.now()); d > 0 {
		return d, false
	}
	// Before the first lock, failures plus attempts in flight may not exceed the free count;
	// afterwards one attempt at a time.
	if (a.fails < t.free && a.fails+a.inflight >= t.free) || (a.fails >= t.free && a.inflight > 0) {
		return throttleBase, false
	}
	a.inflight++
	return 0, true
}

// Done ends an attempt started by Begin. Success clears the key.
func (t *Throttle) Done(key string, success bool) {
	t.finish(key, success, true)
}

// Cancel releases a reservation without changing its failure count or lock duration.
// Use it for failures unrelated to the credential being throttled.
func (t *Throttle) Cancel(key string) {
	t.finish(key, false, false)
}

func (t *Throttle) finish(key string, success, count bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	if a := t.m[key]; a != nil {
		a.inflight--
		switch {
		case count && success:
			a.fails, a.lockedUntil = 0, time.Time{}
		case count:
			a.fails++
			a.lastFail = now
			if a.fails >= t.free {
				d := t.max
				if shift := a.fails - t.free; shift < 5 && throttleBase<<shift < t.max {
					d = throttleBase << shift
				}
				a.lockedUntil = now.Add(d)
			}
		}
	}
	t.sweep(now)
}

// sweep drops keys idle for longer than the longest lock. It walks the whole map, so at most
// once a second.
func (t *Throttle) sweep(now time.Time) {
	if now.Sub(t.lastSweep) < time.Second {
		return
	}
	t.lastSweep = now
	for k, a := range t.m {
		if a.inflight == 0 && now.Sub(a.lockedUntil) > t.max && now.Sub(a.lastFail) > t.max {
			delete(t.m, k)
		}
	}
}
