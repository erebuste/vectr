// Package actions implements bounded administrative maintenance jobs.
package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tagged/vectr/internal/janitor"
	"github.com/tagged/vectr/internal/jobs"
	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
)

const itemLimit = 1000

// Result counts affected files (corrected sizes plus missing files for requery).
// Requery lists missing names only; the other actions list affected names.
type Result struct {
	Count int      `json:"count"`
	Items []string `json:"items"`
	Note  string   `json:"note,omitempty"`
}

func (r *Result) item(name string) {
	if len(r.Items) < itemLimit {
		r.Items = append(r.Items, name)
	} else {
		r.Note = "Only the first 1000 items are listed."
	}
}

// ThumbQueue takes uploads one by one (Enqueue) and bulk work as a background pass over
// every pending row (Backfill). Neither waits, so a large redo never holds up the job runner.
type ThumbQueue interface {
	Enqueue(int64)
	Backfill()
}

type Service struct {
	store   *store.Store
	storage *storage.Storage
	thumbs  ThumbQueue
	now     func() time.Time
	// Stat inspects entries without following symlinks; nil uses os.Lstat.
	// Configure before running jobs. This seam permits deterministic I/O failures.
	Stat func(string) (os.FileInfo, error)
	// OpenDir opens the files folder for its readability check; nil uses os.Open.
	// Configure before running jobs.
	OpenDir func(string) (*os.File, error)
}

type parameters struct {
	DeleteMissing bool `json:"deleteMissing"`
	All           bool `json:"all"`
}

func New(st *store.Store, sg *storage.Storage, thumbs ThumbQueue, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{store: st, storage: sg, thumbs: thumbs, now: now}
}

func (s *Service) Register(r *jobs.Runner) {
	for _, kind := range []string{"clear-zero", "clear-temp", "requery-size", "thumbnails"} {
		r.Register(kind, func(ctx context.Context, j store.Job) (any, error) { return s.Run(ctx, j) })
	}
}

func (s *Service) remove(ctx context.Context, f store.File) error {
	// Use the same storage cleanup as normal deletes (original, thumb, preview).
	// Disk first, as in the janitor, preserves the row for retry on disk failures.
	if err := s.storage.Remove(f.Name); err != nil {
		return err
	}
	return s.store.DeleteFile(ctx, f.ID)
}

func (s *Service) Run(ctx context.Context, j store.Job) (Result, error) {
	result := Result{Items: []string{}}
	var params parameters
	if err := json.Unmarshal(j.Params, &params); err != nil {
		return result, jobs.SafeError("The action parameters are not valid.")
	}
	if j.Kind == "clear-temp" {
		count, err := janitor.SweepTemp(ctx, s.store, s.storage, s.now(), time.Hour, result.item)
		result.Count = count
		return result, err
	}
	if j.Kind != "clear-zero" && j.Kind != "requery-size" && j.Kind != "thumbnails" {
		return result, jobs.SafeError("Unknown server action.")
	}
	if j.Kind == "thumbnails" && s.thumbs == nil {
		return result, jobs.SafeError("Thumbnail generation is unavailable.")
	}
	// Wait for any publication already in progress before fixing the scan boundary.
	// Later uploads have higher IDs and are left for the next action.
	s.storage.LockFiles()
	upper, err := s.store.ActionFileUpperBound(ctx)
	s.storage.UnlockFiles()
	if err != nil {
		return result, err
	}
	everyMissing := false
	if j.Kind == "requery-size" && params.DeleteMissing {
		found, missing, err := s.checkFiles(ctx, upper)
		if err != nil {
			return result, err
		}
		if !found {
			params.DeleteMissing = false
			everyMissing = missing
		}
	}
	err = s.store.VisitActionFiles(ctx, upper, func(f store.File) error {
		enqueue, err := s.processFile(ctx, f, j.Kind, params, &result)
		if err != nil {
			return err
		}
		if enqueue { // the row is now pending; Backfill below picks it up
			result.Count++
			result.item(f.Name)
		}
		return nil
	})
	if j.Kind == "thumbnails" && result.Count > 0 && s.thumbs != nil {
		s.thumbs.Backfill()
	}
	if everyMissing {
		if result.Note != "" {
			result.Note += " "
		}
		result.Note += "Nothing was deleted because every file was missing."
	}
	return result, err
}

// checkFiles makes no changes. It bounds memory like the action scan and refuses
// destructive requery when the storage folder is unavailable or no file is found.
func (s *Service) checkFiles(ctx context.Context, upper int64) (found, missing bool, err error) {
	open := s.OpenDir
	if open == nil {
		open = os.Open
	}
	dir, err := open(filepath.Join(s.storage.Dir, "files"))
	if err != nil {
		return false, false, jobs.SafeError("The files folder can't be read, so nothing was deleted.")
	}
	_, readErr := dir.ReadDir(1)
	closeErr := dir.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) || closeErr != nil {
		return false, false, jobs.SafeError("The files folder can't be read, so nothing was deleted.")
	}
	err = s.store.VisitActionFiles(ctx, upper, func(f store.File) error {
		if unsafeName(f.Name) {
			return nil
		}
		s.storage.LockFiles()
		info, err := s.stat(s.storage.FilePath(f.Name))
		s.storage.UnlockFiles()
		if errors.Is(err, os.ErrNotExist) {
			missing = true
		} else if err == nil && info.Mode().IsRegular() {
			found = true
		}
		return nil
	})
	return found, missing, err
}

func unsafeName(name string) bool {
	return name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00")
}

// processFile holds the publication lock only for disk and row operations.
// For thumbnails it marks the row pending; the caller then asks the queue for a backlog pass.
func (s *Service) processFile(ctx context.Context, f store.File, kind string, params parameters, result *Result) (bool, error) {
	s.storage.LockFiles()
	defer s.storage.UnlockFiles()
	// A normal delete may have removed this row since the batch was read.
	// Never remove a replacement upload that reused its name.
	current, err := s.store.FileByID(ctx, f.ID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	f = current
	// Persisted names are untrusted too (including imported or damaged rows).
	if unsafeName(f.Name) {
		if kind == "clear-zero" || kind == "requery-size" {
			result.item(f.Name + ": unsafe stored name")
			return false, nil
		}
		return false, fmt.Errorf("file %d has an unsafe stored name", f.ID)
	}
	switch kind {
	case "clear-zero":
		if f.Size == 0 {
			if ok, why := s.clearable(f); !ok {
				result.item(f.Name + ": " + why)
				return false, nil
			}
			if err := s.remove(ctx, f); err != nil {
				return false, fmt.Errorf("remove zero-byte file %s: %w", f.Name, err)
			}
			result.Count++
			result.item(f.Name)
		}
	case "requery-size":
		return false, s.requery(ctx, f, params.DeleteMissing, result)
	case "thumbnails":
		if f.Kind != "image" && f.Kind != "gif" && f.Kind != "video" {
			return false, nil
		}
		if !params.All && f.ThumbState == "done" {
			missing, err := s.missingThumbnail(f)
			if err != nil || !missing {
				return false, err
			}
		}
		if err := s.store.SetThumb(ctx, f.ID, "pending", f.DurationMS); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

func (s *Service) requery(ctx context.Context, f store.File, deleteMissing bool, result *Result) error {
	info, err := s.stat(s.storage.FilePath(f.Name))
	if errors.Is(err, os.ErrNotExist) {
		if deleteMissing {
			if err := s.remove(ctx, f); err != nil {
				return fmt.Errorf("remove missing file %s: %w", f.Name, err)
			}
		}
		result.Count++
		result.item(f.Name)
		return nil
	}
	if err != nil {
		result.item(f.Name + ": could not read file information")
		return nil
	}
	if !info.Mode().IsRegular() {
		result.item(f.Name + ": not a regular file")
		return nil
	}
	if info.Size() != f.Size {
		if err := s.store.SetFileSize(ctx, f.ID, info.Size()); err != nil {
			return err
		}
		result.Count++
	}
	return nil
}

func (s *Service) stat(path string) (os.FileInfo, error) {
	if s.Stat != nil {
		return s.Stat(path)
	}
	return os.Lstat(path)
}

func (s *Service) missingThumbnail(f store.File) (bool, error) {
	paths := []string{s.storage.ThumbPath(f.Name)}
	if f.Kind == "video" {
		paths = append(paths, s.storage.PreviewPath(f.Name))
	}
	for _, path := range paths {
		if _, err := os.Stat(path); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return true, nil
			}
			return false, err
		}
	}
	return false, nil
}

// clearable is whether clear-zero may remove f (recorded size 0): only when its bytes are
// gone or really empty, since the recorded size can be stale. why says why not.
func (s *Service) clearable(f store.File) (ok bool, why string) {
	if unsafeName(f.Name) {
		return false, "unsafe stored name"
	}
	info, err := s.stat(s.storage.FilePath(f.Name))
	switch {
	case errors.Is(err, os.ErrNotExist):
		return true, ""
	case err != nil:
		return false, "could not read file information"
	case !info.Mode().IsRegular():
		return false, "not a regular file"
	case info.Size() > 0:
		return false, "not empty on disk, run Re-check file sizes"
	}
	return true, ""
}

// ZeroCount is how many files clear-zero would remove now: rows recorded as zero bytes,
// checked on disk the same way the action checks them.
func (s *Service) ZeroCount(ctx context.Context) (int, error) {
	files, err := s.store.ZeroFiles(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, f := range files {
		if ok, _ := s.clearable(f); ok {
			n++
		}
	}
	return n, nil
}
