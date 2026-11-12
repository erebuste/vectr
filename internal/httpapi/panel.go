package httpapi

import (
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// panel serves the embedded single-page app. A real file is returned as-is
// (never a directory listing). Anything else, including a refresh of a client
// route, is index.html. GET and HEAD only; the caller (panelFallback) keeps
// panelExcluded paths away from it.
func (s *server) panel(w http.ResponseWriter, r *http.Request) {
	name := panelRel(r.URL.Path)
	if name != "" && name != "index.html" {
		if f, info, err := openPanel(s.Panel, name); err == nil {
			defer f.Close()
			servePanel(w, r, name, f, info)
			return
		}
	}
	f, info, err := openPanel(s.Panel, "index.html")
	if err != nil {
		plain(w, http.StatusNotFound, "The web panel is not built into this binary.")
		return
	}
	defer f.Close()
	servePanel(w, r, "index.html", f, info)
}

func (s *server) apiNotFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "Not found.")
}

// fixedPath reports whether p belongs to the mux's own routes: /api, /raw and /healthz.
func fixedPath(p string) bool {
	return under(p, "/api") || under(p, "/raw") || p == "/healthz"
}

// panelExcluded keeps the current and every retired file route out of the panel,
// so links on an old route 404 plainly.
func panelExcluded(p, route string, retired []string) bool {
	if fixedPath(p) || under(p, route) {
		return true
	}
	for _, old := range retired {
		if under(p, old) {
			return true
		}
	}
	return false
}

func under(p, prefix string) bool {
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

func panelRel(urlPath string) string {
	rel := strings.TrimPrefix(path.Clean("/"+urlPath), "/")
	if rel == "." || rel == "" || rel == ".." || strings.HasPrefix(rel, "../") {
		return ""
	}
	return rel
}

func openPanel(fsys fs.FS, name string) (fs.File, fs.FileInfo, error) {
	if fsys == nil {
		return nil, nil, fs.ErrNotExist
	}
	f, err := fsys.Open(name)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		f.Close()
		if err == nil {
			err = fs.ErrNotExist
		}
		return nil, nil, err
	}
	return f, info, nil
}

// panelCSP: everything the panel loads is same-origin; inline styles stay allowed for the UI library.
const panelCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; " +
	"media-src 'self' blob:; font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; " +
	"form-action 'self'; frame-ancestors 'none'"

func servePanel(w http.ResponseWriter, r *http.Request, name string, f fs.File, info fs.FileInfo) {
	h := w.Header()
	h.Set("Content-Security-Policy", panelCSP)
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	if name == "index.html" {
		w.Header().Set("Cache-Control", "no-cache")
	} else if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	body, err := panelSeeker(f)
	if err != nil {
		plain(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	http.ServeContent(w, r, name, info.ModTime(), body)
}

func panelSeeker(f fs.File) (io.ReadSeeker, error) {
	if rs, ok := f.(io.ReadSeeker); ok {
		return rs, nil
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(b), nil
}
