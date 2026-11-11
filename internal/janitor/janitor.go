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
	"time"

	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
)

const uploadMaxAge = 24 * time.Hour

// Sweep deletes dead files (disk first, then the row, so a failure leaves a row the next sweep
// retries rather than an orphaned file), split uploads older than 24 hours, and temp leftovers
// (sweepTemp). One item failing does not stop the others; removed counts everything gone.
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
	n, err := sweepTemp(ctx, st, sg, now)
	return removed + n, errors.Join(append(errs, err)...)
}

// sweepTemp removes what interrupted uploads strand in TmpDir: temp files directly in it, and
// folders in tmp/uploads with no uploads row, once older than 24 hours (so an upload being
// created is never raced). Nothing outside TmpDir is touched.
func sweepTemp(ctx context.Context, st *store.Store, sg *storage.Storage, now time.Time) (removed int, err error) {
	var errs []error
	old := func(e os.DirEntry) bool {
		info, err := e.Info()
		return err == nil && now.Sub(info.ModTime()) > uploadMaxAge
	}
	entries, err := os.ReadDir(sg.TmpDir())
	if err != nil {
		return 0, err
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !old(e) {
			continue
		}
		if err := os.Remove(filepath.Join(sg.TmpDir(), e.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		removed++
	}
	entries, err = os.ReadDir(filepath.Join(sg.TmpDir(), "uploads"))
	if err != nil {
		return removed, errors.Join(append(errs, err)...)
	}
	for _, e := range entries {
		if !e.IsDir() || !old(e) {
			continue
		}
		if _, err := st.UploadByID(ctx, e.Name()); !errors.Is(err, store.ErrNotFound) {
			if err != nil {
				errs = append(errs, err)
			}
			continue
		}
		if err := os.RemoveAll(sg.UploadDir(e.Name())); err != nil {
			errs = append(errs, err)
			continue
		}
		removed++
	}
	return removed, errors.Join(errs...)
}

// SweepOrphans removes files/ entries (with their thumbnail and preview) that have no row and
// were last written over 24 hours ago, such as bytes a failed delete left behind. The age check
// spares bytes still on their way in: finalize inserts the row before the rename, but Zipline
// import places the bytes first.
// ponytail: reads the whole files/ folder; run it rarely (Run does daily).
func SweepOrphans(ctx context.Context, st *store.Store, sg *storage.Storage, now time.Time) (removed int, err error) {
	dir, err := os.Open(filepath.Join(sg.Dir, "files"))
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	var errs []error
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
