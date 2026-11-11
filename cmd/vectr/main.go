// Command vectr is the Vectr file upload server.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/tagged/vectr/internal/config"
	"github.com/tagged/vectr/internal/db"
	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/janitor"
	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/thumb"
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
	default:
		err = fmt.Errorf("unknown command %q (want: serve)", cmd)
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
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           httpapi.New(httpapi.Deps{Store: users, Storage: st, Config: cfg, Thumbs: queue}),
		ReadHeaderTimeout: 30 * time.Second,
	}
	go janitor.Run(ctx, users, st, time.Minute)
	fmt.Fprintln(os.Stderr, "vectr: listening on", ln.Addr())
	return srv.Serve(ln)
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
