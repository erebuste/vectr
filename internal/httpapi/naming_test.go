package httpapi_test

import (
	"regexp"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/testutil"
)

func uploadNamed(t *testing.T, env *testutil.Env, filename, format string) string {
	t.Helper()
	status, reply := env.Upload(t, env.AdminToken, filename, []byte("hello"), map[string]string{"X-Vectr-Name-Format": format})
	if status != 200 {
		t.Fatalf("upload %q as %s: %d %v", filename, format, status, reply)
	}
	return nameOf(t, reply)
}

func TestRandomLengthSetting(t *testing.T) {
	env := testutil.New(t)
	if n := uploadNamed(t, env, "a.txt", "random"); !regexp.MustCompile(`^[A-Za-z0-9]{8}\.txt$`).MatchString(n) {
		t.Fatalf("default length: %q", n)
	}
	c := env.Login(t, "admin", "admin-password")
	in := defaultServerSettings()
	in["randomLength"] = float64(32)
	adminRequest(t, c, "PUT", env.URL+"/api/admin/settings", settingsBody(t, in), 204)
	if n := uploadNamed(t, env, "a.txt", "random"); !regexp.MustCompile(`^[A-Za-z0-9]{32}\.txt$`).MatchString(n) {
		t.Fatalf("length 32: %q", n)
	}
}

func TestUploadFilenameClash(t *testing.T) {
	env := testutil.New(t)
	if n := uploadNamed(t, env, "My Trip.mp4", "filename"); n != "My-Trip.mp4" {
		t.Fatalf("first: %q", n)
	}
	if n := uploadNamed(t, env, "My Trip.mp4", "filename"); !regexp.MustCompile(`^My-Trip-[A-Za-z0-9]{4}\.mp4$`).MatchString(n) {
		t.Fatalf("clash: %q", n)
	}
}

func TestUploadDateClash(t *testing.T) {
	env := testutil.New(t) // the clock stands still, so both uploads get the same second
	want := env.Clock.Now().In(time.Local).Format("2006-01-02_15-04-05")
	if n := uploadNamed(t, env, "shot.png", "date"); n != want+".png" {
		t.Fatalf("first: %q, want %q", n, want+".png")
	}
	if n := uploadNamed(t, env, "shot.png", "date"); !regexp.MustCompile(`^` + want + `-[A-Za-z0-9]{4}\.png$`).MatchString(n) {
		t.Fatalf("clash: %q", n)
	}
}

func TestUploadNonEnglishFallsBack(t *testing.T) {
	env := testutil.New(t)
	if n := uploadNamed(t, env, "снимок.png", "filename"); !regexp.MustCompile(`^[A-Za-z0-9]{8}\.png$`).MatchString(n) {
		t.Fatalf("got %q", n)
	}
}

func TestUploadGfycatName(t *testing.T) {
	env := testutil.New(t)
	if n := uploadNamed(t, env, "shot.png", "gfycat"); !regexp.MustCompile(`^[a-z]+-[a-z]+-[a-z]+\.png$`).MatchString(n) {
		t.Fatalf("got %q", n)
	}
}
