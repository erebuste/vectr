package httpapi_test

import (
	"context"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/testutil"
)

// linkPath is the path part of the upload reply's url.
func linkPath(t *testing.T, reply map[string]any) string {
	t.Helper()
	raw, _ := reply["url"].(string)
	u, err := url.Parse(raw)
	if err != nil || u.Path == "" {
		t.Fatalf("reply %v has no usable url", reply)
	}
	return u.EscapedPath()
}

func upload(t *testing.T, env *testutil.Env, filename string, body []byte, headers map[string]string) string {
	t.Helper()
	status, reply := env.Upload(t, env.AdminToken, filename, body, headers)
	if status != 200 {
		t.Fatalf("upload %s: status %d %v", filename, status, reply)
	}
	return linkPath(t, reply)
}

func readBody(t *testing.T, res *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// noRedirect is env's client without cookie jar or redirect following.
func noRedirect(env *testutil.Env) *http.Client {
	return &http.Client{Transport: env.Client.Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func send(t *testing.T, c *http.Client, method, target string, body io.Reader, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, target, body)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func wantNotFound(t *testing.T, res *http.Response) {
	t.Helper()
	if body := readBody(t, res); res.StatusCode != 404 || body != "Not found." {
		t.Fatalf("status %d body %q, want 404 Not found.", res.StatusCode, body)
	}
}

func wantFileHeaders(t *testing.T, res *http.Response) {
	t.Helper()
	if v := res.Header.Get("X-Content-Type-Options"); v != "nosniff" {
		t.Errorf("X-Content-Type-Options %q", v)
	}
	if v := res.Header.Get("Content-Security-Policy"); v != "sandbox" {
		t.Errorf("Content-Security-Policy %q", v)
	}
}

func TestServeImage(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "shot.png", pngBytes, nil)
	res := env.Get(t, path, nil)
	if body := readBody(t, res); res.StatusCode != 200 || body != string(pngBytes) {
		t.Fatalf("status %d body %q", res.StatusCode, body)
	}
	if ct := res.Header.Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type %q", ct)
	}
	wantFileHeaders(t, res)
	if cc := res.Header.Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Errorf("Cache-Control %q", cc)
	}
	if res.Header.Get("Last-Modified") == "" {
		t.Error("no Last-Modified")
	}
}

func TestServeUnknown(t *testing.T) {
	env := testutil.New(t)
	wantNotFound(t, env.Get(t, "/i/nope.png", nil))
}

func TestServeTraversal(t *testing.T) {
	env := testutil.New(t)
	upload(t, env, "shot.png", pngBytes, nil)
	// The router cleans the first two and redirects. Do not follow: once the panel
	// serves /, a followed redirect is 200 index.html. A 404, or a 3xx whose
	// Location is not under /i/, is fine. %5c is not cleaned that way; the handler
	// sees a name that is not in the database.
	c := noRedirect(env)
	for _, p := range []string{"/i/..%2f..%2fetc%2fpasswd", "/i/%2e%2e"} {
		res := send(t, c, http.MethodGet, env.URL+p, nil, nil)
		if res.StatusCode == http.StatusOK {
			t.Errorf("%s: status 200 body %q", p, readBody(t, res))
			continue
		}
		if res.StatusCode >= 300 && res.StatusCode < 400 {
			if loc := res.Header.Get("Location"); strings.Contains(loc, "/i/") {
				t.Errorf("%s: redirect Location %q", p, loc)
			}
		}
	}
	if res := env.Get(t, "/i/..%5c..%5cfiles", nil); res.StatusCode != 404 {
		t.Errorf("/i/..%%5c..%%5cfiles: status %d", res.StatusCode)
	}
}

func TestServeOddNames(t *testing.T) {
	env := testutil.New(t)
	for _, name := range []string{"README", "A.PNG", "a.tar.gz", "снимок.png", "x.abcdefghijk", "x.abcdefghij"} {
		body := []byte("bytes of " + name)
		path := upload(t, env, name, body, nil)
		if res := env.Get(t, path, nil); res.StatusCode != 200 || readBody(t, res) != string(body) {
			t.Errorf("%s (%s): status %d", name, path, res.StatusCode)
		}
	}
}

func TestServeRange(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "data.bin", []byte("0123456789"), nil)
	res := env.Get(t, path, map[string]string{"Range": "bytes=2-5"})
	if body := readBody(t, res); res.StatusCode != 206 || body != "2345" {
		t.Fatalf("status %d body %q", res.StatusCode, body)
	}
	if v := res.Header.Get("Accept-Ranges"); v != "bytes" {
		t.Errorf("Accept-Ranges %q", v)
	}
}

func TestHTMLAndSVGCannotRun(t *testing.T) {
	env := testutil.New(t)
	evil := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	for _, name := range []string{"evil.svg", "evil.bin", "evil.html"} {
		res := env.Get(t, upload(t, env, name, evil, nil), nil)
		if res.StatusCode != 200 {
			t.Fatalf("%s: status %d", name, res.StatusCode)
		}
		wantFileHeaders(t, res)
	}
}

// Opening a video link directly: the browser's player page fetches the file itself.
// From a plain sandbox (null origin) that fetch fails CORS, so media keeps its origin.
// Scripts stay blocked, and a script disguised as .mp4 is still served as video.
func TestMediaKeepsOriginButCannotRun(t *testing.T) {
	env := testutil.New(t)
	evil := []byte(`<html><script>alert(1)</script></html>`)
	for _, name := range []string{"clip.mp4", "sound.mp3", "evil.mp4"} {
		res := env.Get(t, upload(t, env, name, evil, nil), nil)
		readBody(t, res)
		if v := res.Header.Get("Content-Security-Policy"); v != "sandbox allow-same-origin" {
			t.Errorf("%s: Content-Security-Policy %q", name, v)
		}
		if v := res.Header.Get("X-Content-Type-Options"); v != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options %q", name, v)
		}
		if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "video/") && !strings.HasPrefix(ct, "audio/") {
			t.Errorf("%s: Content-Type %q", name, ct)
		}
	}
}

func TestViewCounting(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "data.bin", []byte("0123456789"), nil)
	name := strings.TrimPrefix(path, "/i/")
	steps := []struct {
		method, rng string
		views       int
	}{
		{"GET", "", 1},
		{"GET", "bytes=0-", 2},
		{"GET", "bytes=5-", 2},
		{"HEAD", "", 2},
	}
	for _, s := range steps {
		h := map[string]string{}
		if s.rng != "" {
			h["Range"] = s.rng
		}
		res := send(t, env.Client, s.method, env.URL+path, nil, h)
		if res.StatusCode >= 300 {
			t.Fatalf("%s %s: status %d", s.method, s.rng, res.StatusCode)
		}
		if f := fileRow(t, env, name); f.Views != s.views {
			t.Fatalf("after %s %q: views %d, want %d", s.method, s.rng, f.Views, s.views)
		}
	}
}

func TestMaxViews(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "shot.png", pngBytes, map[string]string{"X-Vectr-Max-Views": "2"})
	for i := 0; i < 2; i++ {
		if res := env.Get(t, path, nil); res.StatusCode != 200 {
			t.Fatalf("view %d: status %d", i+1, res.StatusCode)
		}
	}
	wantNotFound(t, env.Get(t, path, nil))
}

func TestExpiry(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "shot.png", pngBytes, map[string]string{"X-Vectr-Expires": "1h"})
	if res := env.Get(t, path, nil); res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}
	env.Clock.Advance(2 * time.Hour)
	wantNotFound(t, env.Get(t, path, nil))
}

func postPassword(t *testing.T, env *testutil.Env, path, password string) *http.Response {
	t.Helper()
	return send(t, noRedirect(env), "POST", env.URL+path, strings.NewReader(url.Values{"password": {password}}.Encode()),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
}

func TestPasswordFlow(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "shot.png", pngBytes, map[string]string{"X-Vectr-Password": "hunter22"})
	name := strings.TrimPrefix(path, "/i/")

	res := env.Get(t, path, nil)
	if body := readBody(t, res); res.StatusCode != 200 || !strings.Contains(body, "<form") {
		t.Fatalf("status %d body %q", res.StatusCode, body)
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type %q", ct)
	}
	if f := fileRow(t, env, name); f.Views != 0 {
		t.Errorf("password page counted a view: %d", f.Views)
	}

	res = postPassword(t, env, path, "wrong")
	if body := readBody(t, res); res.StatusCode != 401 || !strings.Contains(body, "Wrong password.") {
		t.Fatalf("wrong: status %d body %q", res.StatusCode, body)
	}

	res = postPassword(t, env, path, "hunter22")
	if res.StatusCode != 303 || res.Header.Get("Location") != path {
		t.Fatalf("right: status %d Location %q", res.StatusCode, res.Header.Get("Location"))
	}
	var unlock *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == "vu_"+name {
			unlock = c
		}
	}
	if unlock == nil || unlock.MaxAge != 3600 || unlock.Path != path || !unlock.HttpOnly || !unlock.Secure {
		t.Fatalf("cookie %+v", unlock)
	}

	res = send(t, env.Client, "GET", env.URL+path, nil, map[string]string{"Cookie": unlock.Name + "=" + unlock.Value})
	if body := readBody(t, res); res.StatusCode != 200 || body != string(pngBytes) {
		t.Fatalf("with cookie: status %d body %q", res.StatusCode, body)
	}
	if cc := res.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control %q", cc)
	}

	// A forged cookie does not unlock.
	res = send(t, env.Client, "GET", env.URL+path, nil, map[string]string{"Cookie": unlock.Name + "=00ff"})
	if body := readBody(t, res); !strings.Contains(body, "<form") {
		t.Fatalf("forged cookie served %q", body)
	}
}

func TestPasswordFormNeedsNoXHRHeader(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "shot.png", pngBytes, map[string]string{"X-Vectr-Password": "hunter22"})
	if res := postPassword(t, env, path, "hunter22"); res.StatusCode != 303 {
		t.Fatalf("status %d", res.StatusCode)
	}
}

func TestPasswordThrottle(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "shot.png", pngBytes, map[string]string{"X-Vectr-Password": "hunter22"})
	for i := 0; i < 5; i++ {
		if res := postPassword(t, env, path, "wrong"); res.StatusCode != 401 {
			t.Fatalf("attempt %d: status %d", i+1, res.StatusCode)
		}
	}
	if res := postPassword(t, env, path, "hunter22"); res.StatusCode != 429 {
		t.Fatalf("6th: status %d", res.StatusCode)
	}
}

func TestOptionedFilesNotCached(t *testing.T) {
	env := testutil.New(t)
	for _, h := range []map[string]string{{"X-Vectr-Expires": "1h"}, {"X-Vectr-Max-Views": "5"}} {
		res := env.Get(t, upload(t, env, "shot.png", pngBytes, h), nil)
		if cc := res.Header.Get("Cache-Control"); res.StatusCode != 200 || cc != "no-store" {
			t.Errorf("%v: status %d Cache-Control %q", h, res.StatusCode, cc)
		}
	}
}

// A view-limited link ignores Range and counts every GET, so later-piece requests cannot read
// it for free; on /raw too.
func TestRangeViewRules(t *testing.T) {
	env := testutil.New(t)
	for _, rng := range []string{"bytes=-100", "bytes=5-9,0-4", "bytes=0-3", "junk", "bytes=5-", "bytes=1-", "bytes=5-7"} {
		for _, raw := range []bool{false, true} {
			path := upload(t, env, "data.bin", []byte("0123456789"), map[string]string{"X-Vectr-Max-Views": "1"})
			if raw {
				path = "/raw/" + strings.TrimPrefix(path, "/i/")
			}
			res := env.Get(t, path, map[string]string{"Range": rng})
			if body := readBody(t, res); res.StatusCode != 200 || body != "0123456789" {
				t.Fatalf("%s %q: status %d body %q, want the whole file", path, rng, res.StatusCode, body)
			}
			if res := env.Get(t, path, map[string]string{"Range": rng}); res.StatusCode != 404 {
				t.Errorf("%s %q: second request status %d, want 404", path, rng, res.StatusCode)
			}
		}
	}
}

func TestUnlockCookieExpires(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "shot.png", pngBytes, map[string]string{"X-Vectr-Password": "hunter22"})
	res := postPassword(t, env, path, "hunter22")
	cookies := res.Cookies()
	if res.StatusCode != 303 || len(cookies) != 1 {
		t.Fatalf("status %d cookies %v", res.StatusCode, cookies)
	}
	get := func() string {
		return readBody(t, send(t, env.Client, "GET", env.URL+path, nil,
			map[string]string{"Cookie": cookies[0].Name + "=" + cookies[0].Value}))
	}
	if body := get(); body != string(pngBytes) {
		t.Fatalf("fresh cookie: %q", body)
	}
	env.Clock.Advance(61 * time.Minute)
	if body := get(); !strings.Contains(body, "<form") {
		t.Fatalf("expired cookie served %q", body)
	}
}

func TestFinalViewConcurrent(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "shot.png", pngBytes, map[string]string{"X-Vectr-Max-Views": "1"})
	codes := make(chan int, 10)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := env.Client.Get(env.URL + path)
			if err != nil {
				t.Error(err)
				return
			}
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
			codes <- res.StatusCode
		}()
	}
	wg.Wait()
	close(codes)
	ok := 0
	for c := range codes {
		if c == 200 {
			ok++
		} else if c != 404 {
			t.Errorf("status %d", c)
		}
	}
	if ok != 1 {
		t.Fatalf("%d responses were 200, want exactly 1", ok)
	}
}

var keepName = map[string]string{"X-Vectr-Keep-Name": "on"}

// wantDisposition parses Content-Disposition and checks its type and filename.
func wantDisposition(t *testing.T, res *http.Response, disposition, filename string) {
	t.Helper()
	raw := res.Header.Get("Content-Disposition")
	if strings.ContainsAny(raw, "\r\n") {
		t.Fatalf("Content-Disposition %q holds CR/LF", raw)
	}
	got, params, err := mime.ParseMediaType(raw)
	if err != nil || got != disposition || params["filename"] != filename {
		t.Fatalf("Content-Disposition %q (%v), want %s with filename %q", raw, err, disposition, filename)
	}
}

func TestKeepNameHeader(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "shot.png", pngBytes, keepName)
	if f := fileRow(t, env, strings.TrimPrefix(path, "/i/")); !f.KeepName {
		t.Fatalf("row %+v has KeepName false", f)
	}
	res := env.Get(t, path, nil)
	if body := readBody(t, res); res.StatusCode != 200 || body != string(pngBytes) {
		t.Fatalf("status %d", res.StatusCode)
	}
	wantDisposition(t, res, "inline", "shot.png")
	// Range pieces carry it too and are still served.
	res = env.Get(t, path, map[string]string{"Range": "bytes=1-3"})
	if body := readBody(t, res); res.StatusCode != 206 || body != string(pngBytes[1:4]) {
		t.Fatalf("range: status %d", res.StatusCode)
	}
	wantDisposition(t, res, "inline", "shot.png")
}

func TestKeepNameNonASCII(t *testing.T) {
	env := testutil.New(t)
	original := `снимок "1".png`
	path := upload(t, env, original, pngBytes, keepName)
	res := env.Get(t, path, nil)
	readBody(t, res)
	wantDisposition(t, res, "inline", original)
}

func TestKeepNameOff(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "shot.png", pngBytes, nil)
	res := env.Get(t, path, nil)
	readBody(t, res)
	if got := res.Header.Get("Content-Disposition"); got != "" {
		t.Fatalf("Content-Disposition %q, want none", got)
	}
	path = upload(t, env, "shot.png", pngBytes, map[string]string{"X-Vectr-Keep-Name": "off"})
	res = env.Get(t, path, nil)
	readBody(t, res)
	if got := res.Header.Get("Content-Disposition"); got != "" {
		t.Fatalf("off: Content-Disposition %q, want none", got)
	}
}

func TestKeepNameRawDownload(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "my notes.txt", []byte("hello\n"), keepName)
	name := strings.TrimPrefix(path, "/i/")
	res := env.Get(t, "/raw/"+name, nil)
	if body := readBody(t, res); res.StatusCode != 200 || body != "hello\n" {
		t.Fatalf("raw: status %d body %q", res.StatusCode, body)
	}
	wantDisposition(t, res, "inline", "my notes.txt")
	res = env.Get(t, "/raw/"+name+"?download=1", nil)
	readBody(t, res)
	wantDisposition(t, res, "attachment", "my notes.txt")
	res = env.Get(t, path, nil) // the route without Accept: text/html sends the bytes
	readBody(t, res)
	wantDisposition(t, res, "inline", "my notes.txt")
}

func TestKeepNameConverted(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) { d.Thumbs = nil }) // server default: png
	headers := map[string]string{"X-Vectr-Keep-Name": "on", "X-Vectr-Convert": "png"}
	path := upload(t, env, "photo.webp", convertFixture(t, "convert/testdata/photo.webp"), headers)
	res := env.Get(t, path, nil)
	readBody(t, res)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("status %d type %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	wantDisposition(t, res, "inline", "photo.png")
}

func TestFileRouteDownload(t *testing.T) {
	env := testutil.New(t)
	html := map[string]string{"Accept": "text/html"}
	img := upload(t, env, "shot.png", pngBytes, nil)
	res := env.Get(t, img+"?download=1", nil)
	if body := readBody(t, res); res.StatusCode != 200 || body != string(pngBytes) {
		t.Fatalf("image: status %d", res.StatusCode)
	}
	wantDisposition(t, res, "attachment", strings.TrimPrefix(img, "/i/"))

	img = upload(t, env, "shot.png", pngBytes, keepName)
	res = env.Get(t, img+"?download=1", html)
	readBody(t, res)
	wantDisposition(t, res, "attachment", "shot.png")

	txt := upload(t, env, "notes.txt", []byte("hello\n"), keepName)
	res = env.Get(t, txt+"?download=1", html) // skips the text viewer
	if body := readBody(t, res); res.StatusCode != 200 || body != "hello\n" ||
		res.Header.Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("text: status %d type %q body %q", res.StatusCode, res.Header.Get("Content-Type"), body)
	}
	wantDisposition(t, res, "attachment", "notes.txt")
}

// The unlock cookie is bound to the file's ID and password: a new password (or a new file under
// the same name) needs a new unlock.
func TestUnlockCookieBoundToPassword(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "shot.png", pngBytes, map[string]string{"X-Vectr-Password": "hunter22"})
	res := postPassword(t, env, path, "hunter22")
	cookies := res.Cookies()
	if res.StatusCode != 303 || len(cookies) != 1 {
		t.Fatalf("status %d cookies %v", res.StatusCode, cookies)
	}
	get := func() string {
		return readBody(t, send(t, env.Client, "GET", env.URL+path, nil,
			map[string]string{"Cookie": cookies[0].Name + "=" + cookies[0].Value}))
	}
	if body := get(); body != string(pngBytes) {
		t.Fatalf("fresh cookie: %q", body)
	}
	hash, err := httpapi.HashPassword("another-one")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.Store.Pool.Exec(context.Background(), "UPDATE files SET password_hash = $1 WHERE name = $2",
		hash, strings.TrimPrefix(path, "/i/")); err != nil {
		t.Fatal(err)
	}
	if body := get(); !strings.Contains(body, "<form") {
		t.Fatalf("cookie for the old password served %q", body)
	}
}
