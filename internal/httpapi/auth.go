package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/alexedwards/argon2id"
	"github.com/tagged/vectr/internal/store"
)

const (
	sessionCookie = "vectr_session"
	sessionTTL    = 30 * 24 * time.Hour
	minPassword   = 8
)

var usernameRe = regexp.MustCompile(`^[A-Za-z0-9_-]{3,32}$`)

func ValidUsername(u string) bool { return usernameRe.MatchString(u) }

// ValidPassword: at least 8 characters.
func ValidPassword(p string) bool { return len([]rune(p)) >= minPassword }

func HashPassword(pw string) (string, error) { return argon2id.CreateHash(pw, argon2id.DefaultParams) }

// ValidPasswordHash reports whether hash is an argon2id (v=19) hash Vectr will check: at most
// 64 MiB and 4 passes (Vectr's own hashes use 64 MiB and 1 pass, Zipline v4.3.2's 64 MiB and 3),
// with sane thread, salt and key sizes. Anything costlier could stall the server on each attempt.
func ValidPasswordHash(hash string) bool {
	p, salt, key, err := argon2id.DecodeHash(hash)
	return err == nil && p.Memory <= 64*1024 && p.Memory >= 8*uint32(p.Parallelism) &&
		p.Iterations >= 1 && p.Iterations <= 4 && p.Parallelism >= 1 && int(p.Parallelism) <= max(64, runtime.NumCPU()) &&
		len(salt) >= 8 && len(salt) <= 64 && len(key) >= 16 && len(key) <= 64
}

// CheckPassword fails closed on a hash outside ValidPasswordHash's bounds, without hashing.
func CheckPassword(pw, hash string) bool {
	if !ValidPasswordHash(hash) {
		return false
	}
	ok, err := argon2id.ComparePasswordAndHash(pw, hash)
	return err == nil && ok
}

type ctxKey struct{}

func userFrom(r *http.Request) store.User {
	u, _ := r.Context().Value(ctxKey{}).(store.User)
	return u
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// requireUser admits a signed-in user (session cookie). Cookie requests other than GET/HEAD
// must carry X-Requested-With: vectr (ruling R2).
func (s *server) requireUser(next http.HandlerFunc) http.HandlerFunc {
	return s.requireSession(next, "Sign in first.")
}

// requireSession is requireUser with denied as the 401 text.
func (s *server) requireSession(next http.HandlerFunc, denied string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			writeError(w, http.StatusUnauthorized, denied)
			return
		}
		u, err := s.Store.UserBySession(r.Context(), c.Value, s.Now())
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, denied)
			return
		}
		if err != nil {
			s.Logger.Printf("session lookup: %v", err)
			writeError(w, http.StatusInternalServerError, "Something went wrong.")
			return
		}
		h := next
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h = requireXHR(next)
		}
		h(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, u)))
	}
}

// requireUploader admits an upload token (Authorization: <token>, exempt from X-Requested-With
// per R2) or, when no Authorization header is sent, a session as requireUser does. A present
// Authorization header is the only credential considered.
func (s *server) requireUploader(next http.HandlerFunc) http.HandlerFunc {
	session := s.requireSession(next, "Upload token is missing or wrong.")
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Header["Authorization"]; !ok {
			session(w, r)
			return
		}
		up, u, err := s.Store.UploaderByToken(r.Context(), r.Header.Get("Authorization"), s.Now())
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "Upload token is missing or wrong.")
			return
		}
		if err != nil {
			s.Logger.Printf("upload token lookup: %v", err)
			writeError(w, http.StatusInternalServerError, "Something went wrong.")
			return
		}
		ctx := context.WithValue(context.WithValue(r.Context(), ctxKey{}, u), uploaderKey{}, up)
		next(w, r.WithContext(ctx))
	}
}

type uploaderKey struct{}

// uploaderFrom is the uploader whose token admitted the request; false for session requests.
func uploaderFrom(r *http.Request) (store.Uploader, bool) {
	up, ok := r.Context().Value(uploaderKey{}).(store.Uploader)
	return up, ok
}

func (s *server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request) {
		if userFrom(r).Role != "admin" {
			writeError(w, http.StatusForbidden, "Admins only.")
			return
		}
		next(w, r)
	})
}

// clientIP is the socket peer, unless the peer is a trusted proxy: then it is the right-most
// X-Forwarded-For entry that is not itself a trusted proxy (proxies append, so the left side is
// attacker-controlled).
func (s *server) clientIP(r *http.Request) string {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	if !s.trusted(peer) {
		return peer
	}
	var entries []string
	for _, h := range r.Header.Values("X-Forwarded-For") {
		for _, e := range strings.Split(h, ",") {
			entries = append(entries, strings.TrimSpace(e))
		}
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i] != "" && !s.trusted(entries[i]) {
			return entries[i]
		}
	}
	return peer
}

func (s *server) trusted(addr string) bool {
	ip := net.ParseIP(addr)
	for _, n := range s.Config.TrustedProxies {
		if ip != nil && n.Contains(ip) {
			return true
		}
	}
	return false
}

// requireXHR refuses requests without X-Requested-With: vectr (CSRF guard for cookie-bearing
// or cookie-issuing POSTs).
func requireXHR(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Requested-With") != "vectr" {
			writeError(w, http.StatusForbidden, "Missing X-Requested-With header.")
			return
		}
		next(w, r)
	}
}

// dummyHash lets an unknown username cost the same as a wrong password.
var dummyHash, _ = HashPassword("not-a-real-password")

const (
	hashWait     = time.Second // longest wait for a free hashing slot
	hashBusy     = "Too many sign-in attempts. Try again in a moment."
	loginFailMax = 20 // failed sign-ins per client IP per minute, across usernames
)

// hashSlot waits up to hashWait for one of the HashSlots argon2id may run in, so parallel
// requests cannot each claim 64 MiB. ok=false: reply 429 with hashBusy.
func (s *server) hashSlot(r *http.Request) (release func(), ok bool) {
	t := time.NewTimer(hashWait)
	defer t.Stop()
	select {
	case s.HashSlots <- struct{}{}:
		return func() { <-s.HashSlots }, true
	case <-t.C:
	case <-r.Context().Done():
	}
	return nil, false
}

func tooMany(w http.ResponseWriter, wait time.Duration) {
	writeError(w, http.StatusTooManyRequests,
		fmt.Sprintf("Too many attempts. Try again in %d minutes.", int((wait+time.Minute-1)/time.Minute)))
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "Bad request.")
		return
	}
	if !ValidUsername(in.Username) { // no such user can exist; keep junk out of the throttle map
		writeError(w, http.StatusUnauthorized, "Wrong username or password.")
		return
	}
	ip := s.clientKey(r)
	// Checked first and counted only on failure, so guesses across many usernames create no
	// per-username throttle entries once this IP is over the limit.
	if ok, wait := s.loginLimiter.check(ip, loginFailMax, time.Minute, false); !ok {
		tooMany(w, wait)
		return
	}
	// The account throttle catches guesses spread over many addresses; the per-address key
	// locks a single guesser sooner and for longer.
	wait, ok := s.accountThrottle.Begin(in.Username)
	if !ok {
		tooMany(w, wait)
		return
	}
	key := in.Username + "|" + ip
	if wait, ok = s.throttle.Begin(key); !ok {
		s.accountThrottle.Cancel(in.Username)
		tooMany(w, wait)
		return
	}
	release, ok := s.hashSlot(r)
	if !ok {
		s.throttle.Cancel(key)
		s.accountThrottle.Cancel(in.Username)
		writeError(w, http.StatusTooManyRequests, hashBusy)
		return
	}
	defer release()
	success := false
	defer func() {
		s.throttle.Done(key, success)
		s.accountThrottle.Done(in.Username, success)
		if !success {
			s.loginLimiter.Allow(ip, loginFailMax, time.Minute)
		}
	}()
	u, err := s.Store.UserByName(r.Context(), in.Username)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.Logger.Printf("login: %v", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	hash := u.PasswordHash
	if err != nil {
		hash = dummyHash
	}
	if !CheckPassword(in.Password, hash) || err != nil {
		writeError(w, http.StatusUnauthorized, "Wrong username or password.")
		return
	}
	success = true
	s.signIn(w, r, u)
}

// signIn shares session creation, cookie flags and the reply between login and register.
func (s *server) signIn(w http.ResponseWriter, r *http.Request, u store.User) {
	token, err := s.Store.CreateSession(r.Context(), u.ID, s.Now(), sessionTTL)
	if err != nil {
		s.Logger.Printf("create session: %v", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", MaxAge: int(sessionTTL.Seconds()),
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	writeJSON(w, http.StatusOK, map[string]any{"id": u.ID, "username": u.Username, "role": u.Role})
}

func (s *server) register(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code, Username, Password string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "Bad request.")
		return
	}
	if !ValidUsername(in.Username) {
		writeError(w, http.StatusBadRequest, "Username must be 3–32 characters: letters, numbers, underscores or hyphens.")
		return
	}
	if !ValidPassword(in.Password) {
		writeError(w, http.StatusBadRequest, "Password must be at least 8 characters.")
		return
	}
	key := s.clientKey(r)
	wait, ok := s.registerThrottle.Begin(key)
	if !ok {
		tooMany(w, wait)
		return
	}
	invalid, success := false, false
	defer func() {
		switch {
		case invalid:
			s.registerThrottle.Done(key, false)
		case success:
			s.registerThrottle.Done(key, true)
		default:
			s.registerThrottle.Cancel(key)
		}
	}()
	// A cheap look at the invite first: only a usable code may cost an argon2id hash.
	usable, err := s.Store.InviteUsable(r.Context(), in.Code, s.Now())
	if err == nil && !usable {
		err = store.ErrInvalidInvite
	}
	var hash string
	if err == nil {
		release, ok := s.hashSlot(r)
		if !ok {
			writeError(w, http.StatusTooManyRequests, hashBusy)
			return
		}
		hash, err = HashPassword(in.Password)
		release()
	}
	var u store.User
	if err == nil {
		u, err = s.Store.Register(r.Context(), in.Code, in.Username, hash, s.Now())
	}
	if errors.Is(err, store.ErrInvalidInvite) {
		invalid = true
		writeError(w, http.StatusBadRequest, "This invite is not valid any more.")
		return
	}
	if errors.Is(err, store.ErrTaken) {
		writeError(w, http.StatusConflict, "That username is taken.")
		return
	}
	if err != nil {
		s.Logger.Printf("register: %v", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	success = true
	s.signIn(w, r, u)
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	c, _ := r.Cookie(sessionCookie) // requireUser guarantees it
	if err := s.Store.DeleteSession(r.Context(), c.Value); err != nil {
		s.Logger.Printf("logout: %v", err)
		writeError(w, http.StatusInternalServerError, "Could not sign out. Try again.")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) me(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	domains, err := s.Store.Domains(r.Context())
	var base string
	if err == nil {
		base, err = effectiveDomain(domains, u)
	}
	if err != nil {
		s.Logger.Printf("me: %v", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	settings := s.settings(r.Context())
	if settings.MaxUploadBytes < 1 {
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": u.ID, "username": u.Username, "role": u.Role,
		"linkBaseUrl": base, "domains": domains, "domain": base,
		"maxUploadBytes": settings.MaxUploadBytes, "chunkBytes": s.Config.ChunkBytes})
}

func (s *server) changePassword(w http.ResponseWriter, r *http.Request) {
	var in struct{ Current, New string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "Bad request.")
		return
	}
	u := userFrom(r)
	// A stolen session must not become an unlimited password oracle.
	key := strconv.FormatInt(u.ID, 10)
	wait, ok := s.passwordThrottle.Begin(key)
	if !ok {
		tooMany(w, wait)
		return
	}
	release, ok := s.hashSlot(r)
	if !ok {
		s.passwordThrottle.Cancel(key)
		writeError(w, http.StatusTooManyRequests, hashBusy)
		return
	}
	defer release()
	right := CheckPassword(in.Current, u.PasswordHash)
	s.passwordThrottle.Done(key, right)
	if !right {
		writeError(w, http.StatusBadRequest, "Current password is wrong.")
		return
	}
	if !ValidPassword(in.New) {
		writeError(w, http.StatusBadRequest, "New password must be at least 8 characters.")
		return
	}
	hash, err := HashPassword(in.New)
	if err == nil {
		c, _ := r.Cookie(sessionCookie) // requireUser guarantees it
		err = s.Store.ChangePassword(r.Context(), u.ID, hash, c.Value)
	}
	if err != nil {
		s.Logger.Printf("change password: %v", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
