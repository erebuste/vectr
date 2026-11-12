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
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/tagged/vectr/internal/gps"
	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
)

// UploadOptions are an upload's resolved options (resolveOptions). The JSON form (kept in
// uploads.options until a split upload completes) holds PasswordHash, never Password.
type UploadOptions struct {
	Expires      *time.Duration `json:"expires,omitempty"`
	MaxViews     *int           `json:"maxViews,omitempty"`
	Password     string         `json:"-"`
	PasswordHash string         `json:"passwordHash,omitempty"` // used instead of hashing Password when set
	Application  string         `json:"application,omitempty"`
	Domain       string         `json:"domain,omitempty"` // the link's origin; a split upload re-checks it at completion
	NameFormat   string         `json:"nameFormat,omitempty"`
	Convert      string         `json:"convert,omitempty"`
	KeepName     bool           `json:"keepName,omitempty"`
	Purpose      string         `json:"purpose,omitempty"` // "import": a split upload of an export zip to import
}

const nameAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// randomName is n characters uniform over [A-Za-z0-9]: bytes >= 248 (= 4*62) are dropped so
// the modulo has no bias.
func randomName(n int) string {
	name := make([]byte, 0, n)
	buf := make([]byte, 16)
	for len(name) < n {
		rand.Read(buf) // never fails (Go 1.24+)
		for _, b := range buf {
			if b < 248 && len(name) < n {
				name = append(name, nameAlphabet[b%62])
			}
		}
	}
	return string(name)
}

// parseOptions reads the X-Vectr-* headers; msg is the refusal text for a bad one.
func parseOptions(h http.Header) (o requested, msg string) {
	if v := h.Get("X-Vectr-Expires"); v != "" {
		if _, ok := parseExpires(v); !ok && v != "never" {
			return o, "X-Vectr-Expires is not a valid duration."
		}
		o.Expires = v
	}
	if v := h.Get("X-Vectr-Max-Views"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > math.MaxInt32 {
			return o, "X-Vectr-Max-Views is not a valid view limit."
		}
		o.MaxViews = &n
	}
	var ok bool
	if o.NameFormat, ok = enumHeader(h, "X-Vectr-Name-Format", nameFormats); !ok {
		return o, "X-Vectr-Name-Format is not valid."
	}
	if o.Convert, ok = enumHeader(h, "X-Vectr-Convert", convertTargets); !ok {
		return o, "X-Vectr-Convert is not valid."
	}
	keep, ok := enumHeader(h, "X-Vectr-Keep-Name", []string{"on", "off"})
	if !ok {
		return o, "X-Vectr-Keep-Name is not valid."
	}
	if keep != "" {
		o.KeepName = new(keep == "on")
	}
	if values, present := h["X-Vectr-Domain"]; present { // sent but empty is refused, not ignored
		origin, err := store.NormalizeOrigin(values[0])
		if len(values) != 1 || err != nil {
			return o, "X-Vectr-Domain is not valid."
		}
		o.Domain = origin
	}
	o.Password = h.Get("X-Vectr-Password")
	o.Application = h.Get("X-Vectr-Application")
	return o, ""
}

// enumHeader is the value of header name, "" when it was not sent; ok is false when it was
// sent empty, more than once, or with a value outside allowed.
func enumHeader(h http.Header, name string, allowed []string) (v string, ok bool) {
	values, present := h[name]
	if !present {
		return "", true
	}
	return values[0], len(values) == 1 && slices.Contains(allowed, values[0])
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

// upload streams the multipart field "file" to disk; the body is never held in memory.
func (s *server) upload(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	settings := s.settings(ctx)
	limit := settings.MaxUploadBytes
	if limit < 1 {
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	if !s.allowUpload(w, r, settings.RateLimit) {
		return
	}
	opts, ok := s.uploadOptions(w, r, settings)
	if !ok {
		return
	}
	part := firstFilePart(r)
	if part == nil {
		writeError(w, http.StatusBadRequest, "No file was sent.")
		return
	}
	if msg := DisabledExt(part.FileName(), settings.DisabledExt); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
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
	f, err := s.finalize(ctx, userFrom(r), tmp, part.FileName(), n, opts, settings)
	if err != nil {
		s.saveFailed(w, "finalize", err)
		return
	}
	uploaded(w, opts.Domain, settings.Route, f)
}

// uploaded is the reply to a finished upload, single-request or split.
func uploaded(w http.ResponseWriter, base, route string, f store.File) {
	writeJSON(w, http.StatusOK, linkReply(base, route, f.Name))
}

func linkReply(base, route, name string) map[string]string {
	return map[string]string{"url": base + route + "/" + name, "name": name}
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

// convertTargetMime maps each conversion target to its MIME type; "off" and "" (split uploads
// created before conversion existed) are absent, so they convert nothing.
var convertTargetMime = map[string]string{"png": "image/png", "jpg": "image/jpeg", "webp": "image/webp"}

// finalize is the one place a stored upload (tmpPath, already in TmpDir) becomes a file: it
// picks the extension and MIME type, inserts the row under a name in opts.NameFormat (st is
// the request's settings snapshot) and moves the file into place. On any error the temp file
// is removed and no row remains.
func (s *server) finalize(ctx context.Context, user store.User, tmpPath, originalName string, size int64,
	opts UploadOptions, st store.ServerSettings) (store.File, error) {
	ctx = context.WithoutCancel(ctx) // the bytes are on disk: a client hanging up must not strand a row
	fail := func(err error) (store.File, error) {
		os.Remove(tmpPath)
		return store.File{}, err
	}
	ext := fileExt(originalName)
	mt, err := DetectMime(tmpPath, originalName, st.AssumeMime)
	if err != nil {
		return fail(err)
	}
	kind := KindOf(mt, originalName)
	if st.StripGPS && kind == "image" {
		if _, err := gps.Strip(tmpPath); err != nil { // the file is stored as uploaded
			s.Logger.Printf("upload: remove GPS from %q: %v", originalName, err)
		}
	}
	if target, ok := convertTargetMime[opts.Convert]; ok && kind == "image" && mt != target {
		out, err := s.Convert(ctx, tmpPath, filepath.Dir(tmpPath), opts.Convert)
		var info os.FileInfo
		if err == nil {
			if info, err = os.Stat(out); err == nil && info.Size() > st.MaxUploadBytes {
				err = fmt.Errorf("output is %s, over the upload limit", HumanSize(info.Size()))
			}
			if err != nil {
				os.Remove(out)
			}
		}
		if err != nil { // the file is stored as uploaded
			s.Logger.Printf("upload: convert %q to %s: %v", originalName, opts.Convert, err)
		} else {
			os.Remove(tmpPath)
			tmpPath, mt, size = out, target, info.Size()
			if i := strings.LastIndex(originalName, "."); i >= 0 && ext != "" {
				originalName = originalName[:i]
			}
			ext = "." + opts.Convert
			originalName += ext
		}
	}
	now := s.Now()
	nf := store.NewFile{UserID: user.ID, OriginalName: originalName, Mime: mt, Kind: kind,
		Size: size, MaxViews: opts.MaxViews, KeepName: opts.KeepName, CreatedAt: &now}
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
	// Publish the row and bytes together from maintenance's point of view.
	s.Storage.LockFiles()
	defer s.Storage.UnlockFiles()
	for try := 0; try < 10; try++ {
		nf.Name = s.candidateName(opts.NameFormat, originalName, ext, try, st)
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

// DetectMime is the file's MIME type. With assumeMime (the "Assume MIME types" setting) name's
// extension wins and the content at path is sniffed only when the extension says nothing;
// without it the content wins and the extension is used only when the content is not recognised.
func DetectMime(path, name string, assumeMime bool) (string, error) {
	var byExt string
	if ext := fileExt(name); ext != "" {
		byExt = mime.TypeByExtension(ext)
	}
	if assumeMime && byExt != "" {
		return byExt, nil
	}
	sniffed, err := sniff(path)
	if err == nil && sniffed == "application/octet-stream" && byExt != "" {
		return byExt, nil
	}
	return sniffed, err
}

// DisabledExt is the refusal for a name ending in one of the server's disabled extensions
// (case ignored, as are spaces and a leading dot in the list), else "".
func DisabledExt(name string, list []string) string {
	name = strings.ToLower(name)
	for _, ext := range list {
		ext = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
		if ext != "" && strings.HasSuffix(name, "."+ext) {
			return "Files ending in ." + ext + " are not allowed on this server."
		}
	}
	return ""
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
