package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/tagged/vectr/internal/jobs"
	"github.com/tagged/vectr/internal/store"
)

// Imports from the panel (spec §13). A Vectr export zip arrives as a split upload with
// X-Vectr-Purpose: import (chunked.go) and becomes an import-vectr job of its user; a Zipline import
// is an import-zipline server job started by an admin. Jobs run one at a time in the runner.

// ZiplineImport is what an import-zipline job runs with. DatabaseURL never leaves memory.
type ZiplineImport struct {
	DatabaseURL, UploadsDir string
	UserID                  int64
	DryRun                  bool
}

// ziplineParams are the stored job params: Ref finds the database URL in importSecrets.
type ziplineParams struct {
	Ref        string `json:"ref"`
	UploadsDir string `json:"uploadsDir"`
	User       string `json:"user"`
	UserID     int64  `json:"userId"`
	DryRun     bool   `json:"dryRun"`
}

const importFailed = jobs.SafeError("The import failed. The server log has details.")

func (s *server) startZiplineImport(w http.ResponseWriter, r *http.Request) {
	var in struct {
		DatabaseURL string `json:"databaseUrl"`
		UploadsDir  string `json:"uploadsDir"`
		User        string `json:"user"`
		DryRun      bool   `json:"dryRun"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "Bad request.")
		return
	}
	if in.DatabaseURL == "" || in.UploadsDir == "" || in.User == "" {
		writeError(w, http.StatusBadRequest, "The database address, uploads folder and user are required.")
		return
	}
	if s.Jobs == nil || s.ImportZipline == nil {
		writeError(w, http.StatusServiceUnavailable, "Imports are unavailable.")
		return
	}
	dir, ok := s.importFolder(in.UploadsDir)
	if !ok {
		writeError(w, http.StatusBadRequest, s.outsideImportRoot())
		return
	}
	in.UploadsDir = dir
	u, err := s.Store.UserByName(r.Context(), in.User)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "No such user.")
		return
	}
	if err != nil {
		s.Logger.Printf("zipline import: user lookup: %v", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	// Stored before Start: the runner may pick the job up at once. A restart loses it, and the
	// runner fails jobs interrupted by a restart anyway.
	ref := rand.Text()
	s.importSecrets.Store(ref, in.DatabaseURL)
	j, err := s.Jobs.Start(r.Context(), "import-zipline", nil,
		ziplineParams{Ref: ref, UploadsDir: in.UploadsDir, User: u.Username, UserID: u.ID, DryRun: in.DryRun})
	if err != nil {
		s.importSecrets.Delete(ref)
		if errors.Is(err, jobs.ErrBusy) {
			writeError(w, http.StatusConflict, "An import is already running.")
			return
		}
		s.Logger.Printf("start zipline import: %v", err)
		writeError(w, http.StatusInternalServerError, "Could not start the import.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusAccepted, j)
}

func (s *server) runZiplineImport(ctx context.Context, j store.Job) (any, error) {
	var p ziplineParams
	if json.Unmarshal(j.Params, &p) != nil {
		return nil, jobs.SafeError("The import parameters are not valid.")
	}
	v, ok := s.importSecrets.LoadAndDelete(p.Ref)
	if !ok {
		return nil, jobs.SafeError("The database address was lost. Start the import again.")
	}
	if s.ImportZipline == nil {
		return nil, jobs.SafeError("Imports are unavailable.")
	}
	dbURL := v.(string)
	dir, ok := s.importFolder(p.UploadsDir) // again: it may have become a symlink since
	if !ok {
		return nil, jobs.SafeError(s.outsideImportRoot())
	}
	result, err := s.ImportZipline(ctx, ZiplineImport{DatabaseURL: dbURL, UploadsDir: dir, UserID: p.UserID, DryRun: p.DryRun})
	if !p.DryRun {
		s.queueThumbs(ctx)
	}
	return result, s.importError(j, err, dbURL)
}

// runVectrImport imports the zip of split upload params.upload, then deletes it whatever happens.
func (s *server) runVectrImport(ctx context.Context, j store.Job) (any, error) {
	var p struct {
		Upload string `json:"upload"`
	}
	if json.Unmarshal(j.Params, &p) != nil || !uploadID(p.Upload) || j.UserID == nil {
		return nil, jobs.SafeError("The import parameters are not valid.")
	}
	path := s.Storage.ImportPath(p.Upload)
	defer func() {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.Logger.Printf("import %d: remove zip: %v", j.ID, err)
		}
	}()
	if s.ImportVectr == nil {
		return nil, jobs.SafeError("Imports are unavailable.")
	}
	settings := s.settings(ctx)
	if settings.MaxUploadBytes < 1 {
		return nil, errors.New("server settings could not be read")
	}
	result, err := s.ImportVectr(ctx, path, *j.UserID, settings)
	s.queueThumbs(ctx)
	return result, s.importError(j, err, "")
}

// importFolder is dir with symlinks resolved, if that is the import root (also resolved) or a
// folder inside it. The panel's Zipline import reads only there: with an admin-supplied
// database, any other readable folder (/proc/self, say) would become downloadable files.
// Each file inside is then opened through os.Root, never following symlinks.
func (s *server) importFolder(dir string) (string, bool) {
	root, err := filepath.EvalSymlinks(s.Config.ImportRoot)
	if err != nil || !filepath.IsAbs(dir) {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	if info, err := os.Stat(resolved); err != nil || !info.IsDir() {
		return "", false
	}
	return resolved, true
}

func (s *server) outsideImportRoot() string {
	return "The uploads folder must be inside " + s.Config.ImportRoot + "."
}

// uploadID is a lower-case UUID, as the database prints upload ids.
func uploadID(id string) bool {
	return len(id) == 36 && strings.Trim(id, "0123456789abcdef-") == ""
}

// importError keeps user-facing errors; anything else is logged with secret (and its password)
// redacted and reported as importFailed, so the runner never logs or stores it.
func (s *server) importError(j store.Job, err error, secret string) error {
	var safe jobs.SafeError
	if err == nil || errors.As(err, &safe) {
		return err
	}
	if errors.Is(err, syscall.ENOSPC) {
		return syscall.ENOSPC
	}
	msg := err.Error()
	if secret != "" {
		msg = strings.ReplaceAll(msg, secret, "[database address]")
		if cfg, perr := pgconn.ParseConfig(secret); perr == nil && cfg.Password != "" {
			msg = strings.ReplaceAll(msg, cfg.Password, "[password]")
		}
	}
	s.Logger.Printf("job %d (%s): %s", j.ID, j.Kind, msg)
	return importFailed
}

// queueThumbs sends every pending thumbnail to the queue, waiting for room as the server actions do.
// ponytail: also re-sends ones already queued (a repeat is wasted work, not harm); track the
// imported ids if that ever matters.
func (s *server) queueThumbs(ctx context.Context) {
	if s.Thumbs == nil {
		return
	}
	ids, err := s.Store.PendingThumbs(ctx)
	if err != nil {
		s.Logger.Printf("import: read pending thumbnails: %v", err)
		return
	}
	for _, id := range ids {
		if err := s.Thumbs.EnqueueContext(ctx, id); err != nil {
			s.Logger.Printf("import: queue thumbnails: %v", err)
			return
		}
	}
}

func (s *server) listImports(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.UserJobs(r.Context(), userFrom(r).ID, "import-vectr")
	s.writeImports(w, list, err)
}

func (s *server) listAllImports(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ImportJobs(r.Context())
	s.writeImports(w, list, err)
}

func (s *server) writeImports(w http.ResponseWriter, list []store.Job, err error) {
	if err != nil {
		s.Logger.Printf("list imports: %v", err)
		writeError(w, http.StatusInternalServerError, "Could not list imports.")
		return
	}
	if list == nil {
		list = []store.Job{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, list)
}
