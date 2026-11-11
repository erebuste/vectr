package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/tagged/vectr/internal/db"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
)

func addDomain(t *testing.T, e *testutil.Env, c *http.Client, origin string) {
	t.Helper()
	adminRequest(t, c, "POST", e.URL+"/api/admin/domains", settingsBody(t, map[string]any{"origin": origin}), 201)
}

func chooseDomain(t *testing.T, e *testutil.Env, c *http.Client, origin any) {
	t.Helper()
	adminRequest(t, c, "PUT", e.URL+"/api/me/domain", settingsBody(t, map[string]any{"origin": origin}), 204)
}

func TestDomainsUpgradeKeepsLinkBase(t *testing.T) {
	ctx := context.Background()
	pool, err := db.Open(ctx, testutil.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	// Build the actual pre-domains schema, with both previous migrations recorded.
	for _, name := range []string{"0001_init.sql", "0002_upload_result.sql"} {
		b, err := os.ReadFile("../db/migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(b)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now());
		INSERT INTO schema_migrations(name) VALUES ('0001_init.sql'), ('0002_upload_result.sql');
		INSERT INTO settings VALUES ('link_base_url', 'HTTPS://Files.Example/');`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	if err := st.SeedSettings(ctx); err != nil {
		t.Fatal(err)
	}
	var origin string
	var primary bool
	if err := pool.QueryRow(ctx, "SELECT origin, is_primary FROM domains").Scan(&origin, &primary); err != nil {
		t.Fatal(err)
	}
	if origin != "https://files.example" || !primary {
		t.Fatalf("migrated domain: %q %v", origin, primary)
	}
	if _, err := st.Setting(ctx, "link_base_url"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("legacy setting: %v", err)
	}
}

func TestUploadUsesUserDefaultDomain(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	addDomain(t, e, a, "https://files.example")
	chooseDomain(t, e, a, "HTTPS://FILES.EXAMPLE/")
	status, reply := e.Upload(t, e.AdminToken, "x.txt", []byte("hello"), nil)
	if status != 200 || reply["url"] != "https://files.example/i/"+nameOf(t, reply) {
		t.Fatalf("upload: %d %v", status, reply)
	}
	me := decode(t, adminRequest(t, a, "GET", e.URL+"/api/me", "", 200))
	if me["domain"] != "https://files.example" || me["linkBaseUrl"] != me["domain"] || len(me["domains"].([]any)) != 2 {
		t.Fatalf("me: %v", me)
	}
	chooseDomain(t, e, a, nil)
	me = decode(t, adminRequest(t, a, "GET", e.URL+"/api/me", "", 200))
	if me["domain"] != "https://i.tagged.icu" {
		t.Fatalf("reset: %v", me)
	}
}

func TestUploadDomainHeaderOverride(t *testing.T) {
	e := splitEnv(t)
	a := e.Login(t, "admin", "admin-password")
	addDomain(t, e, a, "https://files.example")
	addDomain(t, e, a, "https://default.example")
	chooseDomain(t, e, a, "https://default.example")
	for _, origin := range []string{"https://files.example", "HTTPS://FILES.EXAMPLE/"} {
		status, reply := e.Upload(t, e.AdminToken, "x.txt", []byte("hello"), map[string]string{"X-Vectr-Domain": origin})
		if status != 200 || !strings.HasPrefix(reply["url"].(string), "https://files.example/i/") {
			t.Fatalf("override: %d %v", status, reply)
		}
	}
	for _, origin := range []string{"https://unlisted.example", "https://files.example/path", ""} {
		status, reply := e.Upload(t, e.AdminToken, "x.txt", []byte("hello"), map[string]string{"X-Vectr-Domain": origin})
		if status != 400 || reply["error"] != "X-Vectr-Domain is not valid." {
			t.Fatalf("invalid override: %d %v", status, reply)
		}
		status, reply = call(t, e, e.AdminToken, "POST", "/api/uploads", []byte(`{"filename":"x.txt","size":4}`), map[string]string{"X-Vectr-Domain": origin})
		if status != 400 || reply["error"] != "X-Vectr-Domain is not valid." {
			t.Fatalf("invalid split override: %d %v", status, reply)
		}
	}
}

func TestRemoveDomainFallsBackToPrimary(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	addDomain(t, e, a, "https://files.example")
	chooseDomain(t, e, a, "https://files.example")
	_, old := e.Upload(t, e.AdminToken, "old.txt", []byte("old link"), nil)
	adminRequest(t, a, "DELETE", e.URL+"/api/admin/domains/"+url.PathEscape("HTTPS://FILES.EXAMPLE/"), "", 204)
	status, reply := e.Upload(t, e.AdminToken, "x.txt", []byte("hello"), nil)
	if status != 200 || !strings.HasPrefix(reply["url"].(string), "https://i.tagged.icu/i/") {
		t.Fatalf("fallback: %d %v", status, reply)
	}
	var domain *string
	if err := e.Store.Pool.QueryRow(context.Background(), "SELECT default_domain FROM users WHERE username='admin'").Scan(&domain); err != nil || domain != nil {
		t.Fatalf("default: %v %v", domain, err)
	}
	if res := e.Get(t, "/i/"+nameOf(t, old), nil); res.StatusCode != 200 {
		t.Fatalf("existing file after domain removal: %d", res.StatusCode)
	}
}

func TestCannotRemovePrimary(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	if err := e.Store.RemoveDomain(context.Background(), "https://i.tagged.icu"); !errors.Is(err, store.ErrPrimary) {
		t.Fatalf("primary store guard: %v", err)
	}
	adminRequest(t, a, "DELETE", e.URL+"/api/admin/domains/"+url.PathEscape("https://i.tagged.icu"), "", 400)
	addDomain(t, e, a, "https://files.example")
	adminRequest(t, a, "POST", e.URL+"/api/admin/domains/primary", `{"origin":"HTTPS://FILES.EXAMPLE/"}`, 204)
	adminRequest(t, a, "DELETE", e.URL+"/api/admin/domains/"+url.PathEscape("https://i.tagged.icu"), "", 204)
	adminRequest(t, a, "POST", e.URL+"/api/admin/domains/primary", `{"origin":"https://missing.example"}`, 404)
	var domains []struct {
		Origin    string
		IsPrimary bool
	}
	res := adminRequest(t, a, "GET", e.URL+"/api/admin/domains", "", 200)
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(&domains); err != nil {
		t.Fatal(err)
	}
	if len(domains) != 1 || domains[0].Origin != "https://files.example" || !domains[0].IsPrimary {
		t.Fatalf("domains: %v", domains)
	}
}

func TestDomainValidation(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	for _, origin := range []string{"", "x.example", "ftp://x", "https://", "https://user:pass@x", "https://x/path", "https://x?", "https://x?query", "https://x#", "https://x#frag", "https://x//", "https://x/%2F"} {
		adminRequest(t, a, "POST", e.URL+"/api/admin/domains", settingsBody(t, map[string]any{"origin": origin}), 400)
	}
	addDomain(t, e, a, "HTTPS://FILES.EXAMPLE/")
	adminRequest(t, a, "POST", e.URL+"/api/admin/domains", `{"origin":"https://files.example"}`, 409)
	adminRequest(t, a, "PUT", e.URL+"/api/me/domain", `{"origin":"https://missing.example"}`, 400)
	for _, body := range []string{`{}`, `{"origin":4}`, `null`, `{"origin":null} {}`} {
		adminRequest(t, a, "PUT", e.URL+"/api/me/domain", body, 400)
	}
}

func TestFilesListUrlUsesUserDomain(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	addDomain(t, e, a, "https://files.example")
	_, reply := e.Upload(t, e.AdminToken, "x.txt", []byte("hello"), nil)
	chooseDomain(t, e, a, "https://files.example")
	adminRequest(t, a, "PUT", e.URL+"/api/admin/settings", `{"route":"/files"}`, 204)
	p := listPage(t, e, a, "")
	if len(p.Files) != 1 || p.Files[0].URL != "https://files.example/files/"+nameOf(t, reply) {
		t.Fatalf("files: %v", p.Files)
	}
	status, reply := e.Upload(t, e.AdminToken, "y.txt", []byte("hello"), nil)
	if status != 200 || !strings.HasPrefix(reply["url"].(string), "https://files.example/files/") {
		t.Fatalf("route: %d %v", status, reply)
	}
}

func TestSplitUploadCapturesDomain(t *testing.T) {
	for _, override := range []bool{false, true} {
		t.Run(map[bool]string{false: "default", true: "override"}[override], func(t *testing.T) {
			e := splitEnv(t)
			a := e.Login(t, "admin", "admin-password")
			addDomain(t, e, a, "https://files.example")
			var headers map[string]string
			if override {
				headers = map[string]string{"X-Vectr-Domain": "HTTPS://FILES.EXAMPLE/"}
			} else {
				chooseDomain(t, e, a, "https://files.example")
			}
			id := startSplit(t, e, e.AdminToken, "x.txt", 4, headers)
			chooseDomain(t, e, a, nil)
			mustPut(t, e, id, 0, "test")
			status, reply := complete(t, e, id)
			if status != 200 || !strings.HasPrefix(reply["url"].(string), "https://files.example/i/") {
				t.Fatalf("complete: %d %v", status, reply)
			}
			status, retried := complete(t, e, id)
			if status != 200 || retried["url"] != reply["url"] {
				t.Fatalf("retry: %d %v", status, retried)
			}
			status, polled := call(t, e, e.AdminToken, "GET", "/api/uploads/"+id, nil, nil)
			if status != 200 || polled["done"].(map[string]any)["url"] != reply["url"] {
				t.Fatalf("status: %d %v", status, polled)
			}
			id = startSplit(t, e, e.AdminToken, "y.txt", 4, map[string]string{"X-Vectr-Domain": "https://files.example"})
			adminRequest(t, a, "DELETE", e.URL+"/api/admin/domains/"+url.PathEscape("https://files.example"), "", 204)
			mustPut(t, e, id, 0, "test")
			status, reply = complete(t, e, id)
			if status != 200 || !strings.HasPrefix(reply["url"].(string), "https://i.tagged.icu/i/") {
				t.Fatalf("removed capture: %d %v", status, reply)
			}
		})
	}
}

func TestDomainsAuthorization(t *testing.T) {
	e := testutil.New(t)
	e.NewUser(t, "plain")
	c := e.Login(t, "plain", "plain-password")
	for _, route := range []struct{ method, path string }{{"GET", "/api/admin/domains"}, {"POST", "/api/admin/domains"}, {"POST", "/api/admin/domains/primary"}, {"DELETE", "/api/admin/domains/" + url.PathEscape("https://i.tagged.icu")}} {
		adminRequest(t, e.Client, route.method, e.URL+route.path, `{}`, 401)
		adminRequest(t, c, route.method, e.URL+route.path, `{}`, 403)
	}
	adminRequest(t, e.Client, "PUT", e.URL+"/api/me/domain", `{"origin":null}`, 401)
	a := e.Login(t, "admin", "admin-password")
	noXHR := &http.Client{Jar: a.Jar, Transport: e.Client.Transport}
	for _, route := range []struct{ method, path string }{{"POST", "/api/admin/domains"}, {"POST", "/api/admin/domains/primary"}, {"DELETE", "/api/admin/domains/" + url.PathEscape("https://i.tagged.icu")}, {"PUT", "/api/me/domain"}} {
		req, err := http.NewRequest(route.method, e.URL+route.path, strings.NewReader(`{"origin":"https://i.tagged.icu"}`))
		if err != nil {
			t.Fatal(err)
		}
		res, err := noXHR.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 403 {
			t.Fatalf("CSRF %s %s: %d", route.method, route.path, res.StatusCode)
		}
	}
}

func TestDomainsConcurrentMutations(t *testing.T) {
	e := testutil.New(t)
	ctx := context.Background()
	if err := e.Store.AddDomain(ctx, "https://files.example"); err != nil {
		t.Fatal(err)
	}
	// A removal racing promotion either wins before promotion or refuses the new primary.
	results := make(chan error, 2)
	start := make(chan struct{})
	go func() { <-start; results <- e.Store.SetPrimary(ctx, "https://files.example") }()
	go func() { <-start; results <- e.Store.RemoveDomain(ctx, "https://files.example") }()
	close(start)
	for range 2 {
		if err := <-results; err != nil && !errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrPrimary) {
			t.Fatal(err)
		}
	}
	domains, err := e.Store.Domains(ctx)
	if err != nil {
		t.Fatal(err)
	}
	primaryCount := 0
	for _, d := range domains {
		if d.IsPrimary {
			primaryCount++
		}
	}
	if primaryCount != 1 {
		t.Fatalf("primary count: %d, domains: %v", primaryCount, domains)
	}
}
