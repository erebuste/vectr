// Package janitor removes expired and used-up files and abandoned split uploads.
package janitor

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
)

const uploadMaxAge = 24 * time.Hour

// Sweep deletes dead files (disk first, then the row, so a failure leaves a row the next sweep
// retries rather than an orphaned file) and split uploads older than 24 hours. One item failing
// does not stop the others; removed counts files and uploads gone.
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
	return removed, errors.Join(errs...)
}

// Run sweeps now and then every interval until ctx ends, logging failures.
func Run(ctx context.Context, st *store.Store, sg *storage.Storage, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if _, err := Sweep(ctx, st, sg, time.Now()); err != nil {
			log.Printf("janitor: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
