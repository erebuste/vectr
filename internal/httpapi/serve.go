package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/tagged/vectr/internal/store"
)

//go:embed templates/*.html
var templatesFS embed.FS

var passwordPage = template.Must(template.ParseFS(templatesFS, "templates/password.html"))

const unlockTTL = time.Hour

// liveFile looks {name} up in the database (never on disk) and replies 404 when it is unknown,
// expired or out of views.
func (s *server) liveFile(w http.ResponseWriter, r *http.Request) (store.File, bool) {
	f, err := s.Store.FileByName(r.Context(), r.PathValue("name"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			notFound(w)
		} else {
			s.Logger.Printf("serve: %v", err)
			plain(w, http.StatusInternalServerError, "Something went wrong.")
		}
		return f, false
	}
	if (f.ExpiresAt != nil && !s.Now().Before(*f.ExpiresAt)) || (f.MaxViews != nil && f.Views >= *f.MaxViews) {
		notFound(w)
		return f, false
	}
	return f, true
}

// serveFile handles GET and HEAD /i/{name}: the raw file, or the password page.
func (s *server) serveFile(w http.ResponseWriter, r *http.Request) {
	f, ok := s.liveFile(w, r)
	if !ok {
		return
	}
	if f.PasswordHash != nil && !s.unlocked(r, f.Name) {
		s.renderPassword(w, http.StatusOK, "")
		return
	}
	fh, err := os.Open(s.Storage.FilePath(f.Name))
	if err != nil {
		s.Logger.Printf("serve %s: %v", f.Name, err)
		notFound(w)
		return
	}
	defer fh.Close()
	// A view is a GET that starts at the beginning of the file; later range requests are not.
	if rng := r.Header.Get("Range"); r.Method == http.MethodGet && (rng == "" || strings.HasPrefix(rng, "bytes=0-")) {
		counted, err := s.Store.CountView(r.Context(), f.ID)
		if err != nil {
			s.Logger.Printf("count view %s: %v", f.Name, err)
			plain(w, http.StatusInternalServerError, "Something went wrong.")
			return
		}
		if !counted { // the last view went to someone else; the janitor removes it later
			notFound(w)
			return
		}
	}
	h := w.Header()
	h.Set("Content-Type", f.Mime)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox")
	if f.ExpiresAt == nil && f.MaxViews == nil && f.PasswordHash == nil {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-store")
	}
	http.ServeContent(w, r, "", f.CreatedAt, fh)
}

// unlockFile handles the password form, POST /i/{name}. It is a plain form post: no session and
// no X-Requested-With (ruling R2). Wrong guesses are throttled per file name and client IP.
func (s *server) unlockFile(w http.ResponseWriter, r *http.Request) {
	f, ok := s.liveFile(w, r)
	if !ok {
		return
	}
	path := "/i/" + url.PathEscape(f.Name)
	if f.PasswordHash == nil {
		http.Redirect(w, r, path, http.StatusSeeOther)
		return
	}
	key := f.Name + "|" + s.clientIP(r)
	wait, ok := s.unlockThrottle.Begin(key)
	if !ok {
		s.renderPassword(w, http.StatusTooManyRequests,
			fmt.Sprintf("Too many attempts. Try again in %d minutes.", int((wait+time.Minute-1)/time.Minute)))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	success := CheckPassword(r.PostFormValue("password"), *f.PasswordHash)
	s.unlockThrottle.Done(key, success)
	if !success {
		s.renderPassword(w, http.StatusUnauthorized, "Wrong password.")
		return
	}
	mac, err := s.unlockMAC(r, f.Name)
	if err != nil {
		s.Logger.Printf("unlock %s: %v", f.Name, err)
		plain(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "vu_" + f.Name, Value: hex.EncodeToString(mac), Path: path,
		MaxAge: int(unlockTTL.Seconds()), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, path, http.StatusSeeOther)
}

// unlockMAC is HMAC-SHA256(secret, name).
func (s *server) unlockMAC(r *http.Request, name string) ([]byte, error) {
	secret, err := s.Store.Setting(r.Context(), "secret")
	if err != nil {
		return nil, err
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(name))
	return m.Sum(nil), nil
}

func (s *server) unlocked(r *http.Request, name string) bool {
	c, err := r.Cookie("vu_" + name)
	if err != nil {
		return false
	}
	got, err := hex.DecodeString(c.Value)
	if err != nil {
		return false
	}
	want, err := s.unlockMAC(r, name)
	if err != nil {
		s.Logger.Printf("unlock check %s: %v", name, err)
		return false
	}
	return hmac.Equal(got, want)
}

func (s *server) renderPassword(w http.ResponseWriter, status int, msg string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
	w.WriteHeader(status)
	if err := passwordPage.Execute(w, struct{ Error string }{msg}); err != nil {
		s.Logger.Printf("password page: %v", err)
	}
}

func notFound(w http.ResponseWriter) { plain(w, http.StatusNotFound, "Not found.") }

func plain(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	w.Write([]byte(msg))
}
