package httpapi_test

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/testutil"
)

func panelWithIndex(page string) func(*httpapi.Deps) {
	return func(d *httpapi.Deps) {
		d.Panel = fstest.MapFS{
			"index.html":    &fstest.MapFile{Data: []byte(page)},
			"assets/app.js": &fstest.MapFile{Data: []byte("console.log(1)")},
		}
	}
}

func TestPanelFallbackServesIndex(t *testing.T) {
	const page = "<!doctype html><title>panel</title>"
	env := testutil.New(t, panelWithIndex(page))
	res := env.Get(t, "/files", nil)
	body := readBody(t, res)
	if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Type"), "text/html") || body != page {
		t.Fatalf("status %d type %q body %q", res.StatusCode, res.Header.Get("Content-Type"), body)
	}
	if cc := res.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("Cache-Control %q, want no-cache", cc)
	}
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "script-src 'self'") {
		t.Errorf("Content-Security-Policy %q", csp)
	}
	for k, want := range map[string]string{"X-Frame-Options": "DENY", "X-Content-Type-Options": "nosniff", "Referrer-Policy": "same-origin"} {
		if got := res.Header.Get(k); got != want {
			t.Errorf("%s %q, want %q", k, got, want)
		}
	}

	head := send(t, env.Client, "HEAD", env.URL+"/files", nil, nil)
	if head.StatusCode != 200 || !strings.Contains(head.Header.Get("Content-Type"), "text/html") || readBody(t, head) != "" {
		t.Fatalf("HEAD status %d type %q", head.StatusCode, head.Header.Get("Content-Type"))
	}

	asset := env.Get(t, "/assets/app.js", nil)
	if ab := readBody(t, asset); asset.StatusCode != 200 || ab != "console.log(1)" {
		t.Fatalf("asset status %d body %q", asset.StatusCode, ab)
	}
	if cc := asset.Header.Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Errorf("asset Cache-Control %q", cc)
	}
}

func TestPanelDoesNotShadowApi(t *testing.T) {
	env := testutil.New(t, panelWithIndex("<!doctype html>panel-index"))
	res := env.Get(t, "/api/nope", nil)
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 404 || !strings.Contains(res.Header.Get("Content-Type"), "application/json") || strings.Contains(string(b), "panel-index") {
		t.Fatalf("api status %d type %q body %q", res.StatusCode, res.Header.Get("Content-Type"), b)
	}
	var payload struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(b, &payload) != nil || payload.Error != "Not found." {
		t.Fatalf("api body %q", b)
	}
	wantNotFound(t, env.Get(t, "/i/nope.png", nil))
}

func TestPanelMissingBuild(t *testing.T) {
	env := testutil.New(t)
	res := env.Get(t, "/files", nil)
	if body := readBody(t, res); res.StatusCode != 404 || body != "The web panel is not built into this binary." {
		t.Fatalf("status %d body %q", res.StatusCode, body)
	}
}
