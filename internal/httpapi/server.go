// Package httpapi holds the HTTP routes.
package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/tagged/vectr/internal/actions"
	"github.com/tagged/vectr/internal/config"
	"github.com/tagged/vectr/internal/convert"
	"github.com/tagged/vectr/internal/jobs"
	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
)

// Deps is everything the handlers need. Later optional fields: nil means the default.
type Deps struct {
	Store        *store.Store
	Storage      *storage.Storage
	Config       config.Config
	Now          func() time.Time
	Logger       *log.Logger                         // nil: log.Default()
	NewName      func() string                       // nil: random characters (random format) or words (gfycat format)
	Rename       func(oldPath, newPath string) error // nil: os.Rename
	RemoveAll    func(path string) error             // nil: os.RemoveAll
	Thumbs       actions.ThumbQueue                  // nil: thumbnail generation disabled
	Panel        fs.FS                               // nil, or an FS with no index.html: panel is not built in
	Jobs         *jobs.Runner                        // registered here; caller owns Run and shutdown
	ExportWriter func(io.Writer) io.Writer           // nil: write directly to disk; seam for disk failures

	// Convert writes src as target into a new file in dstDir. nil: convert.Image
	Convert func(ctx context.Context, src, dstDir, target string) (string, error)

	// The panel's imports, run as jobs. cmd/vectr wires vectrimport.Import and zipline.ImportFrom
	// (those packages import this one). nil: that import is unavailable.
	ImportVectr   func(ctx context.Context, zipPath string, userID int64, settings store.ServerSettings, room int64) (any, error)
	ImportZipline func(ctx context.Context, z ZiplineImport) (any, error)
	FreeBytes     func(dir string) (int64, error) // nil: the file system's free space; seam for tests

	// HashSlots bounds concurrent argon2id work (64 MiB each). nil: runtime.NumCPU() slots; seam for tests
	HashSlots chan struct{}
	// BodyIdleTimeout is the longest wait for more of a request body. 0: 2 minutes
	BodyIdleTimeout time.Duration
}

type server struct {
	Deps
	throttle         *Throttle // sign-in, keyed by username and client address
	accountThrottle  *Throttle // sign-in, keyed by username only: softer (10 free, 5 min cap)
	unlockThrottle   *Throttle // password-protected files
	registerThrottle *Throttle // invite codes, keyed by client IP
	passwordThrottle *Throttle // current password on password change, keyed by user ID
	uploadLimiter    *windowLimiter
	guessLimiter     *windowLimiter
	loginLimiter     *windowLimiter // failed sign-ins per client IP, any username
	actions          *actions.Service
	completing       keyedMutex // serializes completes per split upload id
	settingsMu       sync.Mutex
	settingsCache    *store.ServerSettings
	importSecrets    sync.Map // Zipline import job ref → database URL: kept in memory only, never stored
}

func New(d Deps) http.Handler {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Logger == nil {
		d.Logger = log.Default()
	}
	if d.Rename == nil {
		d.Rename = os.Rename
	}
	if d.RemoveAll == nil {
		d.RemoveAll = os.RemoveAll
	}
	if d.Convert == nil {
		d.Convert = convert.Image
	}
	if d.Config.ImportRoot == "" {
		d.Config.ImportRoot = config.DefaultImportRoot
	}
	if d.BodyIdleTimeout == 0 {
		d.BodyIdleTimeout = 2 * time.Minute
	}
	if d.HashSlots == nil {
		d.HashSlots = make(chan struct{}, runtime.NumCPU())
	}
	if d.FreeBytes == nil {
		d.FreeBytes = freeBytes
	}
	s := &server{Deps: d, throttle: NewThrottle(d.Now), unlockThrottle: NewThrottle(d.Now), registerThrottle: NewThrottle(d.Now)}
	s.passwordThrottle = NewThrottle(d.Now)
	s.accountThrottle = NewThrottle(d.Now)
	s.accountThrottle.free, s.accountThrottle.max = 10, 5*time.Minute
	if s.Jobs != nil {
		s.Jobs.Register("export", s.buildExport)
		s.Jobs.Register("import-vectr", s.runVectrImport)
		s.Jobs.Register("import-zipline", s.runZiplineImport)
	}
	s.actions = actions.New(s.Store, s.Storage, s.Thumbs, s.Now)
	if s.Jobs != nil {
		s.actions.Register(s.Jobs)
	}
	s.uploadLimiter, s.guessLimiter, s.loginLimiter = newWindowLimiter(d.Now), newWindowLimiter(d.Now), newWindowLimiter(d.Now)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("POST /api/login", requireXHR(s.login))
	mux.HandleFunc("POST /api/register", requireXHR(s.register))
	mux.HandleFunc("POST /api/admin/invites", s.requireAdmin(s.createInvite))
	mux.HandleFunc("GET /api/admin/invites", s.requireAdmin(s.listInvites))
	mux.HandleFunc("DELETE /api/admin/invites/{code}", s.requireAdmin(s.deleteInvite))
	mux.HandleFunc("GET /api/admin/users", s.requireAdmin(s.listUsers))
	mux.HandleFunc("PATCH /api/admin/users/{id}", s.requireAdmin(s.updateUser))
	mux.HandleFunc("DELETE /api/admin/users/{id}", s.requireAdmin(s.deleteUser))
	mux.HandleFunc("GET /api/admin/settings", s.requireAdmin(s.getSettings))
	mux.HandleFunc("GET /api/admin/stats", s.requireAdmin(s.adminStats))
	mux.HandleFunc("GET /api/admin/actions", s.requireAdmin(s.listActions))
	mux.HandleFunc("GET /api/admin/actions/zero-files", s.requireAdmin(s.zeroFiles))
	mux.HandleFunc("POST /api/admin/actions/{kind}", s.requireAdmin(s.startAction))
	mux.HandleFunc("GET /api/admin/imports", s.requireAdmin(s.listAllImports))
	mux.HandleFunc("POST /api/admin/imports/zipline", s.requireAdmin(s.startZiplineImport))
	mux.HandleFunc("GET /api/imports", s.requireUser(s.listImports))
	mux.HandleFunc("PUT /api/admin/settings", s.requireAdmin(s.putSettings))
	mux.HandleFunc("GET /api/admin/domains", s.requireAdmin(s.listDomains))
	mux.HandleFunc("POST /api/admin/domains", s.requireAdmin(s.addDomain))
	mux.HandleFunc("DELETE /api/admin/domains/{origin}", s.requireAdmin(s.removeDomain))
	mux.HandleFunc("POST /api/admin/domains/primary", s.requireAdmin(s.setPrimaryDomain))
	mux.HandleFunc("POST /api/logout", s.requireUser(s.logout))
	mux.HandleFunc("GET /api/me", s.requireUser(s.me))
	mux.HandleFunc("PUT /api/me/domain", s.requireUser(s.setUserDomain))
	mux.HandleFunc("GET /api/me/upload-defaults", s.requireUser(s.getUploadDefaults))
	mux.HandleFunc("PUT /api/me/upload-defaults", s.requireUser(s.putUploadDefaults))
	mux.HandleFunc("GET /api/stats", s.requireUser(s.stats))
	mux.HandleFunc("POST /api/exports", s.requireUser(s.createExport))
	mux.HandleFunc("GET /api/exports", s.requireUser(s.listExports))
	mux.HandleFunc("GET /api/exports/{id}/download", s.requireUser(s.downloadExport))
	mux.HandleFunc("DELETE /api/exports/{id}", s.requireUser(s.deleteExport))
	mux.HandleFunc("POST /api/me/password", s.requireUser(s.changePassword))
	mux.HandleFunc("GET /api/me/uploaders", s.requireUser(s.listUploaders))
	mux.HandleFunc("POST /api/me/uploaders", s.requireUser(s.createUploader))
	mux.HandleFunc("PATCH /api/me/uploaders/{id}", s.requireUser(s.updateUploader))
	mux.HandleFunc("DELETE /api/me/uploaders/{id}", s.requireUser(s.deleteUploader))
	mux.HandleFunc("POST /api/upload", s.requireUploader(s.upload))
	mux.HandleFunc("POST /api/uploads", s.requireUploader(s.startUpload))
	mux.HandleFunc("PUT /api/uploads/{id}/{index}", s.requireUploader(s.putPiece))
	mux.HandleFunc("GET /api/uploads/{id}", s.requireUploader(s.uploadStatus))
	mux.HandleFunc("POST /api/uploads/{id}/complete", s.requireUploader(s.completeUpload))
	mux.HandleFunc("GET /api/files", s.requireUser(s.listFiles))
	mux.HandleFunc("GET /api/files/counts", s.requireUser(s.fileCounts))
	mux.HandleFunc("GET /api/files/groups", s.requireUser(s.fileGroups))
	mux.HandleFunc("DELETE /api/files/{name}", s.requireUser(s.deleteFile))
	mux.HandleFunc("GET /api/files/{name}/thumb", s.requireUser(s.serveThumb))
	mux.HandleFunc("GET /api/files/{name}/preview", s.requireUser(s.servePreview))
	mux.HandleFunc("GET /api/files/{name}/raw", s.requireUser(s.serveOwnerRaw))
	mux.HandleFunc("GET /raw/{name}", s.serveRaw)
	mux.HandleFunc("/api/", s.apiNotFound) // unknown /api paths stay JSON, not the panel
	// "GET /" conflicts with the method-agnostic "/api/" subtree, and the file route
	// changes at runtime, so both live in a wrapper. /api, /raw and /healthz stay on mux.
	return idleBodies(panelFallback{mux: mux, srv: s}, d.BodyIdleTimeout)
}

// panelFallback serves the file route (settings.Route) and, for other GET and HEAD
// outside /api, /raw and /healthz, the embedded panel.
type panelFallback struct {
	mux http.Handler
	srv *server
}

func (p panelFallback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if fixedPath(r.URL.Path) {
		p.mux.ServeHTTP(w, r)
		return
	}
	settings := p.srv.settings(r.Context())
	if settings.MaxUploadBytes < 1 { // settings could not be read: the route is unknown
		plain(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	if under(r.URL.Path, settings.Route) {
		var ok bool
		w, ok = p.srv.limitFileRoute(w, r, settings.RateLimit)
		if !ok {
			return
		}
	}
	if name, ok := routeName(r.URL.EscapedPath(), settings.Route); ok {
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			p.srv.serveFile(w, r, name, settings.Route)
		case http.MethodPost:
			p.srv.unlockFile(w, r, name, settings.Route)
		default:
			w.Header().Set("Allow", "GET, HEAD, POST")
			plain(w, http.StatusMethodNotAllowed, "Method not allowed.")
		}
		return
	}
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !panelExcluded(r.URL.Path, settings.Route, settings.RetiredRoutes) {
		p.srv.panel(w, r)
		return
	}
	notFound(w)
}

// routeName returns <name> from the escaped path <route>/<name>, one segment. The name
// is only ever a database key (liveFile), never a file path.
func routeName(escaped, route string) (string, bool) {
	rest, ok := strings.CutPrefix(escaped, route+"/")
	if !ok || rest == "" || strings.Contains(rest, "/") {
		return "", false
	}
	name, err := url.PathUnescape(rest)
	return name, err == nil
}

// healthz covers the database and the data folder (spec §13).
func (s *server) healthz(w http.ResponseWriter, r *http.Request) {
	err := s.Store.Pool.Ping(r.Context())
	if err == nil {
		err = s.Storage.Check()
	}
	if err != nil {
		s.Logger.Printf("healthz: %v", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// idleBodies gives every request body a read deadline of idle from each Read, so a client that
// stops sending is cut off while a slow but steady multi-GB upload never is (a whole-request
// ReadTimeout would kill those). At the end of the body the deadline is cleared: net/http's
// background read for a closed connection must not cancel a long-running handler.
func idleBodies(h http.Handler, idle time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && r.Body != http.NoBody {
			r.Body = idleBody{r.Body, http.NewResponseController(w), idle}
		}
		h.ServeHTTP(w, r)
	})
}

type idleBody struct {
	io.ReadCloser
	rc   *http.ResponseController
	idle time.Duration
}

func (b idleBody) Read(p []byte) (int, error) {
	b.rc.SetReadDeadline(time.Now().Add(b.idle)) // ErrNotSupported (tests' recorders): no deadline
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF {
		b.rc.SetReadDeadline(time.Time{})
	}
	return n, err
}
