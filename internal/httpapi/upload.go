package httpapi

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
)

// UploadOptions are the optional per-upload settings (spec §6). The JSON form (kept in
// uploads.options until a split upload completes) holds PasswordHash, never Password.
type UploadOptions struct {
	Expires      *time.Duration `json:"expires,omitempty"`
	MaxViews     *int           `json:"maxViews,omitempty"`
	Password     string         `json:"-"`
	PasswordHash string         `json:"passwordHash,omitempty"` // used instead of hashing Password when set
	Application  string         `json:"application,omitempty"`
}

const nameAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// randomName is 8 characters uniform over [A-Za-z0-9]: bytes >= 248 (= 4*62) are dropped so
// the modulo has no bias.
func randomName() string {
	name := make([]byte, 0, 8)
	buf := make([]byte, 16)
	for len(name) < 8 {
		rand.Read(buf) // never fails (Go 1.24+)
		for _, b := range buf {
			if b < 248 && len(name) < 8 {
				name = append(name, nameAlphabet[b%62])
			}
		}
	}
	return string(name)
}

// parseOptions reads the X-Vectr-* headers; msg is the refusal text for a bad one.
func parseOptions(h http.Header) (o UploadOptions, msg string) {
	if v := h.Get("X-Vectr-Expires"); v != "" {
		d, ok := parseExpires(v)
		if !ok {
			return o, "X-Vectr-Expires is not a valid duration."
		}
		o.Expires = &d
	}
	if v := h.Get("X-Vectr-Max-Views"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > math.MaxInt32 {
			return o, "X-Vectr-Max-Views is not a valid view limit."
		}
		o.MaxViews = &n
	}
	o.Password = h.Get("X-Vectr-Password")
	o.Application = h.Get("X-Vectr-Application")
	return o, ""
}

var daysRe = regexp.MustCompile(`^\d+(\.\d+)?d$`)

// parseExpires is a positive Go duration, or a whole value in days such as "7d" or "1.5d".
func parseExpires(v string) (time.Duration, bool) {
	days := daysRe.MatchString(v)
	if days {
		v = strings.TrimSuffix(v, "d") + "h"
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 || (days && d > math.MaxInt64/24) {
		return 0, false
	}
	if days {
		d *= 24
	}
	return d, true
}

// HumanSize is n in 1024-based units with at most one decimal: "10 B", "1.5 MB", "10 GB".
func HumanSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	v := float64(n)
	unit := 0
	units := []string{"KB", "MB", "GB", "TB", "PB", "EB"}
	for v /= 1024; v >= 1024 && unit < len(units)-1; v /= 1024 {
		unit++
	}
	return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0") + " " + units[unit]
}

func (s *server) maxUploadBytes(ctx context.Context) (int64, error) {
	v, err := s.Store.Setting(ctx, "max_upload_bytes")
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(v, 10, 64)
}

// upload streams the multipart field "file" to disk; the body is never held in memory.
func (s *server) upload(w http.ResponseWriter, r *http.Request) {
	opts, msg := parseOptions(r.Header)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	ctx := r.Context()
	base, err := s.Store.Setting(ctx, "link_base_url")
	if err != nil {
		s.saveFailed(w, "read link_base_url", err)
		return
	}
	limit, err := s.maxUploadBytes(ctx)
	if err != nil {
		s.saveFailed(w, "read max_upload_bytes", err)
		return
	}
	part := firstFilePart(r)
	if part == nil {
		writeError(w, http.StatusBadRequest, "No file was sent.")
		return
	}
	tmp, n, err := s.Storage.SaveTemp(part, limit)
	if errors.Is(err, storage.ErrTooBig) {
		tooBig(w, limit)
		return
	}
	if err != nil {
		s.saveFailed(w, "save", err)
		return
	}
	f, err := s.finalize(ctx, userFrom(r), tmp, part.FileName(), n, opts)
	if err != nil {
		s.saveFailed(w, "finalize", err)
		return
	}
	uploaded(w, base, f)
}

// uploaded is the reply to a finished upload, single-request or split.
func uploaded(w http.ResponseWriter, base string, f store.File) {
	writeJSON(w, http.StatusOK, linkReply(base, f.Name))
}

func linkReply(base, name string) map[string]string {
	return map[string]string{"url": strings.TrimRight(base, "/") + "/i/" + name, "name": name}
}

func tooBig(w http.ResponseWriter, limit int64) {
	writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("File is larger than the limit of %s.", HumanSize(limit)))
}

// firstFilePart returns the first multipart part named "file", or nil.
func firstFilePart(r *http.Request) *multipart.Part {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil
	}
	for {
		p, err := mr.NextPart()
		if err != nil {
			return nil
		}
		if p.FormName() == "file" {
			return p
		}
	}
}

func (s *server) saveFailed(w http.ResponseWriter, what string, err error) {
	s.Logger.Printf("upload: %s: %v", what, err)
	if errors.Is(err, syscall.ENOSPC) {
		writeError(w, http.StatusInsufficientStorage, "The server is out of disk space.")
		return
	}
	writeError(w, http.StatusInternalServerError, "The file could not be saved.")
}

var extRe = regexp.MustCompile(`^[a-z0-9]{1,10}$`)

// finalize is the one place a stored upload (tmpPath, already in TmpDir) becomes a file: it
// picks the extension and MIME type, inserts the row under a fresh random name and moves the
// file into place. On any error the temp file is removed and no row remains.
func (s *server) finalize(ctx context.Context, user store.User, tmpPath, originalName string, size int64,
	opts UploadOptions) (store.File, error) {
	ctx = context.WithoutCancel(ctx) // the bytes are on disk: a client hanging up must not strand a row
	fail := func(err error) (store.File, error) {
		os.Remove(tmpPath)
		return store.File{}, err
	}
	ext := fileExt(originalName)
	mt, err := DetectMime(tmpPath, originalName)
	if err != nil {
		return fail(err)
	}
	now := s.Now()
	nf := store.NewFile{UserID: user.ID, OriginalName: originalName, Mime: mt, Kind: KindOf(mt, originalName),
		Size: size, MaxViews: opts.MaxViews, CreatedAt: &now}
	if opts.Expires != nil {
		t := now.Add(*opts.Expires)
		nf.ExpiresAt = &t
	}
	if opts.PasswordHash == "" && opts.Password != "" {
		hash, err := HashPassword(opts.Password)
		if err != nil {
			return fail(err)
		}
		opts.PasswordHash = hash
	}
	if opts.PasswordHash != "" {
		nf.PasswordHash = &opts.PasswordHash
	}
	if opts.Application != "" {
		nf.Application = &opts.Application
	}
	var f store.File
	for try := 0; try < 5; try++ {
		nf.Name = s.NewName() + ext
		if f, err = s.Store.InsertFile(ctx, nf); !errors.Is(err, store.ErrTaken) {
			break
		}
	}
	if err != nil {
		return fail(err)
	}
	if err := s.Rename(tmpPath, s.Storage.FilePath(f.Name)); err != nil {
		if derr := s.Store.DeleteFile(ctx, f.ID); derr != nil {
			s.Logger.Printf("upload: delete row %s after failed rename: %v", f.Name, derr)
		}
		return fail(err)
	}
	if s.Thumbs != nil && (f.Kind == "image" || f.Kind == "gif" || f.Kind == "video") {
		s.Thumbs.Enqueue(f.ID)
	}
	return f, nil
}

// fileExt is name's lower-cased extension with its dot, or "" when it has none Vectr accepts.
func fileExt(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		if e := strings.ToLower(name[i+1:]); extRe.MatchString(e) {
			return "." + e
		}
	}
	return ""
}

// DetectMime is the MIME type for name's extension, else sniffed from the file at path.
func DetectMime(path, name string) (string, error) {
	if ext := fileExt(name); ext != "" {
		if mt := mime.TypeByExtension(ext); mt != "" {
			return mt, nil
		}
	}
	return sniff(path)
}

// sniff detects the MIME type from the first 512 bytes; the client's Content-Type is never used.
func sniff(path string) (string, error) {
	fh, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer fh.Close()
	buf := make([]byte, 512)
	n, err := io.ReadFull(fh, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return "", err
	}
	return http.DetectContentType(buf[:n]), nil
}
