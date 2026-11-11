package db_test

import (
	"context"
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
	if n != 1 {
		t.Fatalf("schema_migrations has %d rows, want 1", n)
	}
}
