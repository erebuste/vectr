// Package storage owns the data folder layout:
// files/<name>, thumbs/<name>.jpg, previews/<name>.mp4, tmp/, tmp/uploads/<upload id>/<index>,
// exports/<job id>.zip (with .building while being written, outside the temp folder),
// and imports/<upload id>.zip (an uploaded export waiting for, or read by, its import job).
package storage

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

type Storage struct {
	Dir     string
	filesMu sync.Mutex
}

// LockFiles serializes the row-insert/rename publication window with maintenance
// snapshots and destructive file operations in this single-process server.
// Keep the lock short: encoding and queue capacity waits belong outside it.
func (s *Storage) LockFiles()   { s.filesMu.Lock() }
func (s *Storage) UnlockFiles() { s.filesMu.Unlock() }

// Open creates the sub-folders and proves the folder is writable.
func Open(dir string) (*Storage, error) {
	s := &Storage{Dir: dir}
	for _, d := range []string{"files", "thumbs", "previews", filepath.Join("tmp", "uploads")} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			return nil, fmt.Errorf("data folder is not writable: %w", err)
		}
	}
	if err := s.Check(); err != nil {
		return nil, err
	}
	return s, nil
}

// Check writes and removes a probe file in TmpDir.
func (s *Storage) Check() error {
	f, err := os.CreateTemp(s.TmpDir(), "probe-*")
	if err == nil {
		_, err = f.WriteString("ok")
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if rerr := os.Remove(f.Name()); err == nil {
			err = rerr
		}
	}
	if err != nil {
		return fmt.Errorf("data folder is not writable: %w", err)
	}
	return nil
}

var ErrTooBig = errors.New("file is larger than the limit")

// SaveTemp streams r into a new file in TmpDir and syncs it. More than limit bytes gives
// ErrTooBig. On any error the temp file is removed.
func (s *Storage) SaveTemp(r io.Reader, limit int64) (path string, n int64, err error) {
	f, err := os.CreateTemp(s.TmpDir(), "upload-*")
	if err != nil {
		return "", 0, err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	if limit < math.MaxInt64 { // limit+1 would overflow
		r = io.LimitReader(r, limit+1)
	}
	n, err = io.Copy(f, r)
	if err != nil {
		return "", 0, err
	}
	if n > limit {
		return "", 0, ErrTooBig
	}
	if err = f.Sync(); err != nil {
		return "", 0, err
	}
	if err = f.Close(); err != nil {
		return "", 0, err
	}
	return f.Name(), n, nil
}

func (s *Storage) FilePath(name string) string  { return filepath.Join(s.Dir, "files", name) }
func (s *Storage) ThumbPath(name string) string { return filepath.Join(s.Dir, "thumbs", name+".jpg") }
func (s *Storage) PreviewPath(name string) string {
	return filepath.Join(s.Dir, "previews", name+".mp4")
}

// Remove deletes a file, its thumbnail and its preview; missing ones are not an error.
func (s *Storage) Remove(name string) error {
	var errs []error
	for _, p := range []string{s.FilePath(name), s.ThumbPath(name), s.PreviewPath(name)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Storage) TmpDir() string    { return filepath.Join(s.Dir, "tmp") }
func (s *Storage) ExportDir() string { return filepath.Join(s.Dir, "exports") }
func (s *Storage) ExportPath(id int64) string {
	return filepath.Join(s.ExportDir(), strconv.FormatInt(id, 10)+".zip")
}
func (s *Storage) ExportPartialPath(id int64) string { return s.ExportPath(id) + ".building" }
func (s *Storage) ImportDir() string                 { return filepath.Join(s.Dir, "imports") }

// ImportPath is where split upload id's zip waits for its import job; id is a UUID from the database.
func (s *Storage) ImportPath(id string) string { return filepath.Join(s.ImportDir(), id+".zip") }
func (s *Storage) UploadDir(id string) string  { return filepath.Join(s.Dir, "tmp", "uploads", id) }
