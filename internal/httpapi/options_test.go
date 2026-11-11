package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/testutil"
)

func setUploadDefaults(t *testing.T, e *testutil.Env, c *http.Client, body string) {
	t.Helper()
	adminRequest(t, c, "PUT", e.URL+"/api/me/upload-defaults", body, 204)
}

func setDefaultExpiration(t *testing.T, e *testutil.Env, c *http.Client, d string) {
	t.Helper()
	s := defaultServerSettings()
	s["defaultExpiration"] = d
	adminRequest(t, c, "PUT", e.URL+"/api/admin/settings", settingsBody(t, s), 204)
}

// storedOptions is the JSON a split upload saved at creation.
func storedOptions(t *testing.T, e *testutil.Env, id string) map[string]any {
	t.Helper()
	u, err := e.Store.UploadByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(u.Options, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// sessionSplit starts a split upload from the panel (session, no option headers).
func sessionSplit(t *testing.T, e *testutil.Env, c *http.Client) string {
	t.Helper()
	res := adminRequest(t, c, "POST", e.URL+"/api/uploads", `{"filename":"a.txt","size":4}`, 201)
	return decode(t, res)["id"].(string)
}

func TestResolveManualVsApp(t *testing.T) {
	e := splitEnv(t)
	a := e.Login(t, "admin", "admin-password")
	setUploadDefaults(t, e, a, `{"app":{"nameFormat":"date","convert":"off","keepName":true},"manual":{"nameFormat":"gfycat","convert":"jpg"}}`)
	app := storedOptions(t, e, startSplit(t, e, e.AdminToken, "a.txt", 4, nil))
	if app["nameFormat"] != "date" || app["convert"] != "off" || app["keepName"] != true {
		t.Fatalf("token upload used %v, want the App defaults", app)
	}
	manual := storedOptions(t, e, sessionSplit(t, e, a))
	if manual["nameFormat"] != "gfycat" || manual["convert"] != "jpg" || manual["keepName"] != nil {
		t.Fatalf("session upload used %v, want the Manual defaults", manual)
	}
	// Single-request uploads succeed both ways with defaults set.
	if status, reply := e.Upload(t, e.AdminToken, "x.txt", []byte("hello"), nil); status != 200 {
		t.Fatalf("token upload: %d %v", status, reply)
	}
	if status, reply := sessionUpload(t, e, a, nil); status != 200 {
		t.Fatalf("session upload: %d %v", status, reply)
	}
}

func TestResolveDomainOrder(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	for _, o := range []string{"https://user.example", "https://uploader.example", "https://header.example"} {
		addDomain(t, e, a, o)
	}
	chooseDomain(t, e, a, "https://user.example")
	_, token := createUploader(t, e, a, `{"name":"Laptop","settings":{"domain":"https://uploader.example"}}`)
	for _, c := range []struct {
		token   string
		headers map[string]string
		want    string
	}{
		{e.AdminToken, nil, "https://user.example/i/"},
		{token, nil, "https://uploader.example/i/"},
		{token, map[string]string{"X-Vectr-Domain": "https://header.example"}, "https://header.example/i/"},
	} {
		status, reply := e.Upload(t, c.token, "x.txt", []byte("hello"), c.headers)
		if status != 200 || !strings.HasPrefix(reply["url"].(string), c.want) {
			t.Fatalf("want %s: %d %v", c.want, status, reply)
		}
	}
	// An uploader whose domain was removed falls back to the primary (spec §8).
	adminRequest(t, a, "DELETE", e.URL+"/api/admin/domains/"+url.PathEscape("https://uploader.example"), "", 204)
	status, reply := e.Upload(t, token, "x.txt", []byte("hello"), nil)
	if status != 200 || !strings.HasPrefix(reply["url"].(string), "https://i.tagged.icu/i/") {
		t.Fatalf("removed uploader domain: %d %v", status, reply)
	}
}

func TestDefaultExpirationApplied(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	// No default expiration: a plain ShareX upload never expires (today's behaviour).
	_, reply := e.Upload(t, e.AdminToken, "x.txt", []byte("hello"), nil)
	if f := fileRow(t, e, nameOf(t, reply)); f.ExpiresAt != nil {
		t.Fatalf("expires %v without a default", f.ExpiresAt)
	}
	setDefaultExpiration(t, e, a, "7d")
	now := e.Clock.Now()
	_, reply = e.Upload(t, e.AdminToken, "x.txt", []byte("hello"), nil)
	if f := fileRow(t, e, nameOf(t, reply)); f.ExpiresAt == nil || !f.ExpiresAt.Equal(now.Add(7*24*time.Hour)) {
		t.Fatalf("token upload expires %v", f.ExpiresAt)
	}
	_, reply = sessionUpload(t, e, a, nil)
	if f := fileRow(t, e, nameOf(t, reply)); f.ExpiresAt == nil || !f.ExpiresAt.Equal(now.Add(7*24*time.Hour)) {
		t.Fatalf("session upload expires %v", f.ExpiresAt)
	}
	// The upload's own expiry wins over the default.
	_, reply = e.Upload(t, e.AdminToken, "x.txt", []byte("hello"), map[string]string{"X-Vectr-Expires": "1h"})
	if f := fileRow(t, e, nameOf(t, reply)); f.ExpiresAt == nil || !f.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("own expiry %v", f.ExpiresAt)
	}
}

func TestExpiresNeverOverridesDefault(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	setDefaultExpiration(t, e, a, "7d")
	_, reply := e.Upload(t, e.AdminToken, "x.txt", []byte("hello"), map[string]string{"X-Vectr-Expires": "never"})
	if f := fileRow(t, e, nameOf(t, reply)); f.ExpiresAt != nil {
		t.Fatalf("header never: expires %v", f.ExpiresAt)
	}
	_, token := createUploader(t, e, a, `{"name":"Forever","settings":{"expires":"never"}}`)
	_, reply = e.Upload(t, token, "x.txt", []byte("hello"), nil)
	if f := fileRow(t, e, nameOf(t, reply)); f.ExpiresAt != nil {
		t.Fatalf("uploader never: expires %v", f.ExpiresAt)
	}
}

func TestBadOptionHeaders(t *testing.T) {
	e := splitEnv(t)
	for _, c := range []struct{ header, value, msg string }{
		{"X-Vectr-Name-Format", "uuid", "X-Vectr-Name-Format is not valid."},
		{"X-Vectr-Convert", "jxl", "X-Vectr-Convert is not valid."},
		{"X-Vectr-Keep-Name", "yes", "X-Vectr-Keep-Name is not valid."},
		{"X-Vectr-Domain", "https://unlisted.example", "X-Vectr-Domain is not valid."},
		{"X-Vectr-Expires", "forever", "X-Vectr-Expires is not a valid duration."},
		// Sent but empty is refused, not treated as absent.
		{"X-Vectr-Name-Format", "", "X-Vectr-Name-Format is not valid."},
		{"X-Vectr-Convert", "", "X-Vectr-Convert is not valid."},
		{"X-Vectr-Keep-Name", "", "X-Vectr-Keep-Name is not valid."},
		{"X-Vectr-Domain", "", "X-Vectr-Domain is not valid."},
	} {
		h := map[string]string{c.header: c.value}
		status, reply := e.Upload(t, e.AdminToken, "x.txt", []byte("hello"), h)
		wantRefusal(t, status, reply, 400, c.msg)
		status, reply = call(t, e, e.AdminToken, "POST", "/api/uploads", []byte(`{"filename":"x.txt","size":4}`), h)
		wantRefusal(t, status, reply, 400, c.msg)
	}
	if n := countFiles(t, e); n != 0 {
		t.Fatalf("%d files stored", n)
	}
	// Every good value is accepted.
	status, reply := e.Upload(t, e.AdminToken, "x.txt", []byte("hello"), map[string]string{"X-Vectr-Name-Format": "filename",
		"X-Vectr-Convert": "webp", "X-Vectr-Keep-Name": "on", "X-Vectr-Domain": "https://i.tagged.icu", "X-Vectr-Expires": "never"})
	if status != 200 {
		t.Fatalf("good headers: %d %v", status, reply)
	}
}

func TestSplitUploadCapturesOptions(t *testing.T) {
	e := splitEnv(t)
	a := e.Login(t, "admin", "admin-password")
	up, token := createUploader(t, e, a, `{"name":"Laptop","settings":{"expires":"1h","maxViews":2,"password":"uploader-pw"}}`)
	setUploadDefaults(t, e, a, `{"app":{"nameFormat":"date"},"manual":{}}`)
	now := e.Clock.Now()
	id := startSplit(t, e, token, "a.txt", 4, nil)
	if opts := storedOptions(t, e, id); opts["nameFormat"] != "date" {
		t.Fatalf("stored %v", opts)
	}
	// Change everything between create and complete: the created values must be used.
	adminRequest(t, a, "PATCH", e.URL+"/api/me/uploaders/"+jsonNumber(up.ID),
		`{"settings":{"expires":"never","maxViews":9,"password":""}}`, 200)
	setUploadDefaults(t, e, a, `{"app":{"nameFormat":"gfycat"},"manual":{}}`)
	setDefaultExpiration(t, e, a, "30d")
	if status, reply := call(t, e, token, "PUT", "/api/uploads/"+id+"/0", []byte("test"), nil); status != 204 {
		t.Fatalf("put: %d %v", status, reply)
	}
	status, reply := call(t, e, token, "POST", "/api/uploads/"+id+"/complete", nil, nil)
	if status != 200 {
		t.Fatalf("complete: %d %v", status, reply)
	}
	f := fileRow(t, e, nameOf(t, reply))
	if f.ExpiresAt == nil || !f.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Errorf("expires %v", f.ExpiresAt)
	}
	if f.MaxViews == nil || *f.MaxViews != 2 {
		t.Errorf("max views %v", f.MaxViews)
	}
	if f.PasswordHash == nil {
		t.Errorf("password removed")
	}
	if opts := storedOptions(t, e, id); opts["nameFormat"] != "date" {
		t.Errorf("stored %v", opts)
	}
}

// A body that is not exactly one known JSON object is refused and changes nothing.
func TestUploadDefaultsRejectsExtraData(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	setUploadDefaults(t, e, a, `{"app":{"nameFormat":"date"},"manual":{"convert":"jpg"}}`)
	for _, bad := range []string{
		`{}garbage`,
		`{"app":{},"manual":{}}{"app":{},"manual":{}}`,
		`{"app":{},"manual":{},"extra":1}`,
		`{"app":{"nameFormat":"random","bogus":true},"manual":{}}`,
		`null`,
	} {
		res := adminRequest(t, a, "PUT", e.URL+"/api/me/upload-defaults", bad, 400)
		if m := decode(t, res); m["error"] != "Those upload defaults are not valid." {
			t.Fatalf("%s: %v", bad, m)
		}
	}
	got := decode(t, adminRequest(t, a, "GET", e.URL+"/api/me/upload-defaults", "", 200))
	if b := mustJSON(got); b != `{"app":{"nameFormat":"date"},"manual":{"convert":"jpg"}}` {
		t.Fatalf("defaults changed by a refused body: %s", b)
	}
}

func jsonNumber(n int64) string { return mustJSON(n) }

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestUploadDefaultsRoutes(t *testing.T) {
	e := testutil.New(t)
	a := e.Login(t, "admin", "admin-password")
	got := decode(t, adminRequest(t, a, "GET", e.URL+"/api/me/upload-defaults", "", 200))
	if b, _ := json.Marshal(got); string(b) != `{"app":{},"manual":{}}` {
		t.Fatalf("initial %s", b)
	}
	body := `{"app":{"nameFormat":"date","convert":"off","keepName":false},"manual":{"nameFormat":"filename","convert":"webp","keepName":true}}`
	setUploadDefaults(t, e, a, body)
	got = decode(t, adminRequest(t, a, "GET", e.URL+"/api/me/upload-defaults", "", 200))
	var want map[string]any
	json.Unmarshal([]byte(body), &want)
	if b, w := mustJSON(got), mustJSON(want); b != w {
		t.Fatalf("round trip %s, want %s", b, w)
	}
	// Another user's defaults are their own.
	e.NewUser(t, "plain")
	p := e.Login(t, "plain", "plain-password")
	got = decode(t, adminRequest(t, p, "GET", e.URL+"/api/me/upload-defaults", "", 200))
	if b, _ := json.Marshal(got); string(b) != `{"app":{},"manual":{}}` {
		t.Fatalf("other user %s", b)
	}
	for _, bad := range []string{`{"app":{"nameFormat":"uuid"}}`, `{"manual":{"convert":"jxl"}}`, `{"app":{"keepName":"yes"}}`, `not json`} {
		res := adminRequest(t, a, "PUT", e.URL+"/api/me/upload-defaults", bad, 400)
		if m := decode(t, res); m["error"] != "Those upload defaults are not valid." {
			t.Fatalf("%s: %v", bad, m)
		}
	}
	// "Server default" is clearing a field.
	setUploadDefaults(t, e, a, `{"app":{},"manual":{}}`)
	got = decode(t, adminRequest(t, a, "GET", e.URL+"/api/me/upload-defaults", "", 200))
	if b, _ := json.Marshal(got); string(b) != `{"app":{},"manual":{}}` {
		t.Fatalf("cleared %s", b)
	}
	adminRequest(t, e.Client, "GET", e.URL+"/api/me/upload-defaults", "", 401)
	noXHR := &http.Client{Jar: a.Jar, Transport: e.Client.Transport}
	req, _ := http.NewRequest("PUT", e.URL+"/api/me/upload-defaults", strings.NewReader(`{"app":{},"manual":{}}`))
	res, err := noXHR.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("PUT without X-Requested-With: %d", res.StatusCode)
	}
}
