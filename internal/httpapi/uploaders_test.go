package httpapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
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

// Until Task 15, the panel's "new token" button rotates the Default uploader (ruling P2).
func TestRegenerateTokenRecreatesDefault(t *testing.T) {
	env := testutil.New(t)
	c := env.Login(t, "admin", "admin-password")
	def := listUploaders(t, env, c)[0]
	adminRequest(t, c, "DELETE", fmt.Sprintf("%s/api/me/uploaders/%d", env.URL, def.ID), "", 204)
	res := adminRequest(t, c, "POST", env.URL+"/api/me/token", "", 200)
	token, _ := decode(t, res)["token"].(string)
	if status, reply := env.Upload(t, token, "shot.png", pngBytes, nil); status != 200 {
		t.Fatalf("upload: %d %v", status, reply)
	}
	if ups := listUploaders(t, env, c); len(ups) != 1 || ups[0].Name != "Default" {
		t.Fatalf("uploaders %+v", ups)
	}
}

// A rotation racing another one that is creating the Default (simulated by a transaction
// that, like SetUploadToken, locks the user and inserts a Default) must not add a second one.
func TestSetUploadTokenConcurrentCreatesOneDefault(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	env.NewUser(t, "bob")
	bob, _ := env.Store.UserByName(ctx, "bob")
	ups, _ := env.Store.ListUploaders(ctx, bob.ID)
	if err := env.Store.DeleteUploader(ctx, bob.ID, ups[0].ID); err != nil {
		t.Fatal(err)
	}
	other := strings.Repeat("cd", 32)
	sum := sha256.Sum256([]byte(other))
	tx, err := env.Store.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", bob.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO uploaders (user_id, name, token_hash) VALUES ($1, 'Default', $2)", bob.ID, sum[:]); err != nil {
		t.Fatal(err)
	}
	type result struct {
		token string
		err   error
	}
	done := make(chan result, 1)
	go func() {
		token, err := env.Store.SetUploadToken(ctx, bob.ID)
		done <- result{token, err}
	}()
	// Commit only once the rotation is seen waiting on our lock in this database. A rotation
	// that finishes first never waited, so it raced us.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		select {
		case r := <-done:
			t.Fatalf("rotation finished without waiting for the user lock (err %v)", r.err)
		default:
		}
		var waiting int
		if err := env.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("rotation never waited for the user lock")
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	token := got.token
	ups, _ = env.Store.ListUploaders(ctx, bob.ID)
	if len(ups) != 1 || ups[0].Name != "Default" {
		t.Fatalf("uploaders %+v", ups)
	}
	if _, _, err := env.Store.UploaderByToken(ctx, other, env.Clock.Now()); err == nil {
		t.Fatal("the earlier rotation's token still works")
	}
	if _, _, err := env.Store.UploaderByToken(ctx, token, env.Clock.Now()); err != nil {
		t.Fatalf("latest token: %v", err)
	}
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
