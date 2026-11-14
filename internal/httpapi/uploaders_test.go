package httpapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/config"
	"github.com/tagged/vectr/internal/db"
	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
)

type uploaderReply struct {
	ID         int64          `json:"id"`
	Name       string         `json:"name"`
	Settings   map[string]any `json:"settings"`
	CreatedAt  time.Time      `json:"createdAt"`
	LastUsedAt *time.Time     `json:"lastUsedAt"`
}

func createUploader(t *testing.T, e *testutil.Env, c *http.Client, body string) (uploaderReply, string) {
	t.Helper()
	res := adminRequest(t, c, "POST", e.URL+"/api/me/uploaders", body, 201)
	var out struct {
		Uploader uploaderReply `json:"uploader"`
		Token    string        `json:"token"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Token) != 64 {
		t.Fatalf("token %q", out.Token)
	}
	return out.Uploader, out.Token
}

func listUploaders(t *testing.T, e *testutil.Env, c *http.Client) []uploaderReply {
	t.Helper()
	res := adminRequest(t, c, "GET", e.URL+"/api/me/uploaders", "", 200)
	var out []uploaderReply
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// An install from before uploaders (migrations up to 0003) keeps its ShareX token working.
func TestUpgradeTokenBecomesDefaultUploader(t *testing.T) {
	ctx := context.Background()
	pool, err := db.Open(ctx, testutil.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	// Marking 0004 as applied makes Migrate stop after 0003, like the previous release.
	if _, err := pool.Exec(ctx, `CREATE TABLE schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now());
		INSERT INTO schema_migrations (name) VALUES ('0004_uploaders.sql')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	if err := st.SeedSettings(ctx); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("ab", 32)
	sum := sha256.Sum256([]byte(token))
	if _, err := pool.Exec(ctx, "INSERT INTO users (username, password_hash, role, token_hash) VALUES ('owner', 'x', 'admin', $1)", sum[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM schema_migrations WHERE name = '0004_uploaders.sql'"); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}

	files, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(httpapi.New(httpapi.Deps{Store: st, Storage: files,
		Config: config.Config{DataDir: files.Dir, ChunkBytes: 16777216}}))
	t.Cleanup(srv.Close)
	env := &testutil.Env{URL: srv.URL, Client: srv.Client()}
	if status, reply := env.Upload(t, token, "shot.png", pngBytes, nil); status != 200 {
		t.Fatalf("old token after upgrade: %d %v", status, reply)
	}
	owner, err := st.UserByName(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	ups, err := st.ListUploaders(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ups) != 1 || ups[0].Name != "Default" || ups[0].Settings != (store.UploaderSettings{}) {
		t.Fatalf("uploaders %+v", ups)
	}
}

func TestUploaderTokensIndependent(t *testing.T) {
	env := testutil.New(t)
	c := env.Login(t, "admin", "admin-password")
	a, tokenA := createUploader(t, env, c, `{"name":"Laptop","settings":{}}`)
	_, tokenB := createUploader(t, env, c, `{"name":"Phone","settings":{"nameFormat":"date"}}`)
	for _, tok := range []string{tokenA, tokenB, env.AdminToken} {
		if status, reply := env.Upload(t, tok, "shot.png", pngBytes, nil); status != 200 {
			t.Fatalf("upload: %d %v", status, reply)
		}
	}
	adminRequest(t, c, "PATCH", fmt.Sprintf("%s/api/me/uploaders/%d", env.URL, a.ID), `{"name":"Old laptop"}`, 200)
	if status, _ := env.Upload(t, tokenA, "shot.png", pngBytes, nil); status != 200 {
		t.Fatal("rename changed the token")
	}
	adminRequest(t, c, "DELETE", fmt.Sprintf("%s/api/me/uploaders/%d", env.URL, a.ID), "", 204)
	status, reply := env.Upload(t, tokenA, "shot.png", pngBytes, nil)
	wantRefusal(t, status, reply, 401, "Upload token is missing or wrong.")
	for _, tok := range []string{tokenB, env.AdminToken} {
		if status, reply := env.Upload(t, tok, "shot.png", pngBytes, nil); status != 200 {
			t.Fatalf("other token after delete: %d %v", status, reply)
		}
	}
	names := []string{}
	for _, u := range listUploaders(t, env, c) {
		names = append(names, u.Name)
	}
	if strings.Join(names, ",") != "Default,Phone" {
		t.Fatalf("uploaders %v", names)
	}
}

func TestUploaderLastUsed(t *testing.T) {
	env := testutil.New(t)
	c := env.Login(t, "admin", "admin-password")
	_, token := createUploader(t, env, c, `{"name":"Laptop","settings":{}}`)
	if u := listUploaders(t, env, c)[1]; u.LastUsedAt != nil {
		t.Fatalf("new uploader used at %v", u.LastUsedAt)
	}
	env.Clock.Advance(time.Hour)
	used := env.Clock.Now()
	if status, reply := env.Upload(t, token, "shot.png", pngBytes, nil); status != 200 {
		t.Fatalf("upload: %d %v", status, reply)
	}
	env.Clock.Advance(time.Hour)
	ups := listUploaders(t, env, c)
	if ups[1].LastUsedAt == nil || !ups[1].LastUsedAt.Equal(used) {
		t.Fatalf("last used %v, want %v", ups[1].LastUsedAt, used)
	}
	if ups[0].LastUsedAt != nil {
		t.Fatalf("Default marked used at %v", ups[0].LastUsedAt)
	}
}

func TestUploaderOtherUser404(t *testing.T) {
	env := testutil.New(t)
	env.NewUser(t, "bob")
	bob := env.Login(t, "bob", "bob-password")
	up, token := createUploader(t, env, bob, `{"name":"Bob's","settings":{}}`)
	admin := env.Login(t, "admin", "admin-password")
	url := fmt.Sprintf("%s/api/me/uploaders/%d", env.URL, up.ID)
	adminRequest(t, admin, "PATCH", url, `{"name":"Mine now"}`, 404)
	adminRequest(t, admin, "DELETE", url, "", 404)
	for _, u := range listUploaders(t, env, admin) {
		if u.ID == up.ID {
			t.Fatal("admin lists bob's uploader")
		}
	}
	if status, _ := env.Upload(t, token, "shot.png", pngBytes, nil); status != 200 {
		t.Fatal("bob's token broke")
	}
	if got := listUploaders(t, env, bob); len(got) != 2 || got[1].Name != "Bob's" {
		t.Fatalf("bob's uploaders %+v", got)
	}
	// Deleting the user takes their uploaders with them.
	u, _ := env.Store.UserByName(context.Background(), "bob")
	adminRequest(t, admin, "DELETE", fmt.Sprintf("%s/api/admin/users/%d", env.URL, u.ID), "", 204)
	status, reply := env.Upload(t, token, "shot.png", pngBytes, nil)
	wantRefusal(t, status, reply, 401, "Upload token is missing or wrong.")
}

func TestUploaderPasswordStoredHashed(t *testing.T) {
	env := testutil.New(t)
	c := env.Login(t, "admin", "admin-password")
	up, _ := createUploader(t, env, c, `{"name":"Locked","settings":{"password":"hunter22"}}`)
	if up.Settings["hasPassword"] != true || up.Settings["password"] != nil || up.Settings["passwordHash"] != nil {
		t.Fatalf("reply settings %v", up.Settings)
	}
	stored := func() string {
		var raw string
		if err := env.Store.Pool.QueryRow(context.Background(), "SELECT settings::text FROM uploaders WHERE id = $1", up.ID).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	ctx := context.Background()
	admin, _ := env.Store.UserByName(ctx, "admin")
	hashOf := func() string {
		ups, err := env.Store.ListUploaders(ctx, admin.ID)
		if err != nil {
			t.Fatal(err)
		}
		return ups[1].Settings.PasswordHash
	}
	if strings.Contains(stored(), "hunter22") || !httpapi.CheckPassword("hunter22", hashOf()) {
		t.Fatalf("stored %s", stored())
	}
	url := fmt.Sprintf("%s/api/me/uploaders/%d", env.URL, up.ID)
	// Editing other settings keeps the password; an empty one removes it.
	adminRequest(t, c, "PATCH", url, `{"settings":{"convert":"webp"}}`, 200)
	if !httpapi.CheckPassword("hunter22", hashOf()) {
		t.Fatal("password lost on edit")
	}
	adminRequest(t, c, "PATCH", url, `{"settings":{"password":""}}`, 200)
	if hashOf() != "" {
		t.Fatal("password not removed")
	}
}

func TestUploaderSettingsValidated(t *testing.T) {
	env := testutil.New(t)
	c := env.Login(t, "admin", "admin-password")
	for _, body := range []string{
		`{"name":"","settings":{}}`,
		`{"name":"x","settings":{"nameFormat":"uuid"}}`,
		`{"name":"x","settings":{"convert":"gif"}}`,
		`{"name":"x","settings":{"domain":"https://not-listed.example"}}`,
		`{"name":"x","settings":{"expires":"soon"}}`,
		`{"name":"x","settings":{"maxViews":0}}`,
	} {
		adminRequest(t, c, "POST", env.URL+"/api/me/uploaders", body, 400)
	}
	up, _ := createUploader(t, env, c, `{"name":"Full","settings":{"nameFormat":"gfycat","convert":"jpg",
		"domain":"https://I.tagged.icu/","expires":"7d","keepName":true,"maxViews":3}}`)
	want := map[string]any{"nameFormat": "gfycat", "convert": "jpg", "domain": "https://i.tagged.icu",
		"expires": "7d", "keepName": true, "maxViews": float64(3), "hasPassword": false}
	if fmt.Sprint(up.Settings) != fmt.Sprint(want) {
		t.Fatalf("settings %v", up.Settings)
	}
	adminRequest(t, c, "PATCH", fmt.Sprintf("%s/api/me/uploaders/%d", env.URL, up.ID), `{"settings":{"convert":"bmp"}}`, 400)
	createUploader(t, env, c, `{"name":"Never","settings":{"expires":"never"}}`)
}

// A slower request finishing last must not move last_used_at backwards.
func TestUploaderLastUsedNeverMovesBack(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	later := env.Clock.Now().Add(time.Hour)
	for _, at := range []time.Time{later, later.Add(-time.Minute)} {
		if _, _, err := env.Store.UploaderByToken(ctx, env.AdminToken, at); err != nil {
			t.Fatal(err)
		}
	}
	if got := adminDefault(t, env).LastUsedAt; got == nil || !got.Equal(later) {
		t.Fatalf("last used %v, want %v", got, later)
	}
}

func adminDefault(t *testing.T, env *testutil.Env) store.Uploader {
	t.Helper()
	admin, _ := env.Store.UserByName(context.Background(), "admin")
	ups, err := env.Store.ListUploaders(context.Background(), admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	return ups[0]
}

func TestUploaderLastUsedBySplitUpload(t *testing.T) {
	env := splitEnv(t)
	step := func(what string, do func()) {
		t.Helper()
		env.Clock.Advance(time.Minute)
		want := env.Clock.Now()
		do()
		if got := adminDefault(t, env).LastUsedAt; got == nil || !got.Equal(want) {
			t.Fatalf("%s: last used %v, want %v", what, got, want)
		}
	}
	var id string
	step("create", func() { id = startSplit(t, env, env.AdminToken, "big.txt", 4, nil) })
	step("piece", func() { mustPut(t, env, id, 0, "abcd") })
	step("complete", func() {
		if status, reply := complete(t, env, id); status != 200 {
			t.Fatalf("complete: %d %v", status, reply)
		}
	})
}

// getUploader calls GET /api/uploader, with auth set on the request by the caller.
func getUploader(t *testing.T, e *testutil.Env, c *http.Client, auth func(*http.Request)) (*http.Response, string) {
	t.Helper()
	r, err := http.NewRequest("GET", e.URL+"/api/uploader", nil)
	if err != nil {
		t.Fatal(err)
	}
	auth(r)
	res, err := c.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func TestUploaderInfo(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	addDomain(t, e, a, "https://share.tagged.icu")
	setDefaultExpiration(t, e, a, "30d")
	setUploadDefaults(t, e, a, `{"app":{"nameFormat":"date","convert":"webp","keepName":true},"manual":{"nameFormat":"gfycat"}}`)
	_, phone := createUploader(t, e, a, `{"name":"Phone","settings":{"nameFormat":"gfycat","domain":"https://share.tagged.icu",
		"expires":"never","maxViews":3,"password":"hunter22"}}`)
	token := func(tok string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set("Authorization", tok) }
	}
	domains := `"domains":["https://i.tagged.icu","https://share.tagged.icu"]`
	for _, c := range []struct{ token, want string }{
		// Uploader settings first, then the App defaults, then the server.
		{phone, `{"name":"Phone",` + domains + `,"domain":"https://share.tagged.icu","settings":{"expires":"never","maxViews":3,` +
			`"nameFormat":"gfycat","convert":"webp","keepName":true,"passwordProtected":true}}`},
		{e.AdminToken, `{"name":"Default",` + domains + `,"domain":"https://i.tagged.icu","settings":{"expires":"30d","maxViews":null,` +
			`"nameFormat":"date","convert":"webp","keepName":true,"passwordProtected":false}}`},
	} {
		res, body := getUploader(t, e, e.Client, token(c.token))
		if res.StatusCode != 200 || strings.TrimSpace(body) != c.want {
			t.Fatalf("got %d %s\nwant %s", res.StatusCode, body, c.want)
		}
		if res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("Cache-Control %q", res.Header.Get("Cache-Control"))
		}
		if strings.Contains(body, "argon2") || strings.Contains(body, "asswordHash") {
			t.Fatalf("password hash leaked: %s", body)
		}
	}
	// X-Vectr-* headers, valid or not, never change the answer: it is what a header-free upload gets.
	_, plain := getUploader(t, e, e.Client, token(phone))
	for _, h := range [][2]string{{"X-Vectr-Expires", "1h"}, {"X-Vectr-Max-Views", "9"}, {"X-Vectr-Name-Format", "date"},
		{"X-Vectr-Convert", "jpg"}, {"X-Vectr-Keep-Name", "off"}, {"X-Vectr-Domain", "https://i.tagged.icu"},
		{"X-Vectr-Password", "other"}, {"X-Vectr-Expires", "bogus"}, {"X-Vectr-Domain", ""}} {
		res, body := getUploader(t, e, e.Client, func(r *http.Request) { r.Header.Set("Authorization", phone); r.Header.Set(h[0], h[1]) })
		if res.StatusCode != 200 || body != plain {
			t.Fatalf("%s: %s: got %d %s, want %s", h[0], h[1], res.StatusCode, body, plain)
		}
	}
	// No uploader layer and no App defaults: the server's values.
	setUploadDefaults(t, e, a, `{"app":{},"manual":{}}`)
	setDefaultExpiration(t, e, a, "")
	_, body := getUploader(t, e, e.Client, token(e.AdminToken))
	if !strings.Contains(body, `"settings":{"expires":"never","maxViews":null,"nameFormat":"random","convert":"png","keepName":false,"passwordProtected":false}`) {
		t.Fatalf("server defaults: %s", body)
	}
}

func TestUploaderInfoTokenOnly(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	for name, auth := range map[string]func(*http.Request){
		"missing": func(*http.Request) {},
		"bad":     func(r *http.Request) { r.Header.Set("Authorization", strings.Repeat("0", 64)) },
		"empty":   func(r *http.Request) { r.Header.Set("Authorization", "") },
		"bearer":  func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+e.AdminToken) },
	} {
		res, body := getUploader(t, e, e.Client, auth)
		if res.StatusCode != 401 || strings.TrimSpace(body) != `{"error":"Upload token is missing or wrong."}` {
			t.Fatalf("%s: %d %s", name, res.StatusCode, body)
		}
	}
	// A signed-in session without a token is not enough.
	res, body := getUploader(t, e, a, func(*http.Request) {})
	if res.StatusCode != 401 || strings.TrimSpace(body) != `{"error":"Upload token is missing or wrong."}` {
		t.Fatalf("session: %d %s", res.StatusCode, body)
	}
}
