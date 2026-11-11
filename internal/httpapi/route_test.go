package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/testutil"
)

func setRoute(t *testing.T, env *testutil.Env, route string) {
	t.Helper()
	c := env.Login(t, "admin", "admin-password")
	in := defaultServerSettings()
	in["route"] = route
	adminRequest(t, c, "PUT", env.URL+"/api/admin/settings", settingsBody(t, in), 204)
}

func TestRouteChangeServesNewRoute(t *testing.T) {
	env := testutil.New(t)
	old := upload(t, env, "old.png", pngBytes, nil)
	oldName := strings.TrimPrefix(old, "/i/")
	setRoute(t, env, "/f")

	path := upload(t, env, "shot.png", pngBytes, nil)
	name, ok := strings.CutPrefix(path, "/f/")
	if !ok {
		t.Fatalf("link path %q, want /f/<name>", path)
	}
	for _, p := range []string{path, "/f/" + oldName} {
		if res := env.Get(t, p, nil); res.StatusCode != 200 || readBody(t, res) != string(pngBytes) {
			t.Fatalf("%s: status %d", p, res.StatusCode)
		}
	}
	if res := send(t, env.Client, "HEAD", env.URL+path, nil, nil); res.StatusCode != 200 {
		t.Fatalf("HEAD %s: status %d", path, res.StatusCode)
	}
	wantNotFound(t, env.Get(t, "/i/"+name, nil))
	wantNotFound(t, env.Get(t, old, nil))
	wantNotFound(t, env.Get(t, path+"/extra", nil))
	wantNotFound(t, env.Get(t, "/f/", nil))
	wantNotFound(t, env.Get(t, "/f/..%2f..%2fetc%2fpasswd", nil))
	if res := send(t, env.Client, "PUT", env.URL+path, nil, nil); res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("PUT %s: status %d", path, res.StatusCode)
	}

	// /raw does not move; a non-text file redirects to the current route.
	res := send(t, noRedirect(env), "GET", env.URL+"/raw/"+name, nil, nil)
	if res.StatusCode != 302 || res.Header.Get("Location") != path {
		t.Fatalf("raw: status %d Location %q, want 302 %s", res.StatusCode, res.Header.Get("Location"), path)
	}
}

func TestRouteChangeOldRouteNotPanel(t *testing.T) {
	const page = "<!doctype html>panel-index"
	env := testutil.New(t, panelWithIndex(page))
	old := upload(t, env, "old.png", pngBytes, nil)
	setRoute(t, env, "/f")

	wantNotFound(t, env.Get(t, old, nil))
	path := upload(t, env, "shot.png", pngBytes, nil)
	if res := env.Get(t, path, nil); res.StatusCode != 200 || readBody(t, res) != string(pngBytes) {
		t.Fatalf("%s: status %d", path, res.StatusCode)
	}
	wantNotFound(t, env.Get(t, path+"/extra", nil))
	// Panel pages still work.
	if res := env.Get(t, "/files", nil); res.StatusCode != 200 || readBody(t, res) != page {
		t.Fatalf("/files: status %d", res.StatusCode)
	}
}

func TestRouteRetiredRoutesStayNotFound(t *testing.T) {
	const page = "<!doctype html>panel-index"
	env := testutil.New(t, panelWithIndex(page))
	name := strings.TrimPrefix(upload(t, env, "shot.png", pngBytes, nil), "/i/")
	wantServed := func(p string) {
		t.Helper()
		if res := env.Get(t, p, nil); res.StatusCode != 200 || readBody(t, res) != string(pngBytes) {
			t.Fatalf("%s: status %d", p, res.StatusCode)
		}
	}
	wantRetired := func(p string) {
		t.Helper()
		wantNotFound(t, env.Get(t, p, nil))
		res := send(t, env.Client, "HEAD", env.URL+p, nil, nil)
		if ct := res.Header.Get("Content-Type"); res.StatusCode != 404 || !strings.HasPrefix(ct, "text/plain") {
			t.Fatalf("HEAD %s: status %d type %q, want 404 text/plain", p, res.StatusCode, ct)
		}
	}
	setRoute(t, env, "/f")
	setRoute(t, env, "/g")
	wantServed("/g/" + name)
	wantRetired("/i/" + name)
	wantRetired("/f/" + name)
	wantRetired("/f/unknown")

	// A retired route chosen again is active again; the one it replaced is retired.
	setRoute(t, env, "/f")
	wantServed("/f/" + name)
	wantRetired("/g/" + name)
	wantRetired("/i/" + name)
	if res := env.Get(t, "/files", nil); res.StatusCode != 200 || readBody(t, res) != page {
		t.Fatalf("/files: status %d", res.StatusCode)
	}

	// Retired routes are persisted, not process-local.
	d := httpapi.Deps{Store: env.Store, Storage: env.Storage}
	panelWithIndex(page)(&d)
	restarted := httptest.NewTLSServer(httpapi.New(d))
	defer restarted.Close()
	for _, p := range []string{"/i/" + name, "/g/" + name} {
		wantNotFound(t, send(t, env.Client, "GET", restarted.URL+p, nil, nil))
	}
}

func TestRouteReservedRefused(t *testing.T) {
	env := testutil.New(t)
	c := env.Login(t, "admin", "admin-password")
	for _, route := range []string{"/api", "/raw", "/assets", "/healthz", "/login", "/register", "/files",
		"/upload", "/stats", "/settings", "/admin", "/exports", "/uploaders"} {
		in := defaultServerSettings()
		in["route"] = route
		res := adminRequest(t, c, "PUT", env.URL+"/api/admin/settings", settingsBody(t, in), 400)
		if msg, _ := decode(t, res)["error"].(string); msg == "" {
			t.Errorf("%s: missing error", route)
		}
	}
	if got := readServerSettings(t, c, env.URL)["route"]; got != "/i" {
		t.Fatalf("route = %v", got)
	}
}

func TestRoutePasswordCookiePath(t *testing.T) {
	env := testutil.New(t)
	setRoute(t, env, "/f")
	path := upload(t, env, "main.go", []byte("package main\n"), map[string]string{"X-Vectr-Password": "hunter22"})
	name := strings.TrimPrefix(path, "/f/")

	// The password page under /raw posts to the current route.
	if body := readBody(t, env.Get(t, "/raw/"+name, nil)); !strings.Contains(body, `action="`+path+`"`) {
		t.Fatalf("raw password page %q, want action %s", body, path)
	}

	res := postPassword(t, env, path, "hunter22")
	if res.StatusCode != 303 || res.Header.Get("Location") != path {
		t.Fatalf("status %d Location %q", res.StatusCode, res.Header.Get("Location"))
	}
	var unlock *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == "vu_"+name {
			unlock = c
		}
	}
	if unlock == nil || unlock.Path != path {
		t.Fatalf("cookie %+v, want Path %s", unlock, path)
	}
	res = send(t, env.Client, "GET", env.URL+path, nil, map[string]string{"Cookie": unlock.Name + "=" + unlock.Value})
	if body := readBody(t, res); res.StatusCode != 200 || body != "package main\n" {
		t.Fatalf("with cookie: status %d body %q", res.StatusCode, body)
	}
}
