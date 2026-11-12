package httpapi_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
)

func adminRequest(t *testing.T, c *http.Client, method, endpoint, body string, status int) *http.Response {
	t.Helper()
	r, err := http.NewRequest(method, endpoint, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Requested-With", "vectr")
	res, err := c.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	if res.StatusCode != status {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("%s %s: status %d, want %d; body %s", method, endpoint, res.StatusCode, status, body)
	}
	return res
}

func newInvite(t *testing.T, e *testutil.Env, c *http.Client, body string) string {
	t.Helper()
	res := adminRequest(t, c, "POST", e.URL+"/api/admin/invites", body, 201)
	m := decode(t, res)
	code, ok := m["code"].(string)
	if !ok {
		t.Fatalf("missing code: %v", m)
	}
	b, err := base64.RawURLEncoding.DecodeString(code)
	if err != nil || len(b) != 16 {
		t.Fatalf("invalid code %q: %v", code, err)
	}
	if u, _ := m["url"].(string); !strings.HasPrefix(u, "https://") || !strings.HasSuffix(u, "/register?invite="+code) {
		t.Fatalf("invite URL: %v", m)
	}
	if body == "{}" && m["expiresAt"] != nil {
		t.Fatalf("unexpected expiry: %v", m)
	}
	return code
}

func registerBody(code, name string) string {
	b, _ := json.Marshal(map[string]string{"code": code, "username": name, "password": "register-password"})
	return string(b)
}

func TestInviteRegisterFlow(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	code := newInvite(t, e, a, "{}")
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Transport: e.Client.Transport, Jar: jar}
	res := adminRequest(t, c, "POST", e.URL+"/api/register", registerBody(code, "newuser"), 200)
	if m := decode(t, res); m["username"] != "newuser" || m["role"] != "user" || m["id"] == nil {
		t.Fatalf("register: %v", m)
	}
	if len(res.Cookies()) != 1 {
		t.Fatal("missing session cookie")
	}
	cookie := res.Cookies()[0]
	if cookie.Name != "vectr_session" || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge != 30*24*3600 {
		t.Fatalf("cookie: %+v", cookie)
	}
	adminRequest(t, c, "GET", e.URL+"/api/me", "", 200)
	var invites []struct {
		Code   string
		UsedBy *string
	}
	res = adminRequest(t, a, "GET", e.URL+"/api/admin/invites", "", 200)
	if err := json.NewDecoder(res.Body).Decode(&invites); err != nil {
		t.Fatal(err)
	}
	if len(invites) != 1 || invites[0].Code != code || invites[0].UsedBy == nil || *invites[0].UsedBy != "newuser" {
		t.Fatalf("invites: %+v", invites)
	}
	e.Login(t, "newuser", "register-password")
}

func TestInviteSingleUse(t *testing.T) {
	e := testutil.New(t)
	code := newInvite(t, e, e.Login(t, "admin", "admin-password"), "{}")
	adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody(code, "first"), 200)
	res := adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody(code, "second"), 400)
	if decode(t, res)["error"] != "This invite is not valid any more." {
		t.Fatal("wrong error")
	}
}

func TestInviteExpired(t *testing.T) {
	e := testutil.New(t)
	code := newInvite(t, e, e.Login(t, "admin", "admin-password"), `{"expiresInHours":1}`)
	e.Clock.Advance(2 * time.Hour)
	res := adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody(code, "first"), 400)
	if decode(t, res)["error"] != "This invite is not valid any more." {
		t.Fatal("wrong error")
	}
}

func TestInviteDeleted(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	code := newInvite(t, e, a, "{}")
	adminRequest(t, a, "DELETE", e.URL+"/api/admin/invites/"+code, "", 204)
	adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody(code, "first"), 400)
}

func TestRegisterConcurrent(t *testing.T) {
	e := testutil.New(t)
	code := newInvite(t, e, e.Login(t, "admin", "admin-password"), "{}")
	start := make(chan struct{})
	statuses := make(chan int, 2)
	var wg sync.WaitGroup
	for _, name := range []string{"first", "second"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			r, _ := http.NewRequest("POST", e.URL+"/api/register", strings.NewReader(registerBody(code, name)))
			r.Header.Set("X-Requested-With", "vectr")
			res, err := e.Client.Do(r)
			if err != nil {
				t.Error(err)
				return
			}
			defer res.Body.Close()
			statuses <- res.StatusCode
		}()
	}
	close(start)
	wg.Wait()
	close(statuses)
	counts := map[int]int{}
	for status := range statuses {
		counts[status]++
	}
	if counts[200] != 1 || counts[400] != 1 {
		t.Fatalf("statuses %v", counts)
	}
	n, err := e.Store.CountUsers(context.Background())
	if err != nil || n != 2 {
		t.Fatalf("users %d: %v", n, err)
	}
}

func TestRegisterWithoutInvite(t *testing.T) {
	e := testutil.New(t)
	res := adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody("", "first"), 400)
	if decode(t, res)["error"] != "This invite is not valid any more." {
		t.Fatal("wrong error")
	}
}

func TestRegisterTakenName(t *testing.T) {
	e := testutil.New(t)
	code := newInvite(t, e, e.Login(t, "admin", "admin-password"), "{}")
	for i := 0; i < 6; i++ {
		res := adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody(code, "admin"), 409)
		if decode(t, res)["error"] != "That username is taken." {
			t.Fatal("wrong error")
		}
	}
	adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody(code, "available"), 200)
}

func TestRegisterValidationAndXHR(t *testing.T) {
	e := testutil.New(t)
	code := newInvite(t, e, e.Login(t, "admin", "admin-password"), "{}")
	for _, body := range []string{
		`{"username":"a b","password":"register-password","code":"` + code + `"}`,
		`{"username":"valid","password":"short","code":"` + code + `"}`,
		`{`,
	} {
		res := adminRequest(t, e.Client, "POST", e.URL+"/api/register", body, 400)
		if decode(t, res)["error"] == "" {
			t.Fatal("missing validation rule")
		}
	}
	r, _ := http.NewRequest("POST", e.URL+"/api/register", strings.NewReader(registerBody(code, "valid")))
	res, err := e.Client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("without XHR: %d", res.StatusCode)
	}
	adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody(code, "valid"), 200)
}

func TestRegisterThrottle(t *testing.T) {
	e := testutil.New(t)
	code := newInvite(t, e, e.Login(t, "admin", "admin-password"), "{}")
	for i := 0; i < 5; i++ {
		r, _ := http.NewRequest("POST", e.URL+"/api/register", strings.NewReader(registerBody("bad", "valid")))
		r.Header.Set("X-Requested-With", "vectr")
		r.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i))
		res, err := e.Client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 400 {
			t.Fatalf("attempt %d: %d", i, res.StatusCode)
		}
	}
	adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody(code, "valid"), 429)
	// Registration failures do not lock out password sign-in.
	e.Login(t, "admin", "admin-password")
	e.Clock.Advance(time.Minute)
	adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody(code, "valid"), 200)
}

func TestAdminRoutesForbiddenToUsers(t *testing.T) {
	e := testutil.New(t)
	e.NewUser(t, "plain")
	c := e.Login(t, "plain", "plain-password")
	for _, route := range []struct{ method, path string }{
		{"GET", "/invites"}, {"POST", "/invites"}, {"DELETE", "/invites/code"},
		{"GET", "/users"}, {"PATCH", "/users/1"}, {"DELETE", "/users/1"},
		{"GET", "/settings"}, {"PUT", "/settings"},
	} {
		res := adminRequest(t, c, route.method, e.URL+"/api/admin"+route.path, "{}", 403)
		if decode(t, res)["error"] != "Admins only." {
			t.Fatal("wrong error")
		}
		adminRequest(t, e.Client, route.method, e.URL+"/api/admin"+route.path, "{}", 401)
	}
}

func TestAdminListsUsersWithUsage(t *testing.T) {
	e := testutil.New(t)
	token := e.NewUser(t, "plain")
	for _, body := range []string{"abc", "abcde"} {
		if status, _ := e.Upload(t, token, "x.txt", []byte(body), nil); status != 200 {
			t.Fatalf("upload %d", status)
		}
	}
	var users []struct {
		ID             int64
		Username, Role string
		CreatedAt      time.Time
		Files, Bytes   int64
	}
	res := adminRequest(t, e.Login(t, "admin", "admin-password"), "GET", e.URL+"/api/admin/users", "", 200)
	if err := json.NewDecoder(res.Body).Decode(&users); err != nil {
		t.Fatal(err)
	}
	if len(users) != 2 {
		t.Fatalf("users: %+v", users)
	}
	for _, u := range users {
		if u.ID == 0 || u.CreatedAt.IsZero() {
			t.Fatalf("user: %+v", u)
		}
		if u.Username == "plain" && (u.Files != 2 || u.Bytes != 8 || u.Role != "user") {
			t.Fatalf("usage: %+v", u)
		}
		if u.Username == "admin" && (u.Files != 0 || u.Bytes != 0) {
			t.Fatalf("empty usage: %+v", u)
		}
	}
}

func TestAdminDeleteUserRemovesFiles(t *testing.T) {
	e := testutil.New(t)
	token := e.NewUser(t, "plain")
	c := e.Login(t, "plain", "plain-password")
	u, err := e.Store.UserByName(context.Background(), "plain")
	if err != nil {
		t.Fatal(err)
	}
	status, uploaded := e.Upload(t, token, "x.txt", []byte("abc"), nil)
	if status != 200 {
		t.Fatalf("upload %d", status)
	}
	name := uploaded["name"].(string)
	for _, path := range []string{e.Storage.ThumbPath(name), e.Storage.PreviewPath(name)} {
		if err := os.WriteFile(path, []byte("derived"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	adminRequest(t, e.Login(t, "admin", "admin-password"), "DELETE", fmt.Sprintf("%s/api/admin/users/%d", e.URL, u.ID), "", 204)
	adminRequest(t, c, "GET", e.URL+"/api/me", "", 401)
	adminRequest(t, e.Client, "GET", e.URL+"/i/"+name, "", 404)
	for _, path := range []string{e.Storage.FilePath(name), e.Storage.ThumbPath(name), e.Storage.PreviewPath(name)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("still on disk %s: %v", path, err)
		}
	}
}

func TestCannotDeleteSelfOrLastAdmin(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	u, err := e.Store.UserByName(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := fmt.Sprintf("%s/api/admin/users/%d", e.URL, u.ID)
	res := adminRequest(t, a, "DELETE", endpoint, "", 400)
	if decode(t, res)["error"] != "You cannot delete your own account." {
		t.Fatal("wrong self-delete error")
	}
	res = adminRequest(t, a, "PATCH", endpoint, `{"role":"user","password":"replacement-password"}`, 400)
	if decode(t, res)["error"] != "There must be at least one admin." {
		t.Fatal("wrong last-admin error")
	}
	e.Login(t, "admin", "admin-password")
}

func TestAdminPatchUser(t *testing.T) {
	e := testutil.New(t)
	e.NewUser(t, "plain")
	c1 := e.Login(t, "plain", "plain-password")
	c2 := e.Login(t, "plain", "plain-password")
	u, err := e.Store.UserByName(context.Background(), "plain")
	if err != nil {
		t.Fatal(err)
	}
	a := e.Login(t, "admin", "admin-password")
	endpoint := fmt.Sprintf("%s/api/admin/users/%d", e.URL, u.ID)
	for _, body := range []string{`{"role":"owner"}`, `{"role":""}`, `{"password":"short"}`, `{"role":null}`, `{"password":null}`} {
		adminRequest(t, a, "PATCH", endpoint, body, 400)
	}
	adminRequest(t, a, "PATCH", endpoint, `{"role":"admin","password":"replacement-password"}`, 204)
	adminRequest(t, c1, "GET", e.URL+"/api/me", "", 401)
	adminRequest(t, c2, "GET", e.URL+"/api/me", "", 401)
	adminRequest(t, e.Client, "POST", e.URL+"/api/login", `{"username":"plain","password":"plain-password"}`, 401)
	adminRequest(t, e.Login(t, "plain", "replacement-password"), "GET", e.URL+"/api/admin/users", "", 200)
	adminRequest(t, a, "PATCH", endpoint, `{"role":"user"}`, 204)
	adminRequest(t, a, "DELETE", endpoint, "", 204)
}

func TestConcurrentAdminDemotions(t *testing.T) {
	e := testutil.New(t)
	e.NewUser(t, "other")
	if _, err := e.Store.Pool.Exec(context.Background(), "UPDATE users SET role='admin' WHERE username='other'"); err != nil {
		t.Fatal(err)
	}
	a := e.Login(t, "admin", "admin-password")
	b := e.Login(t, "other", "other-password")
	start := make(chan struct{})
	statuses := make(chan int, 2)
	var wg sync.WaitGroup
	for name, c := range map[string]*http.Client{"admin": a, "other": b} {
		u, err := e.Store.UserByName(context.Background(), name)
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			r, _ := http.NewRequest("PATCH", fmt.Sprintf("%s/api/admin/users/%d", e.URL, u.ID), strings.NewReader(`{"role":"user"}`))
			r.Header.Set("X-Requested-With", "vectr")
			res, err := c.Do(r)
			if err != nil {
				t.Error(err)
				return
			}
			res.Body.Close()
			statuses <- res.StatusCode
		}()
	}
	close(start)
	wg.Wait()
	close(statuses)
	counts := map[int]int{}
	for status := range statuses {
		counts[status]++
	}
	if counts[204] != 1 || counts[400] != 1 {
		t.Fatalf("statuses: %v", counts)
	}
	var count int
	if err := e.Store.Pool.QueryRow(context.Background(), "SELECT count(*) FROM users WHERE role='admin'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("admins %d: %v", count, err)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	addDomain(t, e, a, "https://x.example")
	adminRequest(t, a, "POST", e.URL+"/api/admin/domains/primary", `{"origin":"https://x.example"}`, 204)
	adminRequest(t, a, "PUT", e.URL+"/api/admin/settings", `{"maxUploadBytes":8}`, 204)
	res := adminRequest(t, a, "GET", e.URL+"/api/admin/settings", "", 200)
	m := decode(t, res)
	if _, exists := m["linkBaseUrl"]; exists {
		t.Fatal("legacy domain setting still returned")
	}
	if m["maxUploadBytes"] != float64(8) || m["route"] != "/i" {
		t.Fatalf("settings: %v", m)
	}
	status, reply := e.Upload(t, e.AdminToken, "x.txt", []byte("abc"), nil)
	if status != 200 || !strings.HasPrefix(reply["url"].(string), "https://x.example/i/") {
		t.Fatalf("upload: %d %v", status, reply)
	}
	if status, _ := e.Upload(t, e.AdminToken, "x.txt", []byte("123456789"), nil); status != 413 {
		t.Fatalf("limit: %d", status)
	}
}

func TestSettingsValidation(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	for _, body := range []string{
		`{"maxUploadBytes":0}`,
		`{"maxUploadBytes":-1}`,
	} {
		adminRequest(t, a, "PUT", e.URL+"/api/admin/settings", body, 400)
	}
	res := adminRequest(t, a, "GET", e.URL+"/api/admin/settings", "", 200)
	if m := decode(t, res); m["maxUploadBytes"] != float64(10737418240) {
		t.Fatalf("invalid update changed settings: %v", m)
	}
}

func TestInviteRequestOrigin(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	u, err := e.Store.UserByName(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	// Without any domain configured the request's origin is the fallback.
	if _, err := e.Store.Pool.Exec(context.Background(), "DELETE FROM domains"); err != nil {
		t.Fatal(err)
	}
	// Exercise the handler over HTTP to distinguish TLS from trusted forwarding.
	for _, trusted := range []bool{false, true} {
		cfg := httpapi.Deps{Store: e.Store, Storage: e.Storage, Now: e.Clock.Now}
		if trusted {
			_, network, _ := net.ParseCIDR("192.0.2.0/24")
			cfg.Config.TrustedProxies = []*net.IPNet{network}
		}
		h := httpapi.New(cfg)
		token, err := e.Store.CreateSession(context.Background(), u.ID, e.Clock.Now(), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "http://origin.example/api/admin/invites", strings.NewReader("{}"))
		r.RemoteAddr = "192.0.2.1:1234"
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Requested-With", "vectr")
		r.AddCookie(&http.Cookie{Name: "vectr_session", Value: token})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		res := w.Result()
		m := decode(t, res)
		res.Body.Close()
		scheme := "http"
		if trusted {
			scheme = "https"
		}
		if w.Code != 201 || m["url"] != scheme+"://origin.example/register?invite="+m["code"].(string) {
			t.Fatalf("trusted=%v: %d %v", trusted, w.Code, m)
		}
	}
	for _, body := range []string{`{"expiresInHours":0}`, `{"expiresInHours":-1}`, `{"expiresInHours":9223372036854775807}`} {
		adminRequest(t, a, "POST", e.URL+"/api/admin/invites", body, 400)
	}
}

func TestUsedInviteStaysUsedAfterAccountDeletion(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	code := newInvite(t, e, a, "{}")
	res := adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody(code, "first"), 200)
	id := decode(t, res)["id"].(float64)
	adminRequest(t, a, "DELETE", fmt.Sprintf("%s/api/admin/users/%.0f", e.URL, id), "", 204)
	adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody(code, "second"), 400)
}

func TestLastAdminDeletionStoreGuard(t *testing.T) {
	e := testutil.New(t)
	u, err := e.Store.UserByName(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.DeleteUser(context.Background(), u.ID); !errors.Is(err, store.ErrLastAdmin) {
		t.Fatalf("last admin delete: %v", err)
	}
	if _, err := e.Store.UserByID(context.Background(), u.ID); err != nil {
		t.Fatalf("admin removed: %v", err)
	}
}

func TestAdminPasswordResetRollsBackRoleAndPassword(t *testing.T) {
	e := testutil.New(t, func(d *httpapi.Deps) { d.Logger = log.New(io.Discard, "", 0) })
	e.NewUser(t, "plain")
	c := e.Login(t, "plain", "plain-password")
	a := e.Login(t, "admin", "admin-password")
	u, err := e.Store.UserByName(context.Background(), "plain")
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.Store.Pool.Exec(context.Background(), `
		CREATE FUNCTION refuse_reset() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'injected'; END $$ LANGUAGE plpgsql;
		CREATE TRIGGER no_reset BEFORE DELETE ON sessions FOR EACH ROW EXECUTE FUNCTION refuse_reset();`)
	if err != nil {
		t.Fatal(err)
	}
	adminRequest(t, a, "PATCH", fmt.Sprintf("%s/api/admin/users/%d", e.URL, u.ID), `{"role":"admin","password":"replacement-password"}`, 500)
	res := adminRequest(t, c, "GET", e.URL+"/api/me", "", 200)
	if decode(t, res)["role"] != "user" {
		t.Fatal("role was not rolled back")
	}
	e.Login(t, "plain", "plain-password")
}

func TestAdminSettingsUpdateRollsBack(t *testing.T) {
	e := testutil.New(t, func(d *httpapi.Deps) { d.Logger = log.New(io.Discard, "", 0) })
	a := e.Login(t, "admin", "admin-password")
	_, err := e.Store.Pool.Exec(context.Background(), `
		CREATE FUNCTION refuse_setting() RETURNS trigger AS $$ BEGIN
		IF NEW.key = 'max_upload_bytes' THEN RAISE EXCEPTION 'injected'; END IF;
		RETURN NEW; END $$ LANGUAGE plpgsql;
		CREATE TRIGGER no_setting BEFORE UPDATE ON settings FOR EACH ROW EXECUTE FUNCTION refuse_setting();`)
	if err != nil {
		t.Fatal(err)
	}
	adminRequest(t, a, "PUT", e.URL+"/api/admin/settings", `{"maxUploadBytes":8}`, 500)
	res := adminRequest(t, a, "GET", e.URL+"/api/admin/settings", "", 200)
	if m := decode(t, res); m["maxUploadBytes"] != float64(10737418240) {
		t.Fatalf("partial update: %v", m)
	}
	if _, err := e.Store.Setting(context.Background(), "server_settings"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("server settings escaped rollback: %v", err)
	}
}

func TestRegistrationFailureDoesNotConsumeInvite(t *testing.T) {
	e := testutil.New(t, func(d *httpapi.Deps) { d.Logger = log.New(io.Discard, "", 0) })
	a := e.Login(t, "admin", "admin-password")
	code := newInvite(t, e, a, "{}")
	_, err := e.Store.Pool.Exec(context.Background(), `
		CREATE FUNCTION refuse_claim() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'injected'; END $$ LANGUAGE plpgsql;
		CREATE TRIGGER no_claim BEFORE UPDATE ON invites FOR EACH ROW EXECUTE FUNCTION refuse_claim();`)
	if err != nil {
		t.Fatal(err)
	}
	adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody(code, "first"), 500)
	if _, err := e.Store.UserByName(context.Background(), "first"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("user survived rollback: %v", err)
	}
	if _, err := e.Store.Pool.Exec(context.Background(), "DROP TRIGGER no_claim ON invites"); err != nil {
		t.Fatal(err)
	}
	adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody(code, "first"), 200)
}

func TestRegisterTakenNamePreservesThrottleFailures(t *testing.T) {
	e := testutil.New(t)
	code := newInvite(t, e, e.Login(t, "admin", "admin-password"), "{}")
	for i := 0; i < 4; i++ {
		adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody("invalid", "first"), 400)
	}
	adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody(code, "admin"), 409)
	adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody("invalid", "first"), 400)
	adminRequest(t, e.Client, "POST", e.URL+"/api/register", registerBody(code, "first"), 429)
}

func TestAdminUserInvalidOrMissingID(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	for _, method := range []string{"PATCH", "DELETE"} {
		for _, id := range []string{"0", "-1", "junk", "9223372036854775808"} {
			adminRequest(t, a, method, e.URL+"/api/admin/users/"+id, "{}", 400)
		}
		adminRequest(t, a, method, e.URL+"/api/admin/users/9223372036854775807", "{}", 404)
	}
}

func TestConcurrentAdminDeletionAndDemotion(t *testing.T) {
	for _, operations := range [][2]string{{"delete", "delete"}, {"delete", "demote"}} {
		t.Run(operations[0]+"_"+operations[1], func(t *testing.T) {
			e := testutil.New(t)
			e.NewUser(t, "other")
			ctx := context.Background()
			if _, err := e.Store.Pool.Exec(ctx, "UPDATE users SET role='admin' WHERE username='other'"); err != nil {
				t.Fatal(err)
			}
			start := make(chan struct{})
			results := make(chan error, 2)
			for i, name := range []string{"admin", "other"} {
				u, err := e.Store.UserByName(ctx, name)
				if err != nil {
					t.Fatal(err)
				}
				go func() {
					<-start
					if operations[i] == "delete" {
						_, err := e.Store.DeleteUser(ctx, u.ID)
						results <- err
					} else {
						role := "user"
						results <- e.Store.UpdateUser(ctx, u.ID, &role, nil)
					}
				}()
			}
			close(start)
			succeeded, refused := 0, 0
			for i := 0; i < 2; i++ {
				err := <-results
				switch {
				case err == nil:
					succeeded++
				case errors.Is(err, store.ErrLastAdmin):
					refused++
				default:
					t.Errorf("mutation: %v", err)
				}
			}
			if succeeded != 1 || refused != 1 {
				t.Fatalf("successes %d, last-admin refusals %d", succeeded, refused)
			}
		})
	}
}

func TestAdminDeleteUserLogsDiskFailureAndContinues(t *testing.T) {
	var logs strings.Builder
	e := testutil.New(t, func(d *httpapi.Deps) { d.Logger = log.New(&logs, "", 0) })
	token := e.NewUser(t, "plain")
	u, err := e.Store.UserByName(context.Background(), "plain")
	if err != nil {
		t.Fatal(err)
	}
	status, uploaded := e.Upload(t, token, "x.txt", []byte("abc"), nil)
	if status != 200 {
		t.Fatalf("upload %d", status)
	}
	name := uploaded["name"].(string)
	// A nonempty directory deterministically refuses os.Remove, including as root.
	if err := os.Mkdir(e.Storage.ThumbPath(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.Storage.ThumbPath(name), "child"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.Storage.PreviewPath(name), []byte("derived"), 0600); err != nil {
		t.Fatal(err)
	}
	adminRequest(t, e.Login(t, "admin", "admin-password"), "DELETE", fmt.Sprintf("%s/api/admin/users/%d", e.URL, u.ID), "", 204)
	if !strings.Contains(logs.String(), "admin delete user") || !strings.Contains(logs.String(), name) {
		t.Fatalf("missing cleanup failure: %s", logs.String())
	}
	for _, path := range []string{e.Storage.FilePath(name), e.Storage.PreviewPath(name)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("cleanup stopped at failure %s: %v", path, err)
		}
	}
	adminRequest(t, e.Client, "GET", e.URL+"/i/"+name, "", 404)
}

// An admin password reset (a lost or stolen account) also revokes the user's upload tokens;
// a role change alone does not.
func TestAdminPasswordResetRevokesUploadTokens(t *testing.T) {
	e := testutil.New(t)
	token := e.NewUser(t, "plain")
	u, err := e.Store.UserByName(context.Background(), "plain")
	if err != nil {
		t.Fatal(err)
	}
	a := e.Login(t, "admin", "admin-password")
	endpoint := fmt.Sprintf("%s/api/admin/users/%d", e.URL, u.ID)
	adminRequest(t, a, "PATCH", endpoint, `{"role":"user"}`, 204)
	if status, _ := e.Upload(t, token, "a.txt", []byte("a"), nil); status != 200 {
		t.Fatalf("after role change: upload status %d", status)
	}
	adminRequest(t, a, "PATCH", endpoint, `{"password":"replacement-password"}`, 204)
	if status, _ := e.Upload(t, token, "b.txt", []byte("b"), nil); status != 401 {
		t.Fatalf("after password reset: upload status %d, want 401", status)
	}
}

// The invite link uses the configured primary domain, not the request's Host header.
func TestInviteURLUsesPrimaryDomain(t *testing.T) {
	e := testutil.New(t)
	ctx := context.Background()
	if err := e.Store.AddDomain(ctx, "https://files.example"); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.SetPrimary(ctx, "https://files.example"); err != nil {
		t.Fatal(err)
	}
	a := e.Login(t, "admin", "admin-password")
	req, _ := http.NewRequest("POST", e.URL+"/api/admin/invites", strings.NewReader("{}"))
	req.Header.Set("X-Requested-With", "vectr")
	for _, ck := range a.Jar.Cookies(req.URL) {
		req.AddCookie(ck)
	}
	req.Host = "evil.example"
	res, err := e.Client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	m := decode(t, res)
	if res.StatusCode != 201 || m["url"] != "https://files.example/register?invite="+m["code"].(string) {
		t.Fatalf("status %d invite %v", res.StatusCode, m)
	}
}
