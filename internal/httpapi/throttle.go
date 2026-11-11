package httpapi

import (
	"sync"
	"time"
)

const (
	throttleFree = 5 // failures allowed before the first lock
	throttleBase = time.Minute
	throttleMax  = 15 * time.Minute
)

type attempt struct {
	fails       int
	lockedUntil time.Time
}

// Throttle counts failures per string key. After 5 failures the key is locked for 1 minute,
// doubling per further failure up to 15 minutes. In memory: a restart clears it.
type Throttle struct {
	now func() time.Time
	mu  sync.Mutex
	m   map[string]*attempt
}

func NewThrottle(now func() time.Time) *Throttle {
	return &Throttle{now: now, m: map[string]*attempt{}}
}

// Locked reports the time left on the key's lock, 0 if it is free.
func (t *Throttle) Locked(key string) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	if a := t.m[key]; a != nil {
		if d := a.lockedUntil.Sub(t.now()); d > 0 {
			return d
		}
	}
	return 0
}

func (t *Throttle) Fail(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	a := t.m[key]
	if a == nil {
		a = &attempt{}
		t.m[key] = a
	}
	a.fails++
	if a.fails >= throttleFree {
		d := throttleMax
		if shift := a.fails - throttleFree; shift < 5 && throttleBase<<shift < throttleMax {
			d = throttleBase << shift
		}
		a.lockedUntil = t.now().Add(d)
	}
}

func (t *Throttle) Clear(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.m, key)
}
