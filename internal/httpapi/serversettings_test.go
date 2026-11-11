package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
)

func defaultServerSettings() map[string]any {
	return map[string]any{
		"linkBaseUrl": "https://i.tagged.icu", "route": "/i", "randomLength": float64(8),
		"assumeMime": true, "stripGps": false, "disabledExt": []any{},
		"maxUploadBytes": float64(10737418240), "defaultExpiration": "", "nameFormat": "random",
		"datePattern": "YYYY-MM-DD_HH-mm-ss", "wordCount": float64(2), "wordSeparator": "-", "convert": "png",
		"rateLimit": map[string]any{"enabled": true, "adminBypass": true, "max": float64(10),
			"windowSeconds": float64(60), "guessMax": float64(60), "allowList": []any{}},
	}
}

func settingsBody(t *testing.T, settings map[string]any) string {
	t.Helper()
	b, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func readServerSettings(t *testing.T, c *http.Client, base string) map[string]any {
	t.Helper()
	return decode(t, adminRequest(t, c, "GET", base+"/api/admin/settings", "", 200))
}

func TestServerSettingsDefaults(t *testing.T) {
	e := testutil.New(t)
	c := e.Login(t, "admin", "admin-password")
	// Missing keys, including the legacy size key, must use the specified defaults.
	if _, err := e.Store.Pool.Exec(context.Background(), "DELETE FROM settings WHERE key <> 'link_base_url' AND key <> 'secret'"); err != nil {
		t.Fatal(err)
	}
	if got, want := readServerSettings(t, c, e.URL), defaultServerSettings(); !reflect.DeepEqual(got, want) {
		t.Fatalf("settings = %#v, want %#v", got, want)
	}
}

func TestServerSettingsRoundTrip(t *testing.T) {
	e := testutil.New(t)
	c := e.Login(t, "admin", "admin-password")
	want := defaultServerSettings()
	want["linkBaseUrl"], want["route"], want["randomLength"] = "https://files.example", "/files", float64(32)
	want["assumeMime"], want["stripGps"] = false, true
	want["disabledExt"], want["maxUploadBytes"] = []any{"exe", ".BAT"}, float64(1234)
	want["defaultExpiration"], want["nameFormat"], want["datePattern"] = "30d", "gfycat", "YYYY.MM.DD_HHmmss"
	want["wordCount"], want["wordSeparator"], want["convert"] = float64(5), ".", "webp"
	want["rateLimit"] = map[string]any{"enabled": false, "adminBypass": false, "max": float64(25),
		"windowSeconds": float64(120), "guessMax": float64(100),
		"allowList": []any{"192.0.2.1", "2001:db8::1", "198.51.100.0/24", "2001:db8::/32"}}
	// Prime the cache before updating it.
	readServerSettings(t, c, e.URL)
	adminRequest(t, c, "PUT", e.URL+"/api/admin/settings", settingsBody(t, want), 204)
	if got := readServerSettings(t, c, e.URL); !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip = %#v, want %#v", got, want)
	}
	// A new server must read the saved settings rather than process-local state.
	restarted := httptest.NewTLSServer(httpapi.New(httpapi.Deps{Store: e.Store, Storage: e.Storage}))
	defer restarted.Close()
	if got := readServerSettings(t, c, restarted.URL); !reflect.DeepEqual(got, want) {
		t.Fatalf("persisted = %#v, want %#v", got, want)
	}
}

func TestServerSettingsValidation(t *testing.T) {
	e := testutil.New(t)
	c := e.Login(t, "admin", "admin-password")
	before := readServerSettings(t, c, e.URL)
	storedBefore, err := e.Store.ServerSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		field string
		value any
	}{
		{"randomLength", 3}, {"randomLength", 33}, {"wordCount", 0}, {"wordCount", 6},
		{"wordSeparator", "x"}, {"datePattern", "YYYY/MM/DD"}, {"datePattern", ""},
		{"convert", "jxl"}, {"nameFormat", "uuid"}, {"route", "/UPPER"}, {"route", "/"},
		{"route", "/" + strings.Repeat("a", 33)}, {"defaultExpiration", "nonsense"},
		{"defaultExpiration", "0s"}, {"maxUploadBytes", 0}, {"rateLimit.windowSeconds", 0},
		{"rateLimit.max", 0}, {"rateLimit.guessMax", 0}, {"rateLimit.allowList", []string{"nope"}},
		{"disabledExt", []string{"../exe"}},
	} {
		t.Run(tc.field+"="+settingsBody(t, map[string]any{"value": tc.value}), func(t *testing.T) {
			in := defaultServerSettings()
			in["linkBaseUrl"] = "https://must-not-save.example"
			if field, ok := strings.CutPrefix(tc.field, "rateLimit."); ok {
				in["rateLimit"].(map[string]any)[field] = tc.value
			} else {
				in[tc.field] = tc.value
			}
			res := adminRequest(t, c, "PUT", e.URL+"/api/admin/settings", settingsBody(t, in), 400)
			if msg, ok := decode(t, res)["error"].(string); !ok || msg == "" {
				t.Fatal("missing validation error")
			}
			if got := readServerSettings(t, c, e.URL); !reflect.DeepEqual(got, before) {
				t.Fatalf("invalid settings saved: %#v", got)
			}
			if got, err := e.Store.ServerSettings(context.Background()); err != nil || !reflect.DeepEqual(got, storedBefore) {
				t.Fatalf("invalid settings persisted: %#v, %v", got, err)
			}
			if base, err := e.Store.Setting(context.Background(), "link_base_url"); err != nil || base != before["linkBaseUrl"] {
				t.Fatalf("invalid base URL persisted: %s, %v", base, err)
			}
		})
	}
}

func TestServerSettingsLive(t *testing.T) {
	e := testutil.New(t)
	c := e.Login(t, "admin", "admin-password")
	if status, _ := e.Upload(t, e.AdminToken, "before.txt", []byte("123456"), nil); status != 200 {
		t.Fatalf("initial upload: %d", status)
	}
	in := defaultServerSettings()
	in["maxUploadBytes"] = float64(5)
	adminRequest(t, c, "PUT", e.URL+"/api/admin/settings", settingsBody(t, in), 204)
	if status, reply := e.Upload(t, e.AdminToken, "after.txt", []byte("123456"), nil); status != 413 {
		t.Fatalf("live limit: %d %v", status, reply)
	}
	adminRequest(t, c, "POST", e.URL+"/api/uploads", `{"filename":"split.txt","size":6}`, 413)
	me := decode(t, adminRequest(t, c, "GET", e.URL+"/api/me", "", 200))
	if me["maxUploadBytes"] != float64(5) {
		t.Fatalf("me limit: %v", me)
	}
}

func TestServerSettingsAdminOnly(t *testing.T) {
	e := testutil.New(t)
	e.NewUser(t, "plain")
	c := e.Login(t, "plain", "plain-password")
	for _, method := range []string{"GET", "PUT"} {
		adminRequest(t, e.Client, method, e.URL+"/api/admin/settings", "{}", 401)
		adminRequest(t, c, method, e.URL+"/api/admin/settings", "{}", 403)
	}
}

func TestServerSettingsRequestSnapshot(t *testing.T) {
	e := testutil.New(t)
	h := httpapi.New(httpapi.Deps{Store: e.Store, Storage: e.Storage})
	admin, err := e.Store.UserByName(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	token, err := e.Store.CreateSession(context.Background(), admin.ID, e.Clock.Now(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	multipartWriter := multipart.NewWriter(writer)
	req := httptest.NewRequest("POST", "/api/upload", reader)
	req.Header.Set("Content-Type", multipartWriter.FormDataContentType())
	req.Header.Set("Authorization", e.AdminToken)
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); h.ServeHTTP(w, req) }()
	// The in-process pipe blocks until the handler reads the multipart headers,
	// after it has taken its snapshot but before any file content arrives.
	part, err := multipartWriter.CreateFormFile("file", "inflight.txt")
	if err != nil {
		t.Fatal(err)
	}
	in := defaultServerSettings()
	in["maxUploadBytes"] = float64(5)
	put := httptest.NewRequest("PUT", "/api/admin/settings", strings.NewReader(settingsBody(t, in)))
	put.AddCookie(&http.Cookie{Name: "vectr_session", Value: token})
	put.Header.Set("X-Requested-With", "vectr")
	updated := httptest.NewRecorder()
	h.ServeHTTP(updated, put)
	if updated.Code != 204 {
		t.Fatalf("update: %d %s", updated.Code, updated.Body.String())
	}
	if _, err := part.Write([]byte("123456")); err != nil {
		t.Fatal(err)
	}
	if err := multipartWriter.Close(); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	<-done
	if w.Code != 200 {
		t.Fatalf("in-flight upload changed limit: %d %s", w.Code, w.Body.String())
	}
	next := httptest.NewRequest("POST", "/api/uploads", strings.NewReader(`{"filename":"next.txt","size":6}`))
	next.Header.Set("Authorization", e.AdminToken)
	refused := httptest.NewRecorder()
	h.ServeHTTP(refused, next)
	if refused.Code != 413 {
		t.Fatalf("next request kept stale settings: %d %s", refused.Code, refused.Body.String())
	}
}

func TestServerSettingsReadFailureRecovers(t *testing.T) {
	e := testutil.New(t, func(d *httpapi.Deps) { d.Logger = log.New(io.Discard, "", 0) })
	c := e.Login(t, "admin", "admin-password")
	if err := e.Store.SetSetting(context.Background(), "server_settings", "invalid JSON"); err != nil {
		t.Fatal(err)
	}
	adminRequest(t, c, "GET", e.URL+"/api/admin/settings", "", 500)
	adminRequest(t, c, "GET", e.URL+"/api/me", "", 500)
	adminRequest(t, c, "POST", e.URL+"/api/uploads", `{"filename":"x.txt","size":1}`, 500)
	if status, _ := e.Upload(t, e.AdminToken, "x.txt", []byte("x"), nil); status != 500 {
		t.Fatalf("settings failure upload: %d", status)
	}
	if err := e.Store.SetServerSettings(context.Background(), store.DefaultServerSettings()); err != nil {
		t.Fatal(err)
	}
	if got := readServerSettings(t, c, e.URL); !reflect.DeepEqual(got, defaultServerSettings()) {
		t.Fatalf("failed read was cached: %v", got)
	}
}

func TestServerSettingsPartialUpdatePreservesFields(t *testing.T) {
	e := testutil.New(t)
	c := e.Login(t, "admin", "admin-password")
	in := defaultServerSettings()
	in["assumeMime"], in["stripGps"], in["wordSeparator"] = false, true, ""
	in["rateLimit"].(map[string]any)["adminBypass"] = false
	adminRequest(t, c, "PUT", e.URL+"/api/admin/settings", settingsBody(t, in), 204)
	adminRequest(t, c, "PUT", e.URL+"/api/admin/settings", `{"linkBaseUrl":"https://x.example","maxUploadBytes":8}`, 204)
	in["linkBaseUrl"], in["maxUploadBytes"] = "https://x.example", float64(8)
	if got := readServerSettings(t, c, e.URL); !reflect.DeepEqual(got, in) {
		t.Fatalf("legacy panel update reset fields: %v", got)
	}
	adminRequest(t, c, "PUT", e.URL+"/api/admin/settings", `{"linkBaseUrl":"https://x.example","rateLimit":{"max":20}}`, 204)
	in["rateLimit"].(map[string]any)["max"] = float64(20)
	if got := readServerSettings(t, c, e.URL); !reflect.DeepEqual(got, in) {
		t.Fatalf("partial nested update reset fields: %v", got)
	}
}

func TestServerSettingsConcurrentSnapshots(t *testing.T) {
	e := testutil.New(t)
	c := e.Login(t, "admin", "admin-password")
	in := defaultServerSettings()
	in["randomLength"], in["maxUploadBytes"] = float64(4), float64(5)
	adminRequest(t, c, "PUT", e.URL+"/api/admin/settings", settingsBody(t, in), 204)
	results := make(chan error, 3)
	for range 3 {
		go func() {
			for range 20 {
				res, err := c.Get(e.URL + "/api/admin/settings")
				if err != nil {
					results <- err
					return
				}
				var got map[string]any
				err = json.NewDecoder(res.Body).Decode(&got)
				res.Body.Close()
				if err != nil || res.StatusCode != 200 {
					results <- fmt.Errorf("read: %d %v", res.StatusCode, err)
					return
				}
				if !(got["randomLength"] == float64(4) && got["maxUploadBytes"] == float64(5)) &&
					!(got["randomLength"] == float64(32) && got["maxUploadBytes"] == float64(10)) {
					results <- fmt.Errorf("mixed snapshot: %v", got)
					return
				}
			}
			results <- nil
		}()
	}
	for i := range 20 {
		if i%2 == 0 {
			in["randomLength"], in["maxUploadBytes"] = float64(32), float64(10)
		} else {
			in["randomLength"], in["maxUploadBytes"] = float64(4), float64(5)
		}
		adminRequest(t, c, "PUT", e.URL+"/api/admin/settings", settingsBody(t, in), 204)
	}
	for range 3 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
}

func TestServerSettingsStoredPartialDefaults(t *testing.T) {
	e := testutil.New(t)
	if err := e.Store.SetSetting(context.Background(), "server_settings", `{"assumeMime":false,"rateLimit":{"enabled":false}}`); err != nil {
		t.Fatal(err)
	}
	got, err := e.Store.ServerSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := store.DefaultServerSettings()
	want.AssumeMime, want.RateLimit.Enabled = false, false
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("partial defaults: %#v, want %#v", got, want)
	}
}
