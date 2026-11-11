// Command vectr is the Vectr file upload server.
package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/tagged/vectr/internal/config"
	"github.com/tagged/vectr/internal/db"
	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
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
	ctx := context.Background()
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           httpapi.New(httpapi.Deps{Store: store.New(pool), Storage: st, Config: cfg}),
		ReadHeaderTimeout: 30 * time.Second,
	}
	fmt.Fprintln(os.Stderr, "vectr: listening on", ln.Addr())
	return srv.Serve(ln)
}
