package testutil_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/tagged/vectr/internal/testutil"
)

func TestNewUsesItsOwnDatabase(t *testing.T) {
	// pgx lets a dbname query parameter override the URL path.
	t.Setenv("VECTR_TEST_DATABASE_URL", os.Getenv("VECTR_TEST_DATABASE_URL")+"?dbname=postgres")
	env := testutil.New(t)
	var name string
	if err := env.Store.Pool.QueryRow(context.Background(), "SELECT current_database()").Scan(&name); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(name, "vectr_test_") {
		t.Fatalf("connected to %q, want vectr_test_<random>", name)
	}
}
