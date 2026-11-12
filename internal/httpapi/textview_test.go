package httpapi_test

import (
	"bytes"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"github.com/tagged/vectr/internal/testutil"
)

func TestTextViewerForBrowsers(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "main.go", []byte("package main\n\nfunc main() {}\n"), nil)
	name := strings.TrimPrefix(path, "/i/")
	res := env.Get(t, path, map[string]string{"Accept": "text/html"})
	body := readBody(t, res)
	if res.StatusCode != 200 {
		t.Fatalf("status %d body %s", res.StatusCode, body)
	}
	if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("Content-Type %q", ct)
	}
	if res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("X-Content-Type-Options %q", res.Header.Get("X-Content-Type-Options"))
	}
	csp := res.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "style-src 'nonce-") || !strings.Contains(csp, "script-src 'nonce-") {
		t.Errorf("Content-Security-Policy %q", csp)
	}
	for _, want := range []string{
		"<title>main.go</title>",
		`class="chroma"`,
		`class="ln"`,
		`class="kd"`,
		"/raw/" + name,
		"/raw/" + name + "?download=1",
		">Copy<",
		">Raw<",
		">Download<",
		"<script nonce=",
		"<style nonce=",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
	if strings.Contains(body, " src=") || strings.Contains(body, "href=\"http") {
		t.Errorf("page loads something from elsewhere:\n%s", body)
	}
}

func TestTextPlainForPrograms(t *testing.T) {
	env := testutil.New(t)
	src := []byte("package main\n")
	path := upload(t, env, "main.go", src, nil)
	res := env.Get(t, path, map[string]string{"Accept": "*/*"})
	if body := readBody(t, res); res.StatusCode != 200 || body != string(src) {
		t.Fatalf("status %d body %q", res.StatusCode, body)
	}
	if ct := res.Header.Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Errorf("Content-Type %q", ct)
	}
}

func TestRawIsAlwaysPlain(t *testing.T) {
	env := testutil.New(t)
	src := []byte("<script>alert(1)</script>")
	path := upload(t, env, "page.html", src, nil)
	name := strings.TrimPrefix(path, "/i/")
	res := env.Get(t, "/raw/"+name, map[string]string{"Accept": "text/html"})
	if body := readBody(t, res); res.StatusCode != 200 || body != string(src) {
		t.Fatalf("status %d body %q", res.StatusCode, body)
	}
	if ct := res.Header.Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Errorf("Content-Type %q", ct)
	}
	if v := res.Header.Get("X-Content-Type-Options"); v != "nosniff" {
		t.Errorf("X-Content-Type-Options %q", v)
	}
}

func TestViewerEscapesContent(t *testing.T) {
	env := testutil.New(t)
	raw := "<script>alert(1)</script>"
	path := upload(t, env, "x.txt", []byte(raw), nil)
	res := env.Get(t, path, map[string]string{"Accept": "text/html"})
	body := readBody(t, res)
	if res.StatusCode != 200 {
		t.Fatalf("status %d body %s", res.StatusCode, body)
	}
	if !strings.Contains(body, "&lt;script&gt;") || strings.Contains(body, raw) {
		t.Fatalf("content not escaped:\n%s", body)
	}
}

func TestLargeTextNotColoured(t *testing.T) {
	env := testutil.New(t)
	const size = 1_048_577
	src := append([]byte("package main\n"), bytes.Repeat([]byte("a"), size-len("package main\n"))...)
	if len(src) != size {
		t.Fatalf("len %d", len(src))
	}
	path := upload(t, env, "big.go", src, nil)
	res := env.Get(t, path, map[string]string{"Accept": "text/html"})
	body := readBody(t, res)
	if res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}
	if strings.Contains(body, `class="kd"`) || strings.Contains(body, `class="k"`) || strings.Contains(body, `class="nx"`) {
		t.Fatal("large file was coloured")
	}
	if !strings.Contains(body, `class="ln"`) {
		t.Fatal("no line numbers")
	}
}

func TestViewerShowsFirst4MB(t *testing.T) {
	env := testutil.New(t)
	const cap = 4_194_304
	const marker = "MARKEREND!" // 10 bytes, only past the cap
	if len(marker) != 10 {
		t.Fatalf("marker len %d", len(marker))
	}
	src := append(bytes.Repeat([]byte("a"), cap), marker...)
	path := upload(t, env, "big.txt", src, nil)
	res := env.Get(t, path, map[string]string{"Accept": "text/html"})
	body := readBody(t, res)
	if res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}
	if !strings.Contains(body, "Showing the first 4 MB. Open Raw for the whole file.") {
		t.Fatal("viewer missing the truncation notice")
	}
	if strings.Contains(body, marker) {
		t.Fatal("viewer included bytes past 4 MB")
	}
	if !strings.Contains(body, `class="ln"`) || !strings.Contains(body, "/raw/") {
		t.Fatal("truncated viewer missing line numbers or the Raw link")
	}
}

func TestRawPasswordThenViewerAndRaw(t *testing.T) {
	env := testutil.New(t)
	src := []byte("secret text\n")
	path := upload(t, env, "notes.txt", src, map[string]string{"X-Vectr-Password": "hunter22"})
	name := strings.TrimPrefix(path, "/i/")

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Transport: env.Client.Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	res := send(t, client, "GET", env.URL+"/raw/"+name, nil, map[string]string{"Accept": "text/html"})
	body := readBody(t, res)
	if res.StatusCode != 200 || !strings.Contains(body, `action="`+path+`"`) {
		t.Fatalf("raw password page: status %d body %s", res.StatusCode, body)
	}

	res = send(t, client, "POST", env.URL+path, strings.NewReader(url.Values{"password": {"hunter22"}}.Encode()),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	if body := readBody(t, res); res.StatusCode != 303 {
		t.Fatalf("unlock: status %d body %s", res.StatusCode, body)
	}

	res = send(t, client, "GET", env.URL+path, nil, map[string]string{"Accept": "text/html"})
	body = readBody(t, res)
	if res.StatusCode != 200 || !strings.Contains(body, "secret text") || strings.Contains(body, "<form") {
		t.Fatalf("viewer: status %d body %s", res.StatusCode, body)
	}

	res = send(t, client, "GET", env.URL+"/raw/"+name, nil, nil)
	if body := readBody(t, res); res.StatusCode != 200 || body != string(src) {
		t.Fatalf("raw: status %d body %q", res.StatusCode, body)
	}
}

func TestRawDownload(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "notes.txt", []byte("hello\n"), nil)
	name := strings.TrimPrefix(path, "/i/")
	res := env.Get(t, "/raw/"+name+"?download=1", nil)
	readBody(t, res)
	if res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}
	want := "attachment; filename=" + name
	if got := res.Header.Get("Content-Disposition"); got != want {
		t.Fatalf("Content-Disposition %q, want %q", got, want)
	}
}

func TestRawOnImageRedirects(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "shot.png", pngBytes, nil)
	name := strings.TrimPrefix(path, "/i/")
	res := send(t, noRedirect(env), "GET", env.URL+"/raw/"+name, nil, nil)
	if res.StatusCode != 302 || res.Header.Get("Location") != path {
		t.Fatalf("status %d Location %q, want 302 %s", res.StatusCode, res.Header.Get("Location"), path)
	}
}

func TestTextRespectsPassword(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "main.go", []byte("package main\n"), map[string]string{"X-Vectr-Password": "hunter22"})
	name := strings.TrimPrefix(path, "/i/")
	res := env.Get(t, path, map[string]string{"Accept": "text/html"})
	body := readBody(t, res)
	if res.StatusCode != 200 || !strings.Contains(body, "<form") {
		t.Fatalf("status %d body %q", res.StatusCode, body)
	}
	if strings.Contains(body, "package main") || strings.Contains(body, `class="chroma"`) {
		t.Fatalf("viewer shown instead of the password page:\n%s", body)
	}
	if f := fileRow(t, env, name); f.Views != 0 {
		t.Errorf("password page counted a view: %d", f.Views)
	}
}

func TestTextAndRawCountViews(t *testing.T) {
	env := testutil.New(t)
	path := upload(t, env, "main.go", []byte("package main\n"), map[string]string{"X-Vectr-Max-Views": "4"})
	name := strings.TrimPrefix(path, "/i/")
	steps := []struct {
		url string
		hdr map[string]string
	}{
		{path, map[string]string{"Accept": "text/html"}},
		{path, map[string]string{"Accept": "*/*"}},
		{"/raw/" + name, map[string]string{"Accept": "text/html"}},
		{"/raw/" + name, map[string]string{"Range": "bytes=5-"}},
	}
	for _, s := range steps {
		if res := env.Get(t, s.url, s.hdr); res.StatusCode >= 400 && res.StatusCode != 416 {
			t.Fatalf("%s %v: status %d", s.url, s.hdr, res.StatusCode)
		}
	}
	if f := fileRow(t, env, name); f.Views != 4 {
		t.Fatalf("views %d, want 4 (viewer, plain, raw and the range: view-limited links count every GET)", f.Views)
	}
}
