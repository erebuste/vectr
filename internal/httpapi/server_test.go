package httpapi_test

import (
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/testutil"
)

func TestHealthz(t *testing.T) {
	env := testutil.New(t)
	res := env.Get(t, "/healthz", nil)
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d, body %s", res.StatusCode, body)
	}
	if got := strings.TrimSpace(string(body)); got != `{"ok":true}` {
		t.Fatalf("body %q", got)
	}
}

func TestHealthzFailsWhenDataDirGone(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) { d.Logger = log.New(io.Discard, "", 0) }) // failure is expected
	if err := os.RemoveAll(env.Storage.Dir); err != nil {
		t.Fatal(err)
	}
	res := env.Get(t, "/healthz", nil)
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusServiceUnavailable || strings.TrimSpace(string(body)) != `{"ok":false}` {
		t.Fatalf("status %d body %q, want 503 {\"ok\":false}", res.StatusCode, body)
	}
}
