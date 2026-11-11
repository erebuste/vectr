package db_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/tagged/vectr/internal/db"
	"github.com/tagged/vectr/internal/testutil"
)

func TestMigrateTwiceIsHarmless(t *testing.T) {
	env := testutil.New(t) // already migrated once
	ctx := context.Background()
	for i := range 2 {
		if err := db.Migrate(ctx, env.Store.Pool); err != nil {
			t.Fatalf("migrate #%d: %v", i+1, err)
		}
	}
	var n int
	if err := env.Store.Pool.QueryRow(ctx, "SELECT count(*) FROM schema_migrations").Scan(&n); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	if n != len(files) {
		t.Fatalf("schema_migrations has %d rows, want %d", n, len(files))
	}
}

func TestMigrateConcurrentFirstStart(t *testing.T) {
	ctx := context.Background()
	pool, err := db.Open(ctx, testutil.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	errs := make(chan error, 4)
	for range 4 {
		go func() { errs <- db.Migrate(ctx, pool) }()
	}
	for range 4 {
		if err := <-errs; err != nil {
			t.Errorf("concurrent migrate: %v", err)
		}
	}
}

func TestOpenDoesNotLeakPassword(t *testing.T) {
	for _, u := range []string{
		"postgres://vectr:hunter2secret@db:notaport/vectr",
		"postgres://vectr:hunter2%zzsecret@db/vectr",
		"postgres://vectr:hunter2secret@db/vectr?sslmode=bogus",
		"host=db password=hunter2secret port=x",
	} {
		_, err := db.Open(context.Background(), u)
		if err == nil {
			t.Errorf("%s: want an error", u)
		} else if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("error leaks the password: %v", err)
		}
	}
}
