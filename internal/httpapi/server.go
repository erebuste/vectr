// Package httpapi holds the HTTP routes.
package httpapi

import (
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/tagged/vectr/internal/config"
	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
)

// Deps is everything the handlers need. Later optional fields: nil means the default.
type Deps struct {
	Store     *store.Store
	Storage   *storage.Storage
	Config    config.Config
	Now       func() time.Time
	Logger    *log.Logger                         // nil: log.Default()
	NewName   func() string                       // nil: 8 random characters from [A-Za-z0-9]
	Rename    func(oldPath, newPath string) error // nil: os.Rename
	RemoveAll func(path string) error             // nil: os.RemoveAll
	Thumbs    interface{ Enqueue(int64) }         // nil: thumbnail generation disabled
	Panel     fs.FS                               // nil, or an FS with no index.html: panel is not built in
}

type server struct {
	Deps
	throttle         *Throttle  // sign-in
	unlockThrottle   *Throttle  // password-protected files
	registerThrottle *Throttle  // invite codes, keyed by client IP
	completing       keyedMutex // serializes completes per split upload id
	settingsMu       sync.Mutex
	settingsCache    *store.ServerSettings
}

func New(d Deps) http.Handler {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Logger == nil {
		d.Logger = log.Default()
	}
	if d.NewName == nil {
		d.NewName = randomName
	}
	if d.Rename == nil {
		d.Rename = os.Rename
	}
	if d.RemoveAll == nil {
		d.RemoveAll = os.RemoveAll
	}
	s := &server{Deps: d, throttle: NewThrottle(d.Now), unlockThrottle: NewThrottle(d.Now), registerThrottle: NewThrottle(d.Now)}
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
	mux.HandleFunc("PUT /api/admin/settings", s.requireAdmin(s.putSettings))
	mux.HandleFunc("GET /api/admin/domains", s.requireAdmin(s.listDomains))
	mux.HandleFunc("POST /api/admin/domains", s.requireAdmin(s.addDomain))
	mux.HandleFunc("DELETE /api/admin/domains/{origin}", s.requireAdmin(s.removeDomain))
	mux.HandleFunc("POST /api/admin/domains/primary", s.requireAdmin(s.setPrimaryDomain))
	mux.HandleFunc("POST /api/logout", s.requireUser(s.logout))
	mux.HandleFunc("GET /api/me", s.requireUser(s.me))
	mux.HandleFunc("PUT /api/me/domain", s.requireUser(s.setUserDomain))
	mux.HandleFunc("GET /api/stats", s.requireUser(s.stats))
	mux.HandleFunc("GET /api/export", s.requireUser(s.export))
	mux.HandleFunc("POST /api/me/password", s.requireUser(s.changePassword))
	mux.HandleFunc("POST /api/me/token", s.requireUser(s.regenerateToken))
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
	mux.HandleFunc("GET /i/{name}", s.serveFile) // GET also matches HEAD
	mux.HandleFunc("POST /i/{name}", s.unlockFile)
	mux.HandleFunc("GET /raw/{name}", s.serveRaw)
	mux.HandleFunc("/api/", s.apiNotFound) // unknown /api paths stay JSON, not the panel
	// "GET /" conflicts with the method-agnostic "/api/" subtree, so the panel
	// is a wrapper. GET and HEAD only; /api, /i, /raw and /healthz stay on mux.
	return panelFallback{mux: mux, srv: s}
}

// panelFallback serves the embedded panel for GET and HEAD that are not API or file routes.
type panelFallback struct {
	mux http.Handler
	srv *server
}

func (p panelFallback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !panelExcluded(r.URL.Path) {
		p.srv.panel(w, r)
		return
	}
	p.mux.ServeHTTP(w, r)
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
