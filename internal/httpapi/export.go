package httpapi

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/tagged/vectr/internal/store"
)

// SafeFileName reports whether name can be used as one entry of files/ (and of an export zip):
// not empty, not . or .., no separators or NUL.
func SafeFileName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\x00")
}

// ExportFile is one entry of an export's files.json; the Vectr import reads the same shape.
// Zips made before the protection fields existed lack them, which reads as no protection.
type ExportFile struct {
	Name         string     `json:"name"`
	OriginalName string     `json:"originalName"`
	Mime         string     `json:"mime"`
	Size         int64      `json:"size"`
	CreatedAt    string     `json:"createdAt"`
	Application  *string    `json:"application"`
	ExpiresAt    *time.Time `json:"expiresAt"`
	MaxViews     *int       `json:"maxViews"`
	Views        int        `json:"views"`
	PasswordHash *string    `json:"passwordHash"`
	KeepName     bool       `json:"keepName"`
	Missing      bool       `json:"missing,omitempty"`
	Skipped      string     `json:"skipped,omitempty"`
}

func (s *server) export(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", contentDisposition("attachment", exportName(u.Username, s.Now())))
	w.WriteHeader(http.StatusOK)

	if err := s.writeExport(r.Context(), w, u.ID); err != nil {
		s.Logger.Printf("export user %d: %v", u.ID, err)
		// Do not finalize a partial archive; abort so clients detect the failure.
		panic(http.ErrAbortHandler)
	}
}

func exportName(username string, at time.Time) string {
	return fmt.Sprintf("vectr-export-%s-%s.zip", username, at.UTC().Format("2006-01-02"))
}

// writeExport is shared by the legacy streaming route and background jobs.
func (s *server) writeExport(ctx context.Context, w io.Writer, userID int64) error {
	zw := zip.NewWriter(contextWriter{ctx, w})
	metadata := []ExportFile{}
	err := s.Store.WalkUserFiles(ctx, userID, func(f store.File) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry := ExportFile{Name: f.Name, OriginalName: f.OriginalName, Mime: f.Mime,
			Size: f.Size, CreatedAt: f.CreatedAt.UTC().Format(time.RFC3339), Application: f.Application,
			ExpiresAt: f.ExpiresAt, MaxViews: f.MaxViews, Views: f.Views, PasswordHash: f.PasswordHash, KeepName: f.KeepName}
		// Stored names are also untrusted: never read outside files/ or emit archive paths
		// with separators or traversal. ':' is legal in a ZIP entry (Zipline import keeps it).
		if !SafeFileName(f.Name) {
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
	return err
}

type contextWriter struct {
	ctx context.Context
	w   io.Writer
}

func (w contextWriter) Write(b []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.w.Write(b)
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
