package httpapi

import (
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/tagged/vectr/internal/store"
)

type windowEntry struct {
	start time.Time
	count int
}

// windowLimiter keeps a fixed window beginning with each key's first admission.
// Each limiter serves one setting: a live window change also applies to existing keys.
// Expired keys are swept on traffic, at most once a minute; no background goroutine remains.
type windowLimiter struct {
	mu        sync.Mutex
	now       func() time.Time
	entries   map[string]windowEntry
	window    time.Duration
	lastSweep time.Time
}

func newWindowLimiter(now func() time.Time) *windowLimiter {
	return &windowLimiter{now: now, entries: make(map[string]windowEntry)}
}

// Allow atomically admits and counts a request, or returns the remaining window.
// A refusal never slides the deadline or increments the count.
func (l *windowLimiter) Allow(key string, max int, window time.Duration) (bool, time.Duration) {
	return l.check(key, max, window, true)
}

func (l *windowLimiter) check(key string, max int, window time.Duration, count bool) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if max < 1 || window <= 0 {
		return false, time.Second
	}
	now := l.now()
	if l.window != window || now.Sub(l.lastSweep) >= time.Minute {
		for k, e := range l.entries {
			if !now.Before(e.start.Add(window)) {
				delete(l.entries, k)
			}
		}
		l.window, l.lastSweep = window, now
	}
	e, exists := l.entries[key]
	if exists && !now.Before(e.start.Add(window)) {
		delete(l.entries, key)
		exists = false
	}
	if !exists {
		e = windowEntry{start: now}
	}
	if e.count >= max {
		return false, e.start.Add(window).Sub(now)
	}
	if count {
		e.count++
		l.entries[key] = e
	}
	return true, 0
}

func rateLimitReply(w http.ResponseWriter, kind string, wait time.Duration) {
	// Division before rounding avoids overflow for a long configured window.
	seconds := wait / time.Second
	if wait%time.Second > 0 {
		seconds++
	}
	seconds = max(seconds, 1)
	w.Header().Set("Retry-After", strconv.FormatInt(int64(seconds), 10))
	w.Header().Set("Cache-Control", "no-store")
	writeError(w, http.StatusTooManyRequests, fmt.Sprintf("Too many %s. Try again in %d seconds.", kind, seconds))
}

// rateIP removes zones and IPv4-mapped IPv6 spelling so one address has one identity.
func rateIP(raw string) (netip.Addr, error) {
	ip, err := netip.ParseAddr(raw)
	return ip.WithZone("").Unmap(), err
}

func rateAllowListed(raw string, entries []string) bool {
	ip, err := rateIP(raw)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			addr, err := rateIP(entry)
			if err != nil {
				continue
			}
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		} else {
			prefix = prefix.Masked()
			addr := prefix.Addr()
			if addr.Is4In6() && prefix.Bits() >= 96 {
				prefix = netip.PrefixFrom(addr.Unmap(), prefix.Bits()-96).Masked()
			}
		}
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func (s *server) allowUpload(w http.ResponseWriter, r *http.Request, st store.RateLimitSettings) bool {
	u := userFrom(r)
	if !st.Enabled || (st.AdminBypass && u.Role == "admin") || rateAllowListed(s.clientIP(r), st.AllowList) {
		return true
	}
	// Settings accept positive integers; saturate before converting to nanoseconds.
	seconds := min(int64(st.WindowSeconds), int64((1<<63-1)/time.Second))
	ok, wait := s.uploadLimiter.Allow(strconv.FormatInt(u.ID, 10), st.Max, time.Duration(seconds)*time.Second)
	if !ok {
		rateLimitReply(w, "uploads", wait)
	}
	return ok
}

// limitFileRoute checks the IP before serving any file-route or /raw request. Only a 404 for
// a name that doesn't exist (or a path that isn't a file link) consumes the miss budget; a
// real link that is gone replies through linkGone. Viewers create no limiter entries.
func (s *server) limitFileRoute(w http.ResponseWriter, r *http.Request, st store.RateLimitSettings) (http.ResponseWriter, bool) {
	key := s.clientKey(r)
	if ok, wait := s.guessLimiter.check(key, st.GuessMax, time.Minute, false); !ok {
		rateLimitReply(w, "requests", wait)
		return w, false
	}
	return &missWriter{ResponseWriter: w, miss: func() {
		s.guessLimiter.Allow(key, st.GuessMax, time.Minute)
	}}, true
}

// missWriter observes headers without buffering file bytes. Unwrap keeps
// ResponseController access to the underlying writer available.
type missWriter struct {
	http.ResponseWriter
	wroteHeader bool
	miss        func()
}

// linkGone replies 404 for a link that exists but can no longer be shown (expired, out of
// views, bytes already removed). It is not a guess, so it never counts as a miss.
func linkGone(w http.ResponseWriter) {
	if m, ok := w.(*missWriter); ok {
		m.miss = nil
	}
	notFound(w)
}

func (w *missWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *missWriter) WriteHeader(status int) {
	if !w.wroteHeader && status >= 200 {
		w.wroteHeader = true
		if status == http.StatusNotFound && w.miss != nil {
			w.miss()
		}
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *missWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

// limitKey is a client address as a limiter key: IPv4 as is, IPv6 as its /64, since one
// subscriber usually holds a whole /64. Unparseable input stays as given.
func limitKey(raw string) string {
	ip, err := rateIP(raw)
	if err != nil {
		return raw
	}
	if ip.Is6() {
		p, _ := ip.Prefix(64)
		return p.String()
	}
	return ip.String()
}

// clientKey is limitKey of the request's client address.
func (s *server) clientKey(r *http.Request) string { return limitKey(s.clientIP(r)) }
