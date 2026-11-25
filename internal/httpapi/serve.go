package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/tagged/vectr/internal/store"
)

//go:embed templates/*.html
var templatesFS embed.FS

var passwordPage = template.Must(template.ParseFS(templatesFS, "templates/password.html"))

const unlockTTL = time.Hour

// liveFile looks name up in the database (never on disk) and replies 404 when it is unknown,
// expired or out of views.
func (s *server) liveFile(w http.ResponseWriter, r *http.Request, name string) (store.File, bool) {
	f, err := s.Store.FileByName(r.Context(), name)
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
		linkGone(w)
		return f, false
	}
	return f, true
}

// serveFile handles GET and HEAD <route>/<name>: the raw file, the text viewer, or the password page.
func (s *server) serveFile(w http.ResponseWriter, r *http.Request, name, route string) {
	f, ok := s.liveFile(w, r, name)
	if !ok {
		return
	}
	download := r.URL.Query().Get("download") == "1"
	if f.Kind == "text" && acceptsHTML(r) && !download {
		s.serveText(w, r, f, route)
		return
	}
	s.serveBytes(w, r, f, route, download)
}

// openCounted applies the password check and the view count, then opens the file.
// On failure it has written the response (and closed nothing it returns). route is the file route.
func (s *server) openCounted(w http.ResponseWriter, r *http.Request, f store.File, route string) (*os.File, bool) {
	if f.PasswordHash != nil && !s.unlocked(r, f) {
		action := ""
		if strings.HasPrefix(r.URL.Path, "/raw/") { // the form posts to the route, where the unlock cookie is scoped
			action = route + "/" + url.PathEscape(f.Name)
		}
		s.renderPassword(w, http.StatusOK, "", action)
		return nil, false
	}
	fh, err := os.Open(s.Storage.FilePath(f.Name))
	if err != nil {
		s.Logger.Printf("serve %s: %v", f.Name, err)
		linkGone(w) // the row is real; expiry may have removed the bytes first
		return nil, false
	}
	if f.MaxViews != nil { // a view-limited link sends the whole file and counts every GET
		r.Header.Del("Range")
	}
	if r.Method == http.MethodGet && !continuesRange(r.Header.Values("Range")) {
		counted, err := s.Store.CountView(r.Context(), f.ID)
		if err != nil {
			fh.Close()
			s.Logger.Printf("count view %s: %v", f.Name, err)
			plain(w, http.StatusInternalServerError, "Something went wrong.")
			return nil, false
		}
		if !counted { // the last view went to someone else; the janitor removes it later
			fh.Close()
			linkGone(w)
			return nil, false
		}
	}
	return fh, true
}

// filePolicy is the CSP for an uploaded file: scripts never run. Video and audio also
// keep their own origin, because the browser's built-in player page requests the file
// itself, and from a sandboxed (null) origin that request fails CORS and nothing plays.
// nosniff keeps such a file media-only, so allow-same-origin gives it nothing to run.
func filePolicy(contentType string) string {
	if strings.HasPrefix(contentType, "video/") || strings.HasPrefix(contentType, "audio/") {
		return "sandbox allow-same-origin"
	}
	return "sandbox"
}

// serveBytes sends the file itself. Text is always text/plain. download adds Content-Disposition.
func (s *server) serveBytes(w http.ResponseWriter, r *http.Request, f store.File, route string, download bool) {
	fh, ok := s.openCounted(w, r, f, route)
	if !ok {
		return
	}
	defer fh.Close()
	h := w.Header()
	if f.Kind == "text" {
		h.Set("Content-Type", "text/plain; charset=utf-8")
		if !strings.HasPrefix(r.URL.Path, "/raw/") { // the route also serves the HTML viewer for this URL
			h.Set("Vary", "Accept")
		}
	} else {
		h.Set("Content-Type", f.Mime)
	}
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", filePolicy(h.Get("Content-Type")))
	setFileCache(h, f)
	keep := f.KeepName && f.OriginalName != ""
	name := f.Name
	if keep {
		name = f.OriginalName
	}
	switch {
	case download:
		h.Set("Content-Disposition", contentDisposition("attachment", name))
	case keep:
		h.Set("Content-Disposition", contentDisposition("inline", name))
	}
	s.mirrorRawCookie(w, r, f)
	http.ServeContent(w, r, "", f.CreatedAt, fh)
}

// contentDisposition is a header-safe Content-Disposition: control characters (CR/LF) and
// non-ASCII names are percent-encoded as RFC 2231 filename*, quotes are escaped. An empty
// name gives the bare disposition.
func contentDisposition(disposition, name string) string {
	if name == "" {
		return disposition
	}
	if v := mime.FormatMediaType(disposition, map[string]string{"filename": name}); v != "" {
		return v
	}
	return disposition // ponytail: unreachable for these fixed dispositions; never send an empty header
}

func setFileCache(h http.Header, f store.File) {
	if f.ExpiresAt == nil && f.MaxViews == nil && f.PasswordHash == nil {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-store")
	}
}

// unlockExpiry parses cookie vu_<name> ("<unix expiry>.<hex mac>") and returns the expiry.
// ok is false when the cookie is missing or the expiry is not a number.
func unlockExpiry(r *http.Request, name string) (exp int64, c *http.Cookie, ok bool) {
	c, err := r.Cookie("vu_" + name)
	if err != nil {
		return 0, nil, false
	}
	expiry, _, found := strings.Cut(c.Value, ".")
	if !found || !digits(expiry) {
		return 0, nil, false
	}
	n, err := strconv.ParseInt(expiry, 10, 64)
	if err != nil {
		return 0, nil, false
	}
	return n, c, true
}

// mirrorRawCookie copies a valid unlock cookie onto /raw/<name>. The original cookie's Path
// is <route>/<name>, so a browser that just opened the viewer would otherwise not send it.
func (s *server) mirrorRawCookie(w http.ResponseWriter, r *http.Request, f store.File) {
	if f.PasswordHash == nil {
		return
	}
	exp, c, ok := unlockExpiry(r, f.Name)
	if !ok {
		return
	}
	maxAge := int(exp - s.Now().Unix())
	if maxAge < 1 {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: c.Name, Value: c.Value, Path: "/raw/" + url.PathEscape(f.Name),
		MaxAge: maxAge, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
}

// continuesRange reports whether a GET is a later piece of a fetch and so not a view: exactly one
// Range header holding one range "bytes=<start>-[<end>]" with start > 0. No Range, bytes=0-,
// suffix ranges (bytes=-N), several ranges and malformed values all count as views.
func continuesRange(vals []string) bool {
	if len(vals) != 1 {
		return false
	}
	spec, ok := strings.CutPrefix(vals[0], "bytes=")
	if !ok {
		return false
	}
	start, end, ok := strings.Cut(spec, "-")
	if !ok || !digits(start) || (end != "" && !digits(end)) {
		return false
	}
	n, err := strconv.ParseInt(start, 10, 64)
	return err == nil && n > 0
}

func digits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// unlockFile handles the password form, POST <route>/<name>. It is a plain form post: no session and
// no X-Requested-With (ruling R2). Wrong guesses are throttled per file name and client IP.
// The unlock cookie is scoped to the route at the time of unlocking.
func (s *server) unlockFile(w http.ResponseWriter, r *http.Request, name, route string) {
	f, ok := s.liveFile(w, r, name)
	if !ok {
		return
	}
	path := route + "/" + url.PathEscape(f.Name)
	if f.PasswordHash == nil {
		http.Redirect(w, r, path, http.StatusSeeOther)
		return
	}
	// The whole (bounded) form is read before any reservation, so a slow sender holds nothing.
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	password := r.PostFormValue("password")
	key := f.Name + "|" + s.clientKey(r)
	wait, ok := s.unlockThrottle.Begin(key)
	if !ok {
		s.renderPassword(w, http.StatusTooManyRequests,
			fmt.Sprintf("Too many attempts. Try again in %d minutes.", int((wait+time.Minute-1)/time.Minute)), "")
		return
	}
	release, ok := s.hashSlot(r)
	if !ok {
		s.unlockThrottle.Cancel(key)
		s.renderPassword(w, http.StatusTooManyRequests, hashBusy, "")
		return
	}
	success := CheckPassword(password, *f.PasswordHash)
	release()
	s.unlockThrottle.Done(key, success)
	if !success {
		s.renderPassword(w, http.StatusUnauthorized, "Wrong password.", "")
		return
	}
	expiry := strconv.FormatInt(s.Now().Add(unlockTTL).Unix(), 10)
	mac, err := s.unlockMAC(r, f, expiry)
	if err != nil {
		s.Logger.Printf("unlock %s: %v", f.Name, err)
		plain(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "vu_" + f.Name, Value: expiry + "." + hex.EncodeToString(mac), Path: path,
		MaxAge: int(unlockTTL.Seconds()), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, path, http.StatusSeeOther)
}

// unlockMAC is HMAC-SHA256(secret, id|expiry|password hash|name), expiry in unix seconds: a cookie
// stops working when the password changes or the name is reused by another file.
func (s *server) unlockMAC(r *http.Request, f store.File, expiry string) ([]byte, error) {
	secret, err := s.Store.Setting(r.Context(), "secret")
	if err != nil {
		return nil, err
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(strconv.FormatInt(f.ID, 10) + "|" + expiry + "|" + *f.PasswordHash + "|" + f.Name))
	return m.Sum(nil), nil
}

// unlocked checks the cookie "<unix expiry>.<hex mac>": not yet expired (per Deps.Now) and signed.
func (s *server) unlocked(r *http.Request, f store.File) bool {
	exp, c, ok := unlockExpiry(r, f.Name)
	if !ok || s.Now().Unix() >= exp {
		return false
	}
	expiry, sig, found := strings.Cut(c.Value, ".")
	if !found {
		return false
	}
	got, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	want, err := s.unlockMAC(r, f, expiry)
	if err != nil {
		s.Logger.Printf("unlock check %s: %v", f.Name, err)
		return false
	}
	return hmac.Equal(got, want)
}

func (s *server) renderPassword(w http.ResponseWriter, status int, msg, action string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
	w.WriteHeader(status)
	if err := passwordPage.Execute(w, struct{ Error, Action string }{msg, action}); err != nil {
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
