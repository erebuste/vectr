// Package storage owns the data folder layout:
// files/<name>, thumbs/<name>.jpg, previews/<name>.mp4, tmp/, tmp/uploads/<upload id>/<index>.
package storage

import (
	"fmt"
	"os"
	"path/filepath"
)

type Storage struct {
	Dir string
}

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

func (s *Storage) FilePath(name string) string  { return filepath.Join(s.Dir, "files", name) }
func (s *Storage) ThumbPath(name string) string { return filepath.Join(s.Dir, "thumbs", name+".jpg") }
func (s *Storage) PreviewPath(name string) string {
	return filepath.Join(s.Dir, "previews", name+".mp4")
}
func (s *Storage) TmpDir() string             { return filepath.Join(s.Dir, "tmp") }
func (s *Storage) UploadDir(id string) string { return filepath.Join(s.Dir, "tmp", "uploads", id) }
