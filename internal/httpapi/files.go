package httpapi

import (
	"errors"
	"net/http"
	"os"

	"github.com/tagged/vectr/internal/store"
)

func (s *server) serveThumb(w http.ResponseWriter, r *http.Request) {
	s.serveDerivative(w, r, false)
}

func (s *server) servePreview(w http.ResponseWriter, r *http.Request) {
	s.serveDerivative(w, r, true)
}

// serveDerivative uses the stored name only after checking session ownership. Public file
// passwords and view counters do not apply to the owner's private panel previews.
func (s *server) serveDerivative(w http.ResponseWriter, r *http.Request, preview bool) {
	f, err := s.Store.FileByName(r.Context(), r.PathValue("name"))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.Logger.Printf("thumbnail lookup: %v", err)
		plain(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	u := userFrom(r)
	if err != nil || f.ThumbState != "done" || (f.UserID != u.ID && u.Role != "admin") {
		notFound(w)
		return
	}
	path, contentType := s.Storage.ThumbPath(f.Name), "image/jpeg"
	if preview {
		path, contentType = s.Storage.PreviewPath(f.Name), "video/mp4"
	}
	fh, err := os.Open(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			s.Logger.Printf("thumbnail open %s: %v", f.Name, err)
		}
		notFound(w)
		return
	}
	defer fh.Close()
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", f.CreatedAt, fh)
}
