// Package zipline copies files from a Zipline v4 database (tested with 4.3.2 and 4.8.3) and uploads folder into Vectr.
// Zipline's data is only read: plain SELECTs in one read-only transaction, and source files opened
// for reading. Each file keeps its Zipline name, so its /i/<name> link is unchanged.
package zipline

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/jobs"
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
	// BeforePublish, when set, runs just before a file is published (a seam for race tests).
	BeforePublish func(name string)
}

type Skip struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// LockKey is the session-level pg_advisory_lock key on Vectr's database that serializes imports.
const LockKey = 7_465_637_473 // db's migration lock + 1

// Note is something the owner should know about a file that was handled anyway.
type Note struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// Report is printed by the command-line import and stored as the panel import job's result.
type Report struct {
	Found          int    `json:"found"`
	Imported       int    `json:"imported"`
	AlreadyPresent int    `json:"alreadyPresent"`
	Skipped        []Skip `json:"skipped"`
	Notes          []Note `json:"notes"`
}

// PoolConfig parses spec, Zipline's database: a Postgres URL or key=value string, or a bare database
// name on vectrURL's server. The error never quotes spec (it can hold a password).
func PoolConfig(spec, vectrURL string) (*pgxpool.Config, error) {
	var cfg *pgxpool.Config
	var err error
	if strings.ContainsAny(spec, ":=") { // a URL or key=value string
		cfg, err = pgxpool.ParseConfig(spec)
	} else if cfg, err = pgxpool.ParseConfig(vectrURL); err == nil { // a bare name: Vectr's server
		cfg.ConnConfig.Database = spec
	}
	if err != nil {
		return nil, errors.New("not a valid Postgres connection string")
	}
	return cfg, nil
}

// ImportFrom connects to spec (see PoolConfig) for the run and imports with o.
func ImportFrom(ctx context.Context, spec, vectrURL string, o Options) (Report, error) {
	cfg, err := PoolConfig(spec, vectrURL)
	if err != nil {
		return Report{}, jobs.SafeError("The Zipline database address is " + err.Error() + ".")
	}
	if o.ZiplineDB, err = pgxpool.NewWithConfig(ctx, cfg); err != nil {
		return Report{}, err
	}
	defer o.ZiplineDB.Close()
	return Import(ctx, o)
}

// ziplineFile is one row of Zipline's "File" table (see the schemas in testdata).
type ziplineFile struct {
	Name         string
	OriginalName *string
	Size         int64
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
	// "createdAt" and "deletesAt" are timestamp without time zone holding UTC up to v4.7 (Prisma) and
	// timestamptz from v4.8 (Drizzle); pgx reads both as the same instant.
	rows, err := tx.Query(ctx, `SELECT "name", "originalName", "size", "createdAt", "deletesAt", "maxViews", "views", "password"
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
func Import(ctx context.Context, o Options) (rep Report, err error) {
	unlock, err := LockImports(ctx, o.Store)
	if err != nil {
		return rep, err
	}
	defer unlock()
	files, err := readFiles(ctx, o.ZiplineDB)
	if err != nil {
		return rep, err
	}
	// Every source lookup stays inside the uploads folder, whatever symlinks it holds.
	root, err := os.OpenRoot(o.UploadsDir)
	if err != nil {
		return rep, fmt.Errorf("open the Zipline uploads folder: %w", err)
	}
	defer root.Close()
	for _, zf := range files {
		rep.Found++
		r, err := importOne(ctx, o, root, zf)
		switch {
		case err != nil:
			return rep, fmt.Errorf("%s: %w", zf.Name, err)
		case r.present:
			rep.AlreadyPresent++
		case r.skip != "":
			rep.Skipped = append(rep.Skipped, Skip{Name: zf.Name, Reason: r.skip})
		default:
			rep.Imported++
			for _, n := range r.notes {
				rep.Notes = append(rep.Notes, Note{Name: zf.Name, Text: n})
			}
		}
	}
	return rep, nil
}

// LockImports takes LockKey on one connection held until unlock, so only one import runs at a time
// (place replaces destination files, which is safe only without a concurrent import). The Vectr
// import takes it too.
func LockImports(ctx context.Context, st *store.Store) (unlock func(), err error) {
	conn, err := st.Pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	var ok bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", LockKey).Scan(&ok); err != nil || !ok {
		conn.Release()
		if err == nil {
			err = jobs.SafeError("Another import is already running.")
		}
		return nil, err
	}
	return func() {
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, err := conn.Exec(uctx, "SELECT pg_advisory_unlock($1)", LockKey); err != nil {
			// Never return a connection that may still hold the lock to the pool; closing it releases the lock.
			conn.Hijack().Close(uctx)
			return
		}
		conn.Release()
	}, nil
}

// result is one file's outcome: already present, skipped (skip is the reason), or imported (with notes).
type result struct {
	present bool
	skip    string
	notes   []string
}

func safeName(n string) bool {
	return n != "" && n != "." && n != ".." && !strings.ContainsAny(n, "/\\\x00")
}

// importOne inserts the row, then places the bytes. An interrupted run leaves at worst a row
// without bytes, which the next run restores, or bytes without a row, which the next run replaces.
func importOne(ctx context.Context, o Options, root *os.Root, zf ziplineFile) (r result, err error) {
	if !safeName(zf.Name) {
		return result{skip: "name is not safe as a file name"}, nil
	}
	dest := o.Storage.FilePath(zf.Name)
	restore := false
	row, err := o.Store.FileByName(ctx, zf.Name)
	switch {
	case err == nil:
		_, err := os.Lstat(dest)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return r, err
		}
		// Restore only bytes that are gone, and only for the row this Zipline file made (same creation time).
		if err == nil || !row.CreatedAt.Equal(zf.CreatedAt) {
			return result{present: true}, nil
		}
		restore = true
		r.notes = append(r.notes, "restored missing bytes")
	case !errors.Is(err, store.ErrNotFound):
		return r, err
	}
	// Zipline v4 hashes with node "argon2" defaults (argon2id); Vectr checks only argon2id.
	if !restore && zf.Password != nil && !httpapi.ValidPasswordHash(*zf.Password) {
		return result{skip: "password in a form Vectr cannot check"}, nil
	}
	src, size, skip, err := openSource(root, zf.Name)
	if err != nil || skip != "" {
		return result{skip: skip}, err
	}
	defer src.Close()
	if o.DryRun {
		return withSizeNote(r, size, zf.Size), nil
	}

	tmp, size, err := o.Storage.SaveTemp(src, math.MaxInt64)
	if err != nil {
		return r, err
	}
	defer os.Remove(tmp) // dest is a hard link to it, so this only drops the temp name
	mt, err := httpapi.DetectMime(tmp, zf.Name, true)
	if err != nil {
		return r, err
	}
	if o.BeforePublish != nil {
		o.BeforePublish(zf.Name)
	}
	// Publish as uploads do: under the publication lock, and with the row claiming the name before
	// any bytes move (the database makes that claim hold across processes too). A name taken since
	// the check above is skipped; its bytes are never touched.
	o.Storage.LockFiles()
	defer o.Storage.UnlockFiles()
	if restore {
		// No replacing: bytes that appeared since the check belong to whoever placed them.
		if err := os.Link(tmp, dest); errors.Is(err, fs.ErrExist) {
			return result{present: true}, nil
		} else if err != nil {
			return r, err
		}
		return withSizeNote(r, size, zf.Size), nil
	}
	nf := store.NewFile{UserID: o.UserID, Name: zf.Name, Mime: mt, Kind: httpapi.KindOf(mt, zf.Name), Size: size,
		PasswordHash: zf.Password, MaxViews: zf.MaxViews, ExpiresAt: zf.DeletesAt, CreatedAt: &zf.CreatedAt,
		Views: zf.Views}
	if zf.OriginalName != nil {
		nf.OriginalName = *zf.OriginalName
	}
	f, err := o.Store.InsertFile(ctx, nf)
	if errors.Is(err, store.ErrTaken) {
		return result{skip: "name was taken during the import"}, nil
	}
	if err != nil {
		return r, err
	}
	// The name is ours now, so a file already at dest has no row: an earlier run's leftover.
	if err := place(tmp, dest); err != nil {
		if derr := o.Store.DeleteFile(context.WithoutCancel(ctx), f.ID); derr != nil {
			err = errors.Join(err, derr)
		}
		return r, err
	}
	return withSizeNote(r, size, zf.Size), nil
}

func withSizeNote(r result, size, recorded int64) result {
	if size != recorded {
		r.notes = append(r.notes, fmt.Sprintf("size %d bytes, Zipline recorded %d", size, recorded))
	}
	return r
}

// openSource opens a regular file in the uploads folder. Symlinks are not followed; anything but a
// regular file is a skip.
func openSource(root *os.Root, name string) (f *os.File, size int64, skip string, err error) {
	fi, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, "file missing in the Zipline uploads folder", nil
	} else if err != nil {
		return nil, 0, "", err
	}
	if !fi.Mode().IsRegular() {
		return nil, 0, "not a regular file", nil
	}
	if f, err = root.Open(name); err != nil {
		return nil, 0, "", err
	}
	// Recheck the opened file, in case the name was swapped after Lstat.
	if fi, err = f.Stat(); err != nil || !fi.Mode().IsRegular() {
		f.Close()
		if err != nil {
			return nil, 0, "", err
		}
		return nil, 0, "not a regular file", nil
	}
	return f, fi.Size(), "", nil
}

// place hard-links tmp at dest. Call it only holding dest's row: every writer claims the row before
// placing bytes, so a file already at dest has no row (an interrupted run left it) and is replaced.
func place(tmp, dest string) error {
	err := os.Link(tmp, dest)
	if errors.Is(err, fs.ErrExist) {
		if err = os.Remove(dest); err == nil {
			err = os.Link(tmp, dest)
		}
	}
	return err
}
