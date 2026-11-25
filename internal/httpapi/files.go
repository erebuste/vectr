package httpapi

import (
	"errors"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/tagged/vectr/internal/store"
)

type fileReply struct {
	Name         string     `json:"name"`
	OriginalName string     `json:"originalName"`
	URL          string     `json:"url"`
	Kind         string     `json:"kind"`
	Mime         string     `json:"mime"`
	Size         int64      `json:"size"`
	Application  *string    `json:"application"`
	CreatedAt    time.Time  `json:"createdAt"`
	DurationMS   *int       `json:"durationMs"`
	Thumb        bool       `json:"thumb"`
	HasPassword  bool       `json:"hasPassword"`
	ExpiresAt    *time.Time `json:"expiresAt"`
	MaxViews     *int       `json:"maxViews"`
	Views        int        `json:"views"`
}

func validFileKind(kind string) bool {
	switch kind {
	case "", "image", "gif", "video", "text", "other":
		return true
	default:
		return false
	}
}

func (s *server) filesFailed(w http.ResponseWriter, operation string, err error) {
	s.Logger.Printf("files %s: %v", operation, err)
	writeError(w, http.StatusInternalServerError, "Something went wrong.")
}

func (s *server) listFiles(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	q := store.FileQuery{UserID: userFrom(r).ID, Kind: params.Get("kind"), Sort: params.Get("sort"), Q: params.Get("q"), Cursor: params.Get("cursor"), Limit: 60}
	if !validFileKind(q.Kind) {
		writeError(w, http.StatusBadRequest, "Unknown kind.")
		return
	}
	if q.Sort == "" {
		q.Sort = "date"
	}
	if q.Sort != "date" && q.Sort != "application" {
		writeError(w, http.StatusBadRequest, "Unknown sort.")
		return
	}
	if before := params.Get("before"); before != "" {
		at, err := time.Parse(time.RFC3339Nano, before)
		if err != nil || q.Sort != "date" {
			writeError(w, http.StatusBadRequest, "The before date is not valid.")
			return
		}
		q.Before = &at
	}
	if limit := params.Get("limit"); limit != "" {
		n, err := strconv.ParseInt(limit, 10, 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			writeError(w, http.StatusBadRequest, "The limit is not valid.")
			return
		}
		if n < 1 {
			n = 1
		}
		if n > 200 {
			n = 200
		}
		q.Limit = int(n)
	}
	files, next, err := s.Store.ListFiles(r.Context(), q)
	if errors.Is(err, store.ErrInvalidCursor) {
		writeError(w, http.StatusBadRequest, "The cursor is not valid.")
		return
	}
	if err != nil {
		s.filesFailed(w, "list", err)
		return
	}
	base, err := s.linkBase(r.Context(), userFrom(r), "")
	if err != nil {
		s.filesFailed(w, "link base", err)
		return
	}
	settings := s.settings(r.Context())
	if settings.MaxUploadBytes < 1 {
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	reply := struct {
		Files []fileReply `json:"files"`
		Next  *string     `json:"next"`
	}{Files: make([]fileReply, 0, len(files))}
	if next != "" {
		reply.Next = &next
	}
	for _, f := range files {
		reply.Files = append(reply.Files, fileReply{
			Name: f.Name, OriginalName: f.OriginalName, URL: linkReply(base, settings.Route, f.Name)["url"],
			Kind: f.Kind, Mime: f.Mime, Size: f.Size, Application: f.Application, CreatedAt: f.CreatedAt,
			DurationMS: f.DurationMS, Thumb: f.ThumbState == "done", HasPassword: f.PasswordHash != nil,
			ExpiresAt: f.ExpiresAt, MaxViews: f.MaxViews, Views: f.Views,
		})
	}
	writeJSON(w, http.StatusOK, reply)
}

func (s *server) fileCounts(w http.ResponseWriter, r *http.Request) {
	counts, err := s.Store.CountByKind(r.Context(), userFrom(r).ID, r.URL.Query().Get("q"))
	if err != nil {
		s.filesFailed(w, "counts", err)
		return
	}
	writeJSON(w, http.StatusOK, counts)
}

func (s *server) fileGroups(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	by, kind, tz := params.Get("by"), params.Get("kind"), params.Get("tz")
	switch by {
	case "week", "month", "year", "application":
	default:
		writeError(w, http.StatusBadRequest, "Unknown grouping.")
		return
	}
	if !validFileKind(kind) {
		writeError(w, http.StatusBadRequest, "Unknown kind.")
		return
	}
	if tz == "" {
		tz = "UTC"
	}
	if _, err := time.LoadLocation(tz); err != nil || tz == "Local" {
		writeError(w, http.StatusBadRequest, "Unknown time zone.")
		return
	}
	groups, err := s.Store.GroupFiles(r.Context(), userFrom(r).ID, by, kind, params.Get("q"), tz)
	if err != nil {
		s.filesFailed(w, "groups", err)
		return
	}
	if groups == nil {
		groups = []store.Group{}
	}
	writeJSON(w, http.StatusOK, groups)
}

func mayManageFile(r *http.Request, f store.File) bool {
	u := userFrom(r)
	return f.UserID == u.ID || u.Role == "admin"
}

func (s *server) deleteFile(w http.ResponseWriter, r *http.Request) {
	s.Storage.LockFiles()
	defer s.Storage.UnlockFiles()
	f, err := s.Store.FileByName(r.Context(), r.PathValue("name"))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.filesFailed(w, "delete lookup", err)
		return
	}
	if err != nil || !mayManageFile(r, f) {
		writeError(w, http.StatusNotFound, "Not found.")
		return
	}
	if err := s.Store.DeleteFile(r.Context(), f.ID); err != nil {
		s.filesFailed(w, "delete", err)
		return
	}
	if err := s.Storage.Remove(f.Name); err != nil {
		s.Logger.Printf("files delete: remove %s: %v", f.Name, err)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) serveThumb(w http.ResponseWriter, r *http.Request) {
	s.serveDerivative(w, r, "thumb")
}

func (s *server) servePreview(w http.ResponseWriter, r *http.Request) {
	s.serveDerivative(w, r, "preview")
}

// serveOwnerRaw sends the stored bytes for the panel's GIF hover: no view count, no password.
func (s *server) serveOwnerRaw(w http.ResponseWriter, r *http.Request) {
	s.serveDerivative(w, r, "raw")
}

// serveDerivative uses the stored name only after checking session ownership. Public file
// passwords and view counters do not apply to the owner's private panel previews.
func (s *server) serveDerivative(w http.ResponseWriter, r *http.Request, what string) {
	f, err := s.Store.FileByName(r.Context(), r.PathValue("name"))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.Logger.Printf("thumbnail lookup: %v", err)
		plain(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	if err != nil || (what != "raw" && f.ThumbState != "done") || !mayManageFile(r, f) {
		notFound(w)
		return
	}
	var path, contentType string
	switch what {
	case "thumb":
		path, contentType = s.Storage.ThumbPath(f.Name), "image/jpeg"
	case "preview":
		path, contentType = s.Storage.PreviewPath(f.Name), "video/mp4"
	default:
		path, contentType = s.Storage.FilePath(f.Name), f.Mime
		w.Header().Set("Content-Security-Policy", filePolicy(f.Mime))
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
