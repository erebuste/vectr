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

// A database at 0007 may hold several unfinished import uploads per user; 0008 keeps the newest.
func TestMigrate0008KeepsNewestImportUpload(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := env.Store.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Back to schema 0007: 0008 only adds the index.
	exec(`DROP INDEX uploads_one_import`)
	exec(`DELETE FROM schema_migrations WHERE name = '0008_one_import_upload.sql'`)
	admin, err := env.Store.UserByName(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	seed := func(id, options string, age int, jobID *int64) {
		exec(`INSERT INTO uploads (id, user_id, filename, size, chunk_bytes, options, created_at, job_id)
			VALUES ($1, $2, 'export.zip', 1, 1, $3, now() - make_interval(hours => $4), $5)`, id, admin.ID, options, age, jobID)
	}
	const (
		oldest = "00000000-0000-0000-0000-000000000001"
		older  = "00000000-0000-0000-0000-000000000002"
		newest = "00000000-0000-0000-0000-000000000003"
		plain  = "00000000-0000-0000-0000-000000000004"
		done   = "00000000-0000-0000-0000-000000000005"
	)
	seed(oldest, `{"purpose":"import"}`, 3, nil)
	seed(older, `{"purpose":"import"}`, 2, nil)
	seed(newest, `{"purpose":"import"}`, 1, nil)
	seed(plain, `{}`, 4, nil)
	job := int64(1)
	seed(done, `{"purpose":"import"}`, 5, &job)
	if err := db.Migrate(ctx, env.Store.Pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	rows, err := env.Store.Pool.Query(ctx, `SELECT id::text FROM uploads ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		kept = append(kept, id)
	}
	if strings.Join(kept, " ") != strings.Join([]string{newest, plain, done}, " ") {
		t.Fatalf("kept %v", kept)
	}
}
