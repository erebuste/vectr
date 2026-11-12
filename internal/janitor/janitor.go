// Package janitor removes expired and used-up files, abandoned split uploads, stranded temp files
// and orphaned bytes.
package janitor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
)

const uploadMaxAge = 24 * time.Hour

// Sweep deletes dead files (disk first, then the row, so a failure leaves a row the next sweep
// retries rather than an orphaned file), split uploads older than 24 hours, finished exports
// older than 7 days, and temp leftovers (SweepTemp). One item failing does not stop the others;
// removed counts everything gone.
func Sweep(ctx context.Context, st *store.Store, sg *storage.Storage, now time.Time) (removed int, err error) {
	var errs []error
	files, err := st.DeadFiles(ctx, now)
	if err != nil {
		return 0, err
	}
	for _, f := range files {
		if err := sg.Remove(f.Name); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := st.DeleteFile(ctx, f.ID); err != nil {
			errs = append(errs, fmt.Errorf("delete file %s: %w", f.Name, err))
			continue
		}
		removed++
	}
	ids, err := st.StaleUploads(ctx, now.Add(-uploadMaxAge))
	if err != nil {
		return removed, errors.Join(append(errs, err)...)
	}
	for _, id := range ids {
		if err := os.RemoveAll(sg.UploadDir(id)); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := st.DeleteUpload(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("delete upload %s: %w", id, err))
			continue
		}
		removed++
	}
	exports, err := st.ExpiredExports(ctx, now.Add(-7*24*time.Hour))
	if err != nil {
		return removed, errors.Join(append(errs, err)...)
	}
	for _, j := range exports {
		var diskErr error
		for _, path := range []string{sg.ExportPath(j.ID), sg.ExportPartialPath(j.ID)} {
			if e := os.Remove(path); e != nil && !errors.Is(e, os.ErrNotExist) {
				diskErr = errors.Join(diskErr, e)
			}
		}
		if diskErr != nil {
			errs = append(errs, diskErr)
			continue
		}
		if err := st.DeleteFinishedJob(ctx, j.ID); err != nil {
			errs = append(errs, fmt.Errorf("delete export %d: %w", j.ID, err))
			continue
		}
		removed++
	}
	n, err := sweepImports(ctx, st, sg, now)
	removed += n
	errs = append(errs, err)
	n, err = SweepTemp(ctx, st, sg, now, uploadMaxAge, nil)
	return removed + n, errors.Join(append(errs, err)...)
}

// sweepImports removes import zips older than 24 hours that no waiting job reads: an import job
// deletes its zip itself, so these were left by a restart.
func sweepImports(ctx context.Context, st *store.Store, sg *storage.Storage, now time.Time) (removed int, err error) {
	entries, err := os.ReadDir(sg.ImportDir())
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	var errs []error
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".zip")
		info, ierr := e.Info()
		if !ok || !e.Type().IsRegular() || ierr != nil || now.Sub(info.ModTime()) <= uploadMaxAge {
			continue
		}
		if waiting, err := st.ImportWaiting(ctx, id); err != nil || waiting {
			errs = append(errs, err)
			continue
		}
		if err := os.Remove(filepath.Join(sg.ImportDir(), e.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		removed++
	}
	return removed, errors.Join(append(errs, err)...)
}

// SweepTemp shares the janitor's temp rules with the clear-temp action: only
// regular files and row-less split-upload folders older than maxAge go.
// Export-related entries and symlinks are left alone; exports/ is never visited.
// onRemove receives relative names after successful removal and may be nil.
func SweepTemp(ctx context.Context, st *store.Store, sg *storage.Storage, now time.Time, maxAge time.Duration, onRemove func(string)) (removed int, err error) {
	var errs []error
	old := func(e os.DirEntry) bool {
		info, err := e.Info()
		return err == nil && now.Sub(info.ModTime()) > maxAge
	}
	exportRelated := func(name string) bool {
		name = strings.ToLower(name)
		return strings.Contains(name, "export") || strings.HasSuffix(name, ".zip") || strings.HasSuffix(name, ".zip.building")
	}
	// Read directory entries in batches too: temp folders can be large after an outage.
	scan := func(path string, visit func(os.DirEntry) error) error {
		dir, err := os.Open(path)
		if err != nil {
			return err
		}
		defer dir.Close()
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			entries, readErr := dir.ReadDir(256)
			for _, e := range entries {
				if err := visit(e); err != nil {
					errs = append(errs, err)
				}
			}
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			if readErr != nil {
				return readErr
			}
		}
	}
	record := func(name string) {
		removed++
		if onRemove != nil {
			onRemove(name)
		}
	}
	err = scan(sg.TmpDir(), func(e os.DirEntry) error {
		if !e.Type().IsRegular() || !old(e) || exportRelated(e.Name()) {
			return nil
		}
		if err := os.Remove(filepath.Join(sg.TmpDir(), e.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		record(e.Name())
		return nil
	})
	if err != nil {
		errs = append(errs, err)
	}
	err = scan(filepath.Join(sg.TmpDir(), "uploads"), func(e os.DirEntry) error {
		if !e.IsDir() || !old(e) || exportRelated(e.Name()) {
			return nil
		}
		if _, err := st.UploadByID(ctx, e.Name()); !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err := os.RemoveAll(sg.UploadDir(e.Name())); err != nil {
			return err
		}
		record(filepath.Join("uploads", e.Name()))
		return nil
	})
	return removed, errors.Join(append(errs, err)...)
}

// SweepOrphans removes files/ entries (with their thumbnail and preview) that have no row and
// were last written over 24 hours ago, such as bytes a failed delete left behind. The age check
// spares bytes still on their way in: finalize inserts the row before the rename, but Zipline
// import places the bytes first. Export artifacts whose job row was cascaded away
// with a deleted user are also removed after 7 days.
// ponytail: reads the whole files/ folder; run it rarely (Run does daily).
func SweepOrphans(ctx context.Context, st *store.Store, sg *storage.Storage, now time.Time) (removed int, err error) {
	removed, err = sweepOrphanExports(ctx, st, sg, now)
	errs := []error{err}
	dir, err := os.Open(filepath.Join(sg.Dir, "files"))
	if err != nil {
		return removed, errors.Join(append(errs, err)...)
	}
	defer dir.Close()
	for {
		entries, rerr := dir.ReadDir(1000)
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if e.Type().IsRegular() {
				names = append(names, e.Name())
			}
		}
		missing, err := st.MissingFileNames(ctx, names)
		if err != nil {
			return removed, errors.Join(append(errs, err)...)
		}
		for _, name := range missing {
			info, err := os.Lstat(sg.FilePath(name))
			if err != nil || now.Sub(info.ModTime()) <= uploadMaxAge {
				continue // gone already, or young
			}
			if err := sg.Remove(name); err != nil {
				errs = append(errs, err)
				continue
			}
			removed++
		}
		if errors.Is(rerr, io.EOF) {
			return removed, errors.Join(errs...)
		}
		if rerr != nil {
			return removed, errors.Join(append(errs, rerr)...)
		}
	}
}

func sweepOrphanExports(ctx context.Context, st *store.Store, sg *storage.Storage, now time.Time) (removed int, err error) {
	dir, err := os.Open(sg.ExportDir())
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	var errs []error
	for {
		if err := ctx.Err(); err != nil {
			return removed, errors.Join(append(errs, err)...)
		}
		entries, readErr := dir.ReadDir(1000)
		for _, entry := range entries {
			if !entry.Type().IsRegular() {
				continue
			}
			name := strings.TrimSuffix(entry.Name(), ".building")
			id, err := strconv.ParseInt(strings.TrimSuffix(name, ".zip"), 10, 64)
			if err != nil || id <= 0 || name != strconv.FormatInt(id, 10)+".zip" {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if now.Sub(info.ModTime()) <= 7*24*time.Hour {
				continue
			}
			if _, err := st.JobByID(ctx, id); !errors.Is(err, store.ErrNotFound) {
				if err != nil {
					return removed, errors.Join(append(errs, err)...)
				}
				continue
			}
			if err := os.Remove(filepath.Join(sg.ExportDir(), entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
				continue
			}
			removed++
		}
		if errors.Is(readErr, io.EOF) {
			return removed, errors.Join(errs...)
		}
		if readErr != nil {
			return removed, errors.Join(append(errs, readErr)...)
		}
	}
}

// Run sweeps now and then every interval until ctx ends, logging failures. Orphaned bytes are
// swept at start and then daily.
func Run(ctx context.Context, st *store.Store, sg *storage.Storage, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	daily := time.NewTicker(24 * time.Hour)
	defer daily.Stop()
	orphans := true
	for {
		if _, err := Sweep(ctx, st, sg, time.Now()); err != nil {
			log.Printf("janitor: %v", err)
		}
		if orphans {
			if _, err := SweepOrphans(ctx, st, sg, time.Now()); err != nil {
				log.Printf("janitor orphans: %v", err)
			}
			orphans = false
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-daily.C:
			orphans = true
		}
	}
}
