// Package zipline copies files from a Zipline v4.3.2 database and uploads folder into Vectr.
// Zipline's data is only read: plain SELECTs in one read-only transaction, and source files opened
// for reading. Each file keeps its Zipline name, so its /i/<name> link is unchanged.
package zipline

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
)

type Options struct {
	ZiplineDB  *pgxpool.Pool
	UploadsDir string
	Store      *store.Store
	Storage    *storage.Storage
	UserID     int64
	DryRun     bool
}

type Skip struct{ Name, Reason string }

type Report struct {
	Found, Imported, AlreadyPresent int
	Skipped                         []Skip
}

// ziplineFile is one row of Zipline's "File" table (see testdata/zipline-v4.3.2-schema.sql).
type ziplineFile struct {
	Name         string
	OriginalName *string
	CreatedAt    time.Time
	DeletesAt    *time.Time
	MaxViews     *int
	Views        int
	Password     *string
}

func readFiles(ctx context.Context, db *pgxpool.Pool) ([]ziplineFile, error) {
	tx, err := db.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("read the Zipline database: %w", err)
	}
	defer tx.Rollback(ctx)
	// "createdAt" and "deletesAt" are timestamp without time zone holding UTC (Prisma); pgx reads them as UTC.
	rows, err := tx.Query(ctx, `SELECT "name", "originalName", "createdAt", "deletesAt", "maxViews", "views", "password"
		FROM "File" ORDER BY "createdAt", "id"`)
	if err != nil {
		return nil, fmt.Errorf("read the Zipline database: %w", err)
	}
	files, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ziplineFile])
	if err != nil {
		return nil, fmt.Errorf("read the Zipline database: %w", err)
	}
	return files, nil
}

// Import copies every Zipline file not yet in Vectr. Skips are listed in the report; an error stops
// the run, and the report then covers the files handled so far.
func Import(ctx context.Context, o Options) (Report, error) {
	var rep Report
	files, err := readFiles(ctx, o.ZiplineDB)
	if err != nil {
		return rep, err
	}
	for _, zf := range files {
		rep.Found++
		reason, err := importOne(ctx, o, zf)
		switch {
		case err != nil:
			return rep, fmt.Errorf("%s: %w", zf.Name, err)
		case errors.Is(reason, errPresent):
			rep.AlreadyPresent++
		case reason != nil:
			rep.Skipped = append(rep.Skipped, Skip{Name: zf.Name, Reason: reason.Error()})
		default:
			rep.Imported++
		}
	}
	return rep, nil
}

var errPresent = errors.New("already present")

func safeName(n string) bool {
	return n != "" && n != "." && n != ".." && !strings.ContainsAny(n, "/\\\x00")
}

// importOne returns a non-nil reason when the file is not imported (errPresent, or a skip), and err
// when the run must stop.
func importOne(ctx context.Context, o Options, zf ziplineFile) (reason, err error) {
	if !safeName(zf.Name) {
		return errors.New("name is not safe as a file name"), nil
	}
	if _, err := o.Store.FileByName(ctx, zf.Name); err == nil {
		return errPresent, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	// Zipline v4.3.2 hashes with node "argon2" defaults (argon2id); Vectr checks only argon2id.
	if zf.Password != nil && !strings.HasPrefix(*zf.Password, "$argon2id$") {
		return errors.New("password in a form Vectr cannot check"), nil
	}
	src, err := os.Open(filepath.Join(o.UploadsDir, zf.Name))
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("file missing in the Zipline uploads folder"), nil
	} else if err != nil {
		return nil, err
	}
	defer src.Close()
	if fi, err := src.Stat(); err != nil {
		return nil, err
	} else if !fi.Mode().IsRegular() {
		return errors.New("file missing in the Zipline uploads folder"), nil
	}
	if o.DryRun {
		return nil, nil
	}

	tmp, size, err := o.Storage.SaveTemp(src, math.MaxInt64)
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp) // a no-op once renamed into place
	mt, err := httpapi.DetectMime(tmp, zf.Name)
	if err != nil {
		return nil, err
	}
	nf := store.NewFile{UserID: o.UserID, Name: zf.Name, Mime: mt, Kind: httpapi.KindOf(mt, zf.Name), Size: size,
		PasswordHash: zf.Password, MaxViews: zf.MaxViews, ExpiresAt: zf.DeletesAt, CreatedAt: &zf.CreatedAt,
		Views: zf.Views}
	if zf.OriginalName != nil {
		nf.OriginalName = *zf.OriginalName
	}
	f, err := o.Store.InsertFile(ctx, nf)
	if errors.Is(err, store.ErrTaken) { // a duplicate name within Zipline, or a concurrent run
		return errPresent, nil
	} else if err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, o.Storage.FilePath(f.Name)); err != nil {
		if derr := o.Store.DeleteFile(context.WithoutCancel(ctx), f.ID); derr != nil {
			err = errors.Join(err, derr)
		}
		return nil, err
	}
	return nil, nil
}
