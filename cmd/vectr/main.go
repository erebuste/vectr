// Command vectr is the Vectr file upload server.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tagged/vectr/internal/config"
	"github.com/tagged/vectr/internal/db"
	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/janitor"
	"github.com/tagged/vectr/internal/jobs"
	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/thumb"
	"github.com/tagged/vectr/internal/vectrimport"
	"github.com/tagged/vectr/internal/zipline"
	"github.com/tagged/vectr/web"
)

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "import-zipline":
		err = importZipline(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q (want: serve, import-zipline)", cmd)
	}
	if err != nil {
		// One line: pgx errors can span several (one per address tried).
		fmt.Fprintln(os.Stderr, "vectr:", strings.Join(strings.Fields(err.Error()), " "))
		os.Exit(1)
	}
}

func serve() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	st, err := storage.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		return err
	}
	users := store.New(pool)
	if err := users.SeedSettings(ctx); err != nil {
		return err
	}
	if err := ensureAdmin(ctx, users); err != nil {
		return err
	}
	jobRunner, err := jobs.New(ctx, users, time.Now)
	if err != nil {
		return err
	}
	pending, err := users.PendingThumbs(ctx)
	if err != nil {
		return fmt.Errorf("read pending thumbnails: %w", err)
	}
	queue := thumb.NewQueue(users, st, 2)
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); queue.Run(ctx) }()
	defer func() { cancel(); <-workerDone }()
	for _, id := range pending {
		queue.Enqueue(id)
	}
	panel, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler: httpapi.New(httpapi.Deps{Store: users, Storage: st, Config: cfg, Thumbs: queue, Panel: panel, Jobs: jobRunner,
			ImportVectr: func(ctx context.Context, zipPath string, userID int64, settings store.ServerSettings) (any, error) {
				return vectrimport.Import(ctx, zipPath, userID, users, st, settings)
			},
			ImportZipline: func(ctx context.Context, z httpapi.ZiplineImport) (any, error) {
				return zipline.ImportFrom(ctx, z.DatabaseURL, cfg.DatabaseURL, zipline.Options{UploadsDir: z.UploadsDir,
					Store: users, Storage: st, UserID: z.UserID, DryRun: z.DryRun})
			}}),
		ReadHeaderTimeout: 30 * time.Second,
	}
	jobsDone := make(chan struct{})
	go func() { defer close(jobsDone); jobRunner.Run(ctx) }()
	defer func() { cancel(); <-jobsDone }()
	go janitor.Run(ctx, users, st, time.Minute)
	fmt.Fprintln(os.Stderr, "vectr: listening on", ln.Addr())
	return srv.Serve(ln)
}

// importZipline copies a Zipline v4.3.2 instance's files into Vectr (DATABASE_URL, DATA_DIR) and prints
// the report. Skips are not errors. After a real run it generates the thumbnails before returning.
func importZipline(args []string) error {
	fs := flag.NewFlagSet("import-zipline", flag.ContinueOnError)
	ziplineDB := fs.String("zipline-db", "", "Zipline's Postgres URL, or a bare database name on Vectr's own Postgres server")
	uploads := fs.String("uploads", "", "Zipline's uploads folder (only read)")
	username := fs.String("user", "", "the Vectr user who receives every file")
	dryRun := fs.Bool("dry-run", false, "check and report only; write nothing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *ziplineDB == "" || *uploads == "" || *username == "" || fs.NArg() > 0 {
		return errors.New("usage: vectr import-zipline -zipline-db <postgres url> -uploads <dir> -user <vectr username> [-dry-run]")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	st, err := storage.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		return err
	}
	zcfg, err := zipline.PoolConfig(*ziplineDB, cfg.DatabaseURL)
	if err != nil {
		return errors.New("-zipline-db is " + err.Error())
	}
	zpool, err := pgxpool.NewWithConfig(ctx, zcfg)
	if err != nil {
		return fmt.Errorf("zipline database: %w", err)
	}
	defer zpool.Close()
	users := store.New(pool)
	user, err := users.UserByName(ctx, *username)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("no Vectr user %q", *username)
	} else if err != nil {
		return err
	}

	rep, err := zipline.Import(ctx, zipline.Options{ZiplineDB: zpool, UploadsDir: *uploads, Store: users, Storage: st,
		UserID: user.ID, DryRun: *dryRun})
	if *dryRun {
		fmt.Println("dry run: nothing was written")
	}
	fmt.Println("found:", rep.Found)
	fmt.Println("imported:", rep.Imported)
	fmt.Println("already present:", rep.AlreadyPresent)
	fmt.Println("skipped:", len(rep.Skipped))
	for _, s := range rep.Skipped {
		fmt.Printf("skipped %s: %s\n", s.Name, s.Reason)
	}
	for _, n := range rep.Notes {
		fmt.Printf("note %s: %s\n", n.Name, n.Text)
	}
	if err != nil || *dryRun {
		return err
	}

	pending, err := users.PendingThumbs(ctx)
	if err != nil {
		return fmt.Errorf("read pending thumbnails: %w", err)
	}
	fmt.Println("thumbnails:", len(pending), "to make")
	queue := thumb.NewQueue(users, st, 2)
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); queue.Run(ctx) }()
	for i, id := range pending {
		queue.Enqueue(id)
		if (i+1)%1000 == 0 { // the queue holds 1024 jobs and drops the rest
			queue.Wait()
		}
	}
	queue.Wait()
	cancel()
	<-workerDone
	fmt.Println("thumbnails: done")
	return nil
}

// ensureAdmin creates the first admin from the environment when the database has no users.
func ensureAdmin(ctx context.Context, s *store.Store) error {
	n, err := s.CountUsers(ctx)
	if err != nil || n > 0 {
		return err
	}
	name, pw := os.Getenv("VECTR_ADMIN_USER"), os.Getenv("VECTR_ADMIN_PASSWORD")
	if name == "" || pw == "" {
		return errors.New("no users exist: set VECTR_ADMIN_USER and VECTR_ADMIN_PASSWORD")
	}
	if !httpapi.ValidUsername(name) || !httpapi.ValidPassword(pw) {
		return errors.New("VECTR_ADMIN_USER must be 3-32 letters, digits, _ or -, and VECTR_ADMIN_PASSWORD at least 8 characters")
	}
	hash, err := httpapi.HashPassword(pw)
	if err != nil {
		return err
	}
	_, err = s.CreateUser(ctx, name, hash, "admin")
	return err
}
