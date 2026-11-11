package httpapi

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/tagged/vectr/internal/store"
)

type exportFile struct {
	Name         string  `json:"name"`
	OriginalName string  `json:"originalName"`
	Mime         string  `json:"mime"`
	Size         int64   `json:"size"`
	CreatedAt    string  `json:"createdAt"`
	Application  *string `json:"application"`
	Missing      bool    `json:"missing,omitempty"`
	Skipped      string  `json:"skipped,omitempty"`
}

func (s *server) export(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="vectr-export-%s-%s.zip"`, u.Username, s.Now().UTC().Format("2006-01-02")))
	w.WriteHeader(http.StatusOK)

	zw := zip.NewWriter(w)
	metadata := []exportFile{}
	err := s.Store.WalkUserFiles(r.Context(), u.ID, func(f store.File) error {
		if err := r.Context().Err(); err != nil {
			return err
		}
		entry := exportFile{Name: f.Name, OriginalName: f.OriginalName, Mime: f.Mime,
			Size: f.Size, CreatedAt: f.CreatedAt.UTC().Format(time.RFC3339), Application: f.Application}
		// Stored names are also untrusted: never read outside files/ or emit archive paths
		// with separators or traversal. ':' is legal in a ZIP entry (Zipline import keeps it).
		if f.Name == "" || f.Name == "." || f.Name == ".." || strings.ContainsAny(f.Name, "/\\\x00") {
			entry.Missing, entry.Skipped = true, "name is not safe in a zip"
			metadata = append(metadata, entry)
			return nil
		}
		missing, err := s.exportBytes(zw, f)
		if err != nil {
			return fmt.Errorf("file %d: %w", f.ID, err)
		}
		entry.Missing = missing
		metadata = append(metadata, entry)
		return nil
	})
	if err == nil {
		var dst io.Writer
		dst, err = zw.CreateHeader(&zip.FileHeader{Name: "files.json", Method: zip.Store})
		if err == nil {
			err = json.NewEncoder(dst).Encode(metadata)
		}
	}
	if err == nil {
		err = zw.Close()
	}
	if err != nil {
		s.Logger.Printf("export user %d: %v", u.ID, err)
		// Do not close the ZIP on failure: that could finalize a partial archive.
		// Abort the HTTP stream as well, so clients detect incomplete downloads.
		panic(http.ErrAbortHandler)
	}
}

func (s *server) exportBytes(zw *zip.Writer, f store.File) (missing bool, err error) {
	src, err := os.Open(s.Storage.FilePath(f.Name))
	if os.IsNotExist(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer func() {
		if closeErr := src.Close(); err == nil {
			err = closeErr
		}
	}()
	dst, err := zw.CreateHeader(&zip.FileHeader{Name: "files/" + f.Name, Method: zip.Store, Modified: f.CreatedAt})
	if err != nil {
		return false, err
	}
	_, err = io.Copy(dst, src)
	return false, err
}
