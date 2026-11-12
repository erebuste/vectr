package httpapi_test

import (
	"context"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/store"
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

func TestDatePatternRules(t *testing.T) {
	env := testutil.New(t)
	c := env.Login(t, "admin", "admin-password")
	for pattern, msg := range map[string]string{
		".":                              "Date pattern must contain at least one of YYYY, MM, DD, HH, mm or ss.",
		"..":                             "Date pattern must contain at least one of YYYY, MM, DD, HH, mm or ss.",
		"x":                              "Date pattern must contain at least one of YYYY, MM, DD, HH, mm or ss.",
		".YYYY":                          "Date pattern must not start or end with a dot.",
		"YYYY.":                          "Date pattern must not start or end with a dot.",
		strings.Repeat("YYYY", 16) + "x": "Date pattern must be at most 64 characters.",
	} {
		in := defaultServerSettings()
		in["datePattern"] = pattern
		res := adminRequest(t, c, "PUT", env.URL+"/api/admin/settings", settingsBody(t, in), 400)
		if got := decode(t, res)["error"]; got != msg {
			t.Errorf("pattern %q: %v, want %q", pattern, got, msg)
		}
	}
	in := defaultServerSettings()
	in["datePattern"] = strings.Repeat("YYYY", 16) // 64 characters is allowed
	adminRequest(t, c, "PUT", env.URL+"/api/admin/settings", settingsBody(t, in), 204)
	want := strings.Repeat(env.Clock.Now().In(time.Local).Format("2006"), 16)
	if n := uploadNamed(t, env, "notes", "date"); n != want {
		t.Fatalf("extensionless date upload: %q, want %q", n, want)
	}
}

// takenRow stores a file named name with bytes "old", as an earlier upload would have.
func takenRow(t *testing.T, env *testutil.Env, name string) {
	t.Helper()
	admin, _ := env.Store.UserByName(context.Background(), "admin")
	if _, err := env.Store.InsertFile(context.Background(), store.NewFile{UserID: admin.ID, Name: name,
		OriginalName: "old.png", Mime: "image/png", Kind: "image", Size: 3}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(env.Storage.FilePath(name), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUploadSucceedsOnTenthTry(t *testing.T) {
	var calls atomic.Int32
	env := testutil.New(t, func(d *httpapi.Deps) {
		d.NewName = func() string {
			if calls.Add(1) < 10 {
				return "taken"
			}
			return "fresh"
		}
	})
	takenRow(t, env, "taken.png")
	if n := uploadNamed(t, env, "shot.png", "random"); n != "fresh.png" || calls.Load() != 10 {
		t.Fatalf("got %q after %d tries", n, calls.Load())
	}
}

func TestUploadFailsAfterTenClashes(t *testing.T) {
	var calls atomic.Int32
	env := testutil.New(t, func(d *httpapi.Deps) {
		d.NewName = func() string { calls.Add(1); return "taken" }
	})
	takenRow(t, env, "taken.png")
	status, reply := env.Upload(t, env.AdminToken, "shot.png", pngBytes, nil)
	wantRefusal(t, status, reply, 500, "The file could not be saved.")
	if calls.Load() != 10 {
		t.Fatalf("%d tries, want 10", calls.Load())
	}
	if b, _ := os.ReadFile(env.Storage.FilePath("taken.png")); string(b) != "old" {
		t.Fatalf("existing file now %q", b)
	}
	if countFiles(t, env) != 1 {
		t.Fatal("a row was written")
	}
	assertTmpEmpty(t, env)
}

// A candidate that is not a safe file name (here from the test seam) falls back to random.
func TestUploadUnsafeCandidateFallsBack(t *testing.T) {
	for _, bad := range []string{"..", ".", "a/b", `a\b`, strings.Repeat("a", 201)} {
		env := testutil.New(t, func(d *httpapi.Deps) { d.NewName = func() string { return bad } })
		if n := uploadNamed(t, env, "notes", "random"); !regexp.MustCompile(`^[A-Za-z0-9]{8}$`).MatchString(n) {
			t.Fatalf("candidate %q: got %q", bad, n)
		}
	}
}

// Split uploads started before name formats existed have no nameFormat in their options.
func TestSplitUploadLegacyNameFormat(t *testing.T) {
	env := splitEnv(t)
	id := startSplit(t, env, env.AdminToken, "big.txt", 2, map[string]string{"X-Vectr-Name-Format": "filename"})
	if _, err := env.Store.Pool.Exec(context.Background(), "UPDATE uploads SET options = options - 'nameFormat'"); err != nil {
		t.Fatal(err)
	}
	mustPut(t, env, id, 0, "ab")
	status, reply := complete(t, env, id)
	if status != 200 || !regexp.MustCompile(`^[A-Za-z0-9]{8}\.txt$`).MatchString(nameOf(t, reply)) {
		t.Fatalf("complete: %d %v", status, reply)
	}
}

// Gfycat picks again a few times, then takes the date/file-name clash rule instead of failing.
func TestUploadGfycatClashFallsBack(t *testing.T) {
	var calls atomic.Int32
	env := testutil.New(t, func(d *httpapi.Deps) {
		d.NewName = func() string { calls.Add(1); return "taken" }
	})
	takenRow(t, env, "taken.png")
	if n := uploadNamed(t, env, "shot.png", "gfycat"); !regexp.MustCompile(`^taken-[A-Za-z0-9]{4}\.png$`).MatchString(n) {
		t.Fatalf("got %q after %d picks", n, calls.Load())
	}
}

func TestUploadGfycatName(t *testing.T) {
	env := testutil.New(t)
	if n := uploadNamed(t, env, "shot.png", "gfycat"); !regexp.MustCompile(`^[a-z]+-[a-z]+-[a-z]+\.png$`).MatchString(n) {
		t.Fatalf("got %q", n)
	}
}
