package httpapi_test

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/testutil"
)

func rateSettings(t *testing.T, e *testutil.Env, edit func(map[string]any)) {
	t.Helper()
	c := e.Login(t, "admin", "admin-password")
	in := readServerSettings(t, c, e.URL)
	edit(in["rateLimit"].(map[string]any))
	adminRequest(t, c, "PUT", e.URL+"/api/admin/settings", settingsBody(t, in), 204)
}

func rateUpload(t *testing.T, e *testutil.Env, c *http.Client, token string) *http.Response {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	p, err := mw.CreateFormFile("file", "test.txt")
	if err != nil {
		t.Fatal(err)
	}
	p.Write([]byte("hello"))
	mw.Close()
	headers := map[string]string{"Content-Type": mw.FormDataContentType()}
	if token != "" {
		headers["Authorization"] = token
	}
	return send(t, c, "POST", e.URL+"/api/upload", &body, headers)
}

func wantRateLimit(t *testing.T, res *http.Response, message, seconds string) {
	t.Helper()
	if res.StatusCode != 429 {
		t.Fatalf("status %d, want 429; body %q", res.StatusCode, readBody(t, res))
	}
	wantRefusal(t, res.StatusCode, decode(t, res), 429, message)
	if got := res.Header.Get("Retry-After"); got != seconds {
		t.Fatalf("Retry-After = %q, want %q", got, seconds)
	}
	if got := res.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q", got)
	}
}

func TestUploadRateLimit(t *testing.T) {
	e := testutil.New(t)
	token := e.NewUser(t, "alice")
	c := e.Login(t, "alice", "alice-password")
	_, secondToken := createUploader(t, e, c, `{"name":"second","settings":{}}`)
	rateSettings(t, e, func(st map[string]any) { st["max"] = 2 })
	for _, tok := range []string{token, secondToken} {
		if status, reply := e.Upload(t, tok, "test.txt", []byte("hello"), nil); status != 200 {
			t.Fatalf("upload: %d %v", status, reply)
		}
	}
	// Session and uploader tokens share the user's budget.
	e.Clock.Advance(100 * time.Millisecond)
	wantRateLimit(t, rateUpload(t, e, c, ""), "Too many uploads. Try again in 60 seconds.", "60")
	e.Clock.Advance(59400 * time.Millisecond)
	wantRateLimit(t, rateUpload(t, e, e.Client, token), "Too many uploads. Try again in 1 seconds.", "1")
	if countFiles(t, e) != 2 {
		t.Fatal("refused uploads stored files")
	}
	other := e.NewUser(t, "bob")
	if status, reply := e.Upload(t, other, "test.txt", []byte("hello"), nil); status != 200 {
		t.Fatalf("another user: %d %v", status, reply)
	}
	e.Clock.Advance(1500 * time.Millisecond) // 61 seconds from the first upload
	if res := rateUpload(t, e, c, ""); res.StatusCode != 200 {
		t.Fatalf("after reset: %d %v", res.StatusCode, decode(t, res))
	}
}

func TestUploadRateLimitAdminBypass(t *testing.T) {
	e := testutil.New(t)
	rateSettings(t, e, func(st map[string]any) { st["max"] = 1 })
	for i := 0; i < 3; i++ {
		if status, reply := e.Upload(t, e.AdminToken, "test.txt", []byte("hello"), nil); status != 200 {
			t.Fatalf("admin bypass: %d %v", status, reply)
		}
	}
	rateSettings(t, e, func(st map[string]any) { st["adminBypass"] = false })
	if status, _ := e.Upload(t, e.AdminToken, "test.txt", []byte("hello"), nil); status != 200 {
		t.Fatalf("first counted upload: %d", status)
	}
	wantRateLimit(t, rateUpload(t, e, e.Client, e.AdminToken), "Too many uploads. Try again in 60 seconds.", "60")
}

func trustedRateProxy(d *httpapi.Deps) {
	_, prefix, _ := net.ParseCIDR("127.0.0.0/8")
	d.Config.TrustedProxies = []*net.IPNet{prefix}
}

func TestUploadRateLimitAllowList(t *testing.T) {
	for _, tc := range []struct {
		name, entry, client string
		trusted, allowed    bool
	}{
		{"cidr", "192.0.2.0/24", "192.0.2.99", true, true},
		{"unmasked", "192.0.2.17/24", "192.0.2.99", true, true},
		{"mapped-prefix", "::ffff:192.0.2.17/120", "192.0.2.99", true, true},
		{"mapped-client", "192.0.2.99", "::ffff:192.0.2.99", true, true},
		{"mapped-entry", "::ffff:192.0.2.99", "192.0.2.99", true, true},
		{"zoned-ip", "fe80::123%eth0", "fe80::123%eth1", true, true},
		{"ipv6-prefix", "2001:db8::123/64", "2001:db8::456", true, true},
		{"outside", "192.0.2.0/24", "198.51.100.1", true, false},
		{"spoofed-forwarded", "192.0.2.0/24", "192.0.2.99", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := testutil.New(t, func(d *httpapi.Deps) {
				if tc.trusted {
					trustedRateProxy(d)
				}
			})
			rateSettings(t, e, func(st map[string]any) {
				st["max"], st["adminBypass"], st["allowList"] = 1, false, []string{tc.entry}
			})
			for i := 0; i < 2; i++ {
				status, reply := e.Upload(t, e.AdminToken, "test.txt", []byte("hello"), map[string]string{"X-Forwarded-For": tc.client})
				if i == 1 && !tc.allowed {
					wantRefusal(t, status, reply, 429, "Too many uploads. Try again in 60 seconds.")
				} else if status != 200 {
					t.Fatalf("upload %d: %d %v", i, status, reply)
				}
			}
		})
	}
}

func TestSplitCountsOnce(t *testing.T) {
	e := splitEnv(t)
	rateSettings(t, e, func(st map[string]any) { st["max"], st["adminBypass"] = 2, false })
	id := startSplit(t, e, e.AdminToken, "split.txt", 10, nil)
	startSplit(t, e, e.AdminToken, "second.txt", 1, nil)
	mustPut(t, e, id, 0, "abcd")
	mustPut(t, e, id, 0, "abcd") // retries also cost nothing
	mustPut(t, e, id, 1, "efgh")
	mustPut(t, e, id, 2, "ij")
	for i := 0; i < 2; i++ {
		if status, reply := complete(t, e, id); status != 200 || served(t, e, reply) != "abcdefghij" {
			t.Fatalf("complete: %d %v", status, reply)
		}
	}
	wantRateLimit(t, rateUpload(t, e, e.Client, e.AdminToken), "Too many uploads. Try again in 60 seconds.", "60")
	status, reply := call(t, e, e.AdminToken, "POST", "/api/uploads", []byte(`{"filename":"third.txt","size":1}`), nil)
	wantRefusal(t, status, reply, 429, "Too many uploads. Try again in 60 seconds.")
	if countUploads(t, e) != 2 {
		t.Fatal("refused split created an upload")
	}
}

func TestRateLimitDisabled(t *testing.T) {
	e := testutil.New(t)
	rateSettings(t, e, func(st map[string]any) { st["max"], st["adminBypass"], st["enabled"] = 1, false, false })
	for i := 0; i < 3; i++ {
		if res := rateUpload(t, e, e.Client, e.AdminToken); res.StatusCode != 200 {
			t.Fatalf("disabled: %d %v", res.StatusCode, decode(t, res))
		}
	}
	// The on/off switch is the upload setting; link guessing remains protected.
	rateSettings(t, e, func(st map[string]any) { st["guessMax"] = 1 })
	wantNotFound(t, e.Get(t, "/i/missing", nil))
	wantRateLimit(t, e.Get(t, "/i/missing", nil), "Too many requests. Try again in 60 seconds.", "60")
}

func TestLinkGuessLimit(t *testing.T) {
	e := testutil.New(t, trustedRateProxy, panelWithIndex("panel"))
	path := upload(t, e, "test.txt", []byte("hello"), nil)
	for i := 0; i < 60; i++ {
		res := e.Get(t, path, nil)
		if res.StatusCode != 200 || readBody(t, res) != "hello" {
			t.Fatalf("real-file hit %d: %d", i, res.StatusCode)
		}
		wantNotFound(t, e.Get(t, fmt.Sprintf("/i/miss%d", i), nil))
	}
	e.Clock.Advance(100 * time.Millisecond)
	wantRateLimit(t, e.Get(t, path, nil), "Too many requests. Try again in 60 seconds.", "60")
	for _, method := range []string{"POST", "PUT", "HEAD"} {
		res := send(t, e.Client, method, e.URL+path, nil, nil)
		if method == "HEAD" {
			if res.StatusCode != 429 || res.Header.Get("Retry-After") != "60" {
				t.Fatalf("HEAD: %d %v", res.StatusCode, res.Header)
			}
		} else {
			wantRateLimit(t, res, "Too many requests. Try again in 60 seconds.", "60")
		}
	}
	// Mapped IPv4 is the same key; another client address has its own budget.
	wantRateLimit(t, e.Get(t, path, map[string]string{"X-Forwarded-For": "::ffff:127.0.0.1"}), "Too many requests. Try again in 60 seconds.", "60")
	if res := e.Get(t, path, map[string]string{"X-Forwarded-For": "192.0.2.2"}); res.StatusCode != 200 {
		t.Fatalf("another IP: %d", res.StatusCode)
	}
	for _, p := range []string{"/files", "/healthz"} {
		if res := e.Get(t, p, nil); res.StatusCode != 200 {
			t.Fatalf("unrelated %s: %d", p, res.StatusCode)
		}
	}
	if res := e.Get(t, "/api/no-such-path", nil); res.StatusCode != 404 {
		t.Fatalf("API: %d", res.StatusCode)
	}
	e.Clock.Advance(59900 * time.Millisecond) // exactly the end of the window
	if res := e.Get(t, path, nil); res.StatusCode != 200 {
		t.Fatalf("after reset: %d", res.StatusCode)
	}
}

func TestLinkGuessOnlyFileRoute404s(t *testing.T) {
	e := testutil.New(t, panelWithIndex("panel"))
	path := upload(t, e, "test.txt", []byte("hello"), nil)
	setRoute(t, e, "/f")
	rateSettings(t, e, func(st map[string]any) { st["guessMax"] = 2 })
	for i := 0; i < 3; i++ {
		wantNotFound(t, e.Get(t, path, nil)) // retired route
		e.Get(t, "/api/no-such-path", nil).Body.Close()
		res := send(t, e.Client, "PUT", e.URL+"/f/missing", nil, nil)
		if res.StatusCode != 405 {
			t.Fatalf("method: %d", res.StatusCode)
		}
	}
	res := send(t, e.Client, "HEAD", e.URL+"/f/missing", nil, nil)
	if res.StatusCode != 404 {
		t.Fatalf("HEAD miss: %d", res.StatusCode)
	}
	// Invalid file paths still produce file-route 404s.
	wantNotFound(t, e.Get(t, "/f/missing/extra", nil))
	wantRateLimit(t, e.Get(t, "/f/", nil), "Too many requests. Try again in 60 seconds.", "60")
}

// /raw/<name> reaches the same names as the file route, so its misses count and it is refused too.
func TestLinkGuessRaw(t *testing.T) {
	e := testutil.New(t)
	path := upload(t, e, "test.txt", []byte("hello"), nil)
	raw := "/raw/" + path[len("/i/"):]
	rateSettings(t, e, func(st map[string]any) { st["guessMax"] = 2 })
	if res := e.Get(t, raw, nil); res.StatusCode != 200 || readBody(t, res) != "hello" {
		t.Fatalf("raw hit: %d", res.StatusCode)
	}
	wantNotFound(t, e.Get(t, "/raw/missing1", nil))
	wantNotFound(t, e.Get(t, "/raw/missing2", nil))
	wantRateLimit(t, e.Get(t, path, nil), "Too many requests. Try again in 60 seconds.", "60")
	wantRateLimit(t, e.Get(t, raw, nil), "Too many requests. Try again in 60 seconds.", "60")
}

// Real links that are gone (expired, out of views, bytes removed by expiry) 404 without
// counting as guesses, so shared fetchers such as Discord's can't trip the limit.
func TestLinkGuessIgnoresRealLinks(t *testing.T) {
	e := testutil.New(t)
	live := upload(t, e, "live.txt", []byte("hello"), nil)
	expired := upload(t, e, "expired.txt", []byte("hello"), nil)
	used := upload(t, e, "used.txt", []byte("hello"), nil)
	gone := upload(t, e, "gone.txt", []byte("hello"), nil)
	ctx := context.Background()
	for _, q := range []struct{ sql, path string }{
		{"UPDATE files SET expires_at = now() - interval '1 hour' WHERE name = $1", expired},
		{"UPDATE files SET max_views = 1, views = 1 WHERE name = $1", used},
	} {
		if _, err := e.Store.Pool.Exec(ctx, q.sql, q.path[len("/i/"):]); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(e.Storage.FilePath(gone[len("/i/"):])); err != nil {
		t.Fatal(err)
	}
	rateSettings(t, e, func(st map[string]any) { st["guessMax"] = 2 })
	for range 3 {
		for _, p := range []string{expired, used, gone} {
			wantNotFound(t, e.Get(t, p, nil))
			wantNotFound(t, e.Get(t, "/raw/"+p[len("/i/"):], nil))
		}
	}
	if res := e.Get(t, live, nil); res.StatusCode != 200 {
		t.Fatalf("real links counted as misses: %d", res.StatusCode)
	}
	wantNotFound(t, e.Get(t, "/i/missing1", nil))
	wantNotFound(t, e.Get(t, "/raw/missing2", nil))
	wantRateLimit(t, e.Get(t, live, nil), "Too many requests. Try again in 60 seconds.", "60")
}

func TestRateLimitLiveChange(t *testing.T) {
	e := testutil.New(t)
	rateSettings(t, e, func(st map[string]any) { st["max"], st["adminBypass"] = 2, false })
	if res := rateUpload(t, e, e.Client, e.AdminToken); res.StatusCode != 200 {
		t.Fatalf("initial upload: %d", res.StatusCode)
	}
	rateSettings(t, e, func(st map[string]any) { st["max"] = 1 })
	wantRateLimit(t, rateUpload(t, e, e.Client, e.AdminToken), "Too many uploads. Try again in 60 seconds.", "60")
	rateSettings(t, e, func(st map[string]any) { st["enabled"] = false })
	if res := rateUpload(t, e, e.Client, e.AdminToken); res.StatusCode != 200 {
		t.Fatalf("disabled live: %d", res.StatusCode)
	}
	rateSettings(t, e, func(st map[string]any) { st["enabled"], st["windowSeconds"] = true, 1 })
	e.Clock.Advance(2 * time.Second)
	if res := rateUpload(t, e, e.Client, e.AdminToken); res.StatusCode != 200 {
		t.Fatalf("shorter window: %d", res.StatusCode)
	}
	wantRateLimit(t, rateUpload(t, e, e.Client, e.AdminToken), "Too many uploads. Try again in 1 seconds.", "1")
	wantNotFound(t, e.Get(t, "/i/missing", nil))
	rateSettings(t, e, func(st map[string]any) { st["guessMax"] = 1 })
	wantRateLimit(t, e.Get(t, "/i/missing", nil), "Too many requests. Try again in 60 seconds.", "60")
	c := e.Login(t, "admin", "admin-password")
	in := readServerSettings(t, c, e.URL)
	in["route"] = "/f"
	adminRequest(t, c, "PUT", e.URL+"/api/admin/settings", settingsBody(t, in), 204)
	wantNotFound(t, e.Get(t, "/i/missing", nil))
	wantRateLimit(t, e.Get(t, "/f/missing", nil), "Too many requests. Try again in 60 seconds.", "60")
}
