package httpapi_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
)

var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")

// nameOf returns the stored name from an upload reply.
func nameOf(t *testing.T, reply map[string]any) string {
	t.Helper()
	name, _ := reply["name"].(string)
	if name == "" {
		t.Fatalf("reply %v has no name", reply)
	}
	return name
}

func fileRow(t *testing.T, env *testutil.Env, name string) store.File {
	t.Helper()
	f, err := env.Store.FileByName(context.Background(), name)
	if err != nil {
		t.Fatalf("FileByName(%q): %v", name, err)
	}
	return f
}

func countFiles(t *testing.T, env *testutil.Env) int {
	t.Helper()
	var n int
	if err := env.Store.Pool.QueryRow(context.Background(), "SELECT count(*) FROM files").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// assertTmpEmpty: nothing left in TmpDir except the uploads/ folder for split uploads.
func assertTmpEmpty(t *testing.T, env *testutil.Env) {
	t.Helper()
	entries, err := os.ReadDir(env.Storage.TmpDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "uploads" {
			t.Errorf("TmpDir still holds %s", e.Name())
		}
	}
}

func wantRefusal(t *testing.T, status int, reply map[string]any, wantStatus int, wantErr string) {
	t.Helper()
	if status != wantStatus || reply["error"] != wantErr {
		t.Fatalf("got %d %v, want %d %q", status, reply, wantStatus, wantErr)
	}
}

func TestUploadReturnsLink(t *testing.T) {
	// This test checks the initial row; thumbnail completion is covered separately.
	env := testutil.New(t, func(d *httpapi.Deps) { d.Thumbs = nil })
	status, reply := env.Upload(t, env.AdminToken, "shot.png", pngBytes, nil)
	if status != 200 {
		t.Fatalf("status %d %v", status, reply)
	}
	url, _ := reply["url"].(string)
	if !regexp.MustCompile(`^https://i\.tagged\.icu/i/[A-Za-z0-9]{8}\.png$`).MatchString(url) {
		t.Fatalf("url %q", url)
	}
	name := nameOf(t, reply)
	if !strings.HasSuffix(url, "/i/"+name) {
		t.Fatalf("url %q does not end in name %q", url, name)
	}
	got, err := os.ReadFile(env.Storage.FilePath(name))
	if err != nil || !bytes.Equal(got, pngBytes) {
		t.Fatalf("file on disk = %q, %v", got, err)
	}
	f := fileRow(t, env, name)
	if f.Kind != "image" || f.OriginalName != "shot.png" || f.Mime != "image/png" || f.Size != int64(len(pngBytes)) ||
		f.ThumbState != "pending" || !f.CreatedAt.Equal(env.Clock.Now()) {
		t.Fatalf("row %+v", f)
	}
	assertTmpEmpty(t, env)
}

func TestUploadBadToken(t *testing.T) {
	env := testutil.New(t)
	status, reply := env.Upload(t, "wrong", "shot.png", pngBytes, nil)
	wantRefusal(t, status, reply, 401, "Upload token is missing or wrong.")
	status, reply = env.Upload(t, "", "shot.png", pngBytes, nil)
	wantRefusal(t, status, reply, 401, "Upload token is missing or wrong.")
	if countFiles(t, env) != 0 {
		t.Fatal("a row was written")
	}
}

func TestUploadNoFile(t *testing.T) {
	env := testutil.New(t)
	// multipart body without a "file" field
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("other", "x")
	mw.Close()
	req, _ := http.NewRequest(http.MethodPost, env.URL+"/api/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", env.AdminToken)
	res, err := env.Client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	wantRefusal(t, res.StatusCode, decode(t, res), 400, "No file was sent.")

	// not multipart at all
	req, _ = http.NewRequest(http.MethodPost, env.URL+"/api/upload", strings.NewReader("hello"))
	req.Header.Set("Authorization", env.AdminToken)
	res2, err := env.Client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res2.Body.Close()
	wantRefusal(t, res2.StatusCode, decode(t, res2), 400, "No file was sent.")
}

func sessionUpload(t *testing.T, env *testutil.Env, c *http.Client, headers map[string]string) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	w, _ := mw.CreateFormFile("file", "shot.png")
	w.Write(pngBytes)
	mw.Close()
	req, _ := http.NewRequest(http.MethodPost, env.URL+"/api/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	return res.StatusCode, decode(t, res)
}

func TestUploadWithSession(t *testing.T) {
	env := testutil.New(t)
	c := env.Login(t, "admin", "admin-password")
	status, reply := sessionUpload(t, env, c, nil)
	if status != 200 {
		t.Fatalf("status %d %v", status, reply)
	}
	if f := fileRow(t, env, nameOf(t, reply)); f.OriginalName != "shot.png" {
		t.Fatalf("row %+v", f)
	}
	// A present Authorization header is the only credential considered.
	status, reply = sessionUpload(t, env, c, map[string]string{"Authorization": "wrong"})
	wantRefusal(t, status, reply, 401, "Upload token is missing or wrong.")
}

func TestUploadBadSessionGetsUploadRefusal(t *testing.T) {
	env := testutil.New(t)
	refused := func(name string, c *http.Client) {
		t.Helper()
		status, reply := sessionUpload(t, env, c, map[string]string{"X-Requested-With": "vectr"})
		if status != 401 || reply["error"] != "Upload token is missing or wrong." {
			t.Errorf("%s: got %d %v", name, status, reply)
		}
	}
	refused("no credentials", env.Client)

	fake := &http.Client{Transport: env.Client.Transport, Jar: env.Login(t, "admin", "admin-password").Jar}
	u, _ := url.Parse(env.URL)
	fake.Jar.SetCookies(u, []*http.Cookie{{Name: "vectr_session", Value: "fabricated"}})
	refused("invalid cookie", fake)

	expired := env.Login(t, "admin", "admin-password")
	env.Clock.Advance(31 * 24 * time.Hour) // session TTL is 30 days
	refused("expired cookie", expired)
	if countFiles(t, env) != 0 {
		t.Fatal("a row was written")
	}
}

func TestUploadWithSessionNeedsXHR(t *testing.T) {
	env := testutil.New(t)
	c := env.Login(t, "admin", "admin-password")
	plain := &http.Client{Jar: c.Jar, Transport: env.Client.Transport} // same cookie, no X-Requested-With
	status, _ := sessionUpload(t, env, plain, nil)
	if status != 403 {
		t.Fatalf("status %d, want 403", status)
	}
	if countFiles(t, env) != 0 {
		t.Fatal("a row was written")
	}
}

func TestUploadOptionsStored(t *testing.T) {
	env := testutil.New(t)
	status, reply := env.Upload(t, env.AdminToken, "shot.png", pngBytes, map[string]string{
		"X-Vectr-Expires": "24h", "X-Vectr-Max-Views": "3", "X-Vectr-Password": "pw", "X-Vectr-Application": "Chrome",
	})
	if status != 200 {
		t.Fatalf("status %d %v", status, reply)
	}
	f := fileRow(t, env, nameOf(t, reply))
	if f.ExpiresAt == nil || !f.ExpiresAt.Equal(env.Clock.Now().Add(24*time.Hour)) {
		t.Errorf("expires_at %v", f.ExpiresAt)
	}
	if f.MaxViews == nil || *f.MaxViews != 3 {
		t.Errorf("max_views %v", f.MaxViews)
	}
	if f.PasswordHash == nil || !httpapi.CheckPassword("pw", *f.PasswordHash) {
		t.Errorf("password_hash %v", f.PasswordHash)
	}
	if f.Application == nil || *f.Application != "Chrome" {
		t.Errorf("application %v", f.Application)
	}

	// No option headers: all off.
	_, reply = env.Upload(t, env.AdminToken, "shot.png", pngBytes, nil)
	f = fileRow(t, env, nameOf(t, reply))
	if f.ExpiresAt != nil || f.MaxViews != nil || f.PasswordHash != nil || f.Application != nil {
		t.Errorf("options set without headers: %+v", f)
	}
}

func TestUploadExpiresInDays(t *testing.T) {
	env := testutil.New(t)
	status, reply := env.Upload(t, env.AdminToken, "shot.png", pngBytes, map[string]string{"X-Vectr-Expires": "7d"})
	if status != 200 {
		t.Fatalf("status %d %v", status, reply)
	}
	f := fileRow(t, env, nameOf(t, reply))
	if f.ExpiresAt == nil || !f.ExpiresAt.Equal(env.Clock.Now().Add(168*time.Hour)) {
		t.Fatalf("expires_at %v", f.ExpiresAt)
	}
	_, reply = env.Upload(t, env.AdminToken, "shot.png", pngBytes, map[string]string{"X-Vectr-Expires": "1.5d"})
	if f := fileRow(t, env, nameOf(t, reply)); f.ExpiresAt == nil || !f.ExpiresAt.Equal(env.Clock.Now().Add(36*time.Hour)) {
		t.Fatalf("1.5d: expires_at %v", f.ExpiresAt)
	}
}

func TestUploadBadOption(t *testing.T) {
	env := testutil.New(t)
	for _, v := range []string{"soon", "0", "-1h", "d", "1e9999d", "1h1d", "0d", "-1d", ".5d"} {
		status, reply := env.Upload(t, env.AdminToken, "shot.png", pngBytes, map[string]string{"X-Vectr-Expires": v})
		wantRefusal(t, status, reply, 400, "X-Vectr-Expires is not a valid duration.")
	}
	for _, v := range []string{"0", "-2", "many"} {
		status, reply := env.Upload(t, env.AdminToken, "shot.png", pngBytes, map[string]string{"X-Vectr-Max-Views": v})
		wantRefusal(t, status, reply, 400, "X-Vectr-Max-Views is not a valid view limit.")
	}
	if countFiles(t, env) != 0 {
		t.Fatal("a row was written")
	}
	assertTmpEmpty(t, env)
}

func TestUploadNameShapes(t *testing.T) {
	env := testutil.New(t)
	for _, c := range []struct{ original, ext string }{
		{"README", ""},
		{"A.PNG", ".png"},
		{"a.tar.gz", ".gz"},
		{"снимок.png", ".png"},
		{"x.abcdefghijk", ""},
		{"x.abcdefghij", ".abcdefghij"},
	} {
		status, reply := env.Upload(t, env.AdminToken, c.original, []byte("data"), nil)
		if status != 200 {
			t.Fatalf("%s: status %d %v", c.original, status, reply)
		}
		name := nameOf(t, reply)
		if !regexp.MustCompile(`^[A-Za-z0-9]{8}` + regexp.QuoteMeta(c.ext) + `$`).MatchString(name) {
			t.Errorf("%s: name %q, want 8 characters + %q", c.original, name, c.ext)
		}
		if f := fileRow(t, env, name); f.OriginalName != c.original {
			t.Errorf("%s: original_name %q", c.original, f.OriginalName)
		}
	}
}

func TestUploadMimeFromContentNotClient(t *testing.T) {
	env := testutil.New(t)
	// No extension: MIME comes from the bytes. testutil.Upload sends Content-Type application/octet-stream.
	_, reply := env.Upload(t, env.AdminToken, "README", pngBytes, nil)
	if f := fileRow(t, env, nameOf(t, reply)); f.Mime != "image/png" || f.Kind != "image" {
		t.Fatalf("row %+v", f)
	}
	_, reply = env.Upload(t, env.AdminToken, "notes.zip", []byte("PK\x03\x04"), nil)
	if f := fileRow(t, env, nameOf(t, reply)); f.Kind != "other" || f.ThumbState != "none" {
		t.Fatalf("row %+v", f)
	}
}

func TestUploadEmptyFile(t *testing.T) {
	env := testutil.New(t)
	status, reply := env.Upload(t, env.AdminToken, "empty.txt", nil, nil)
	if status != 200 {
		t.Fatalf("status %d %v", status, reply)
	}
	name := nameOf(t, reply)
	if f := fileRow(t, env, name); f.Size != 0 || f.Kind != "text" {
		t.Fatalf("row %+v", f)
	}
	if fi, err := os.Stat(env.Storage.FilePath(name)); err != nil || fi.Size() != 0 {
		t.Fatalf("stat %v %v", fi, err)
	}
}

func TestUploadOverLimit(t *testing.T) {
	env := testutil.New(t)
	if err := env.Store.SetSetting(context.Background(), "max_upload_bytes", "10"); err != nil {
		t.Fatal(err)
	}
	status, reply := env.Upload(t, env.AdminToken, "a.txt", []byte("12345678901"), nil)
	wantRefusal(t, status, reply, 413, "File is larger than the limit of 10 B.")
	if countFiles(t, env) != 0 {
		t.Fatal("a row was written")
	}
	assertTmpEmpty(t, env)
	// exactly at the limit is fine
	if status, reply := env.Upload(t, env.AdminToken, "a.txt", []byte("1234567890"), nil); status != 200 {
		t.Fatalf("at limit: %d %v", status, reply)
	}
}

func TestHumanSize(t *testing.T) {
	for n, want := range map[int64]string{
		10: "10 B", 1023: "1023 B", 1024: "1 KB", 1536: "1.5 KB", 1572864: "1.5 MB", 10737418240: "10 GB",
	} {
		if got := httpapi.HumanSize(n); got != want {
			t.Errorf("HumanSize(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestUploadNameCollisionRetries(t *testing.T) {
	names := []string{"AAAAAAAA", "AAAAAAAA", "BBBBBBBB"}
	env := testutil.New(t, func(d *httpapi.Deps) {
		d.NewName = func() string { n := names[0]; names = names[1:]; return n }
	})
	admin, _ := env.Store.UserByName(context.Background(), "admin")
	if _, err := env.Store.InsertFile(context.Background(), store.NewFile{UserID: admin.ID, Name: "AAAAAAAA.png",
		OriginalName: "old.png", Mime: "image/png", Kind: "image", Size: 3}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(env.Storage.FilePath("AAAAAAAA.png"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	status, reply := env.Upload(t, env.AdminToken, "shot.png", pngBytes, nil)
	if status != 200 || nameOf(t, reply) != "BBBBBBBB.png" {
		t.Fatalf("got %d %v, want BBBBBBBB.png", status, reply)
	}
	if b, _ := os.ReadFile(env.Storage.FilePath("AAAAAAAA.png")); string(b) != "old" {
		t.Fatalf("old file now %q", b)
	}
	if f := fileRow(t, env, "AAAAAAAA.png"); f.OriginalName != "old.png" {
		t.Fatalf("old row %+v", f)
	}
}

func TestInsertFileTaken(t *testing.T) {
	env := testutil.New(t)
	admin, _ := env.Store.UserByName(context.Background(), "admin")
	nf := store.NewFile{UserID: admin.ID, Name: "x.txt", Mime: "text/plain", Kind: "text"}
	if _, err := env.Store.InsertFile(context.Background(), nf); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Store.InsertFile(context.Background(), nf); !errors.Is(err, store.ErrTaken) {
		t.Fatalf("err = %v, want ErrTaken", err)
	}
	if _, err := env.Store.FileByName(context.Background(), "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestUploadDiskFull(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) {
		d.Rename = func(string, string) error { return &os.LinkError{Op: "rename", Err: syscall.ENOSPC} }
	})
	status, reply := env.Upload(t, env.AdminToken, "shot.png", pngBytes, nil)
	wantRefusal(t, status, reply, 507, "The server is out of disk space.")
	if countFiles(t, env) != 0 {
		t.Fatal("row left behind")
	}
	assertTmpEmpty(t, env)
}

func TestUploadRenameFails(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) {
		d.Rename = func(string, string) error { return errors.New("boom") }
	})
	status, reply := env.Upload(t, env.AdminToken, "shot.png", pngBytes, nil)
	wantRefusal(t, status, reply, 500, "The file could not be saved.")
	if countFiles(t, env) != 0 {
		t.Fatal("row left behind")
	}
	assertTmpEmpty(t, env)
}

func TestRegenerateTokenInvalidatesOld(t *testing.T) {
	env := testutil.New(t)
	c := env.Login(t, "admin", "admin-password")
	res, err := c.Post(env.URL+"/api/me/token", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	m := decode(t, res)
	token, _ := m["token"].(string)
	if res.StatusCode != 200 || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(token) {
		t.Fatalf("got %d %v", res.StatusCode, m)
	}
	status, reply := env.Upload(t, env.AdminToken, "shot.png", pngBytes, nil)
	wantRefusal(t, status, reply, 401, "Upload token is missing or wrong.")
	if status, reply := env.Upload(t, token, "shot.png", pngBytes, nil); status != 200 {
		t.Fatalf("new token: %d %v", status, reply)
	}
}

func TestUploadTokensArePerUser(t *testing.T) {
	env := testutil.New(t)
	token := env.NewUser(t, "bob")
	_, reply := env.Upload(t, token, "shot.png", pngBytes, nil)
	bob, _ := env.Store.UserByName(context.Background(), "bob")
	if f := fileRow(t, env, nameOf(t, reply)); f.UserID != bob.ID {
		t.Fatalf("file owned by %d, want bob %d", f.UserID, bob.ID)
	}
	env.Login(t, "bob", "bob-password")
}

func TestSeedSettingsKeepsChanges(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	if _, err := env.Store.Setting(ctx, "link_base_url"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("fresh database has legacy domain setting: %v", err)
	}
	secret, err := env.Store.Setting(ctx, "secret")
	if err != nil || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(secret) {
		t.Fatalf("secret %q %v", secret, err)
	}
	if err := env.Store.AddDomain(ctx, "https://files.example"); err != nil {
		t.Fatal(err)
	}
	if err := env.Store.SetPrimary(ctx, "https://files.example"); err != nil {
		t.Fatal(err)
	}
	if err := env.Store.SeedSettings(ctx); err != nil {
		t.Fatal(err)
	}
	if domains, err := env.Store.Domains(ctx); err != nil || len(domains) != 2 || domains[0].Origin != "https://files.example" || !domains[0].IsPrimary {
		t.Fatalf("domains = %v, %v", domains, err)
	}
	if v, _ := env.Store.Setting(ctx, "secret"); v != secret {
		t.Fatal("secret changed")
	}
	_, reply := env.Upload(t, env.AdminToken, "shot.png", pngBytes, nil)
	if url, _ := reply["url"].(string); !strings.HasPrefix(url, "https://files.example/i/") {
		t.Fatalf("url %q", url)
	}
}

func TestMeReportsUploadSettings(t *testing.T) {
	env := testutil.New(t)
	c := env.Login(t, "admin", "admin-password")
	m := decode(t, get(t, c, env.URL+"/api/me"))
	if m["linkBaseUrl"] != "https://i.tagged.icu" || m["maxUploadBytes"] != float64(10737418240) || m["chunkBytes"] != float64(16777216) {
		t.Fatalf("me %v", m)
	}
}

func convertFixture(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", path))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestUploadConvertsWebp(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) { d.Thumbs = nil }) // server default: png
	status, reply := env.Upload(t, env.AdminToken, "photo.webp", convertFixture(t, "convert/testdata/photo.webp"), nil)
	if status != 200 {
		t.Fatalf("%d %v", status, reply)
	}
	name := nameOf(t, reply)
	if !strings.HasSuffix(name, ".png") || !strings.HasSuffix(reply["url"].(string), ".png") {
		t.Fatalf("reply %v", reply)
	}
	res := env.Get(t, "/i/"+name, nil)
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" || !bytes.HasPrefix(body, []byte("\x89PNG")) {
		t.Fatalf("GET %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	f := fileRow(t, env, name)
	if f.OriginalName != "photo.png" || f.Mime != "image/png" || f.Size != int64(len(body)) {
		t.Fatalf("row %+v", f)
	}
	assertTmpEmpty(t, env)
}

func TestUploadConvertFailureKeepsOriginal(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) {
		d.Thumbs = nil
		d.Convert = func(context.Context, string, string, string) (string, error) { return "", errors.New("boom") }
	})
	orig := convertFixture(t, "convert/testdata/photo.webp")
	status, reply := env.Upload(t, env.AdminToken, "photo.webp", orig, nil)
	if status != 200 {
		t.Fatalf("%d %v", status, reply)
	}
	name := nameOf(t, reply)
	if !strings.HasSuffix(name, ".webp") || !bytes.Equal(storedBytes(t, env, reply), orig) {
		t.Fatalf("stored %s changed", name)
	}
	if f := fileRow(t, env, name); f.OriginalName != "photo.webp" || f.Mime != "image/webp" {
		t.Fatalf("row %+v", f)
	}
	assertTmpEmpty(t, env)
}

func TestUploadConvertSkips(t *testing.T) {
	var calls atomic.Int32
	env := testutil.New(t, func(d *httpapi.Deps) {
		d.Thumbs = nil
		d.Convert = func(context.Context, string, string, string) (string, error) {
			calls.Add(1)
			return "", errors.New("must not be called")
		}
	})
	webp := convertFixture(t, "convert/testdata/photo.webp")
	for _, c := range []struct {
		name    string
		body    []byte
		headers map[string]string
	}{
		{"anim.gif", convertFixture(t, "thumb/testdata/sample.gif"), nil},
		{"clip.mp4", convertFixture(t, "thumb/testdata/sample.mp4"), nil},
		{"shot.png", pngBytes, nil},
		{"photo.webp", webp, map[string]string{"X-Vectr-Convert": "off"}},
		{"photo.webp", webp, map[string]string{"X-Vectr-Convert": "webp"}},
	} {
		if status, reply := env.Upload(t, env.AdminToken, c.name, c.body, c.headers); status != 200 {
			t.Fatalf("%s: %d %v", c.name, status, reply)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("Convert called %d times", n)
	}
}

// A conversion larger than the upload limit is discarded: the original is stored.
func TestUploadConvertOverLimitKeepsOriginal(t *testing.T) {
	orig := convertFixture(t, "convert/testdata/photo.webp")
	env := testutil.New(t, func(d *httpapi.Deps) {
		d.Thumbs = nil
		d.Convert = func(_ context.Context, _, dstDir, target string) (string, error) {
			out := filepath.Join(dstDir, "big."+target)
			return out, os.WriteFile(out, make([]byte, len(orig)+1), 0o644)
		}
	})
	putSettings(t, env, func(in map[string]any) { in["maxUploadBytes"] = float64(len(orig)) })
	status, reply := env.Upload(t, env.AdminToken, "photo.webp", orig, nil)
	if status != 200 {
		t.Fatalf("%d %v", status, reply)
	}
	name := nameOf(t, reply)
	if !strings.HasSuffix(name, ".webp") || !bytes.Equal(storedBytes(t, env, reply), orig) {
		t.Fatalf("stored %s changed", name)
	}
	assertTmpEmpty(t, env)
}
