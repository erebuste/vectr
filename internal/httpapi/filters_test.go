package httpapi_test

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/tagged/vectr/internal/gps"
	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/testutil"
)

// putSettings changes the server settings, starting from the defaults.
func putSettings(t *testing.T, env *testutil.Env, change func(map[string]any)) {
	t.Helper()
	in := defaultServerSettings()
	change(in)
	adminRequest(t, env.Login(t, "admin", "admin-password"), "PUT", env.URL+"/api/admin/settings", settingsBody(t, in), 204)
}

// convertOff keeps GPS tests' JPEGs from being converted to the server's default PNG.
var convertOff = map[string]string{"X-Vectr-Convert": "off"}

func gpsFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "gps", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func storedBytes(t *testing.T, env *testutil.Env, reply map[string]any) []byte {
	t.Helper()
	b, err := os.ReadFile(env.Storage.FilePath(nameOf(t, reply)))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestUploadStripsGPSWhenOn(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) { d.Thumbs = nil })
	putSettings(t, env, func(in map[string]any) { in["stripGps"] = true })
	orig := gpsFixture(t, "gps.jpg")
	want := filepath.Join(t.TempDir(), "want.jpg")
	if err := os.WriteFile(want, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, err := gps.Strip(want); !changed || err != nil {
		t.Fatalf("Strip: %v %v", changed, err)
	}
	wantBytes, _ := os.ReadFile(want)
	for _, name := range []string{"shot.jpg", "shot"} { // by extension, and sniffed
		status, reply := env.Upload(t, env.AdminToken, name, orig, convertOff)
		if status != 200 {
			t.Fatalf("%s: %d %v", name, status, reply)
		}
		if got := storedBytes(t, env, reply); !bytes.Equal(got, wantBytes) {
			t.Fatalf("%s: stored file still has its GPS data", name)
		}
		if f := fileRow(t, env, nameOf(t, reply)); f.Size != int64(len(orig)) {
			t.Fatalf("%s: size %d", name, f.Size)
		}
	}
	assertTmpEmpty(t, env)
}

func TestUploadKeepsGPSWhenOff(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) { d.Thumbs = nil })
	orig := gpsFixture(t, "gps.jpg")
	status, reply := env.Upload(t, env.AdminToken, "shot.jpg", orig, convertOff)
	if status != 200 {
		t.Fatalf("%d %v", status, reply)
	}
	if !bytes.Equal(storedBytes(t, env, reply), orig) {
		t.Fatal("stored file changed")
	}
}

// syncBuffer is a log destination the server's goroutines can write while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// A file GPS removal cannot read is stored as uploaded.
func TestUploadGPSFailureKeepsFile(t *testing.T) {
	var logs syncBuffer
	env := testutil.New(t, func(d *httpapi.Deps) { d.Thumbs = nil; d.Logger = log.New(&logs, "", 0) })
	putSettings(t, env, func(in map[string]any) { in["stripGps"] = true })
	orig := gpsFixture(t, "truncated.jpg")
	status, reply := env.Upload(t, env.AdminToken, "broken.jpg", orig, convertOff)
	if status != 200 {
		t.Fatalf("%d %v", status, reply)
	}
	if !bytes.Equal(storedBytes(t, env, reply), orig) {
		t.Fatal("stored file changed")
	}
	if !strings.Contains(logs.String(), "remove GPS") {
		t.Fatalf("not logged: %q", logs.String())
	}
	assertTmpEmpty(t, env)
}

func TestDisabledExtension(t *testing.T) {
	env := splitEnv(t)
	putSettings(t, env, func(in map[string]any) { in["disabledExt"] = []any{"EXE", ".bat"} })
	for name, ext := range map[string]string{"a.Exe": "exe", "b.BAT": "bat", "c.tar.exe": "exe"} {
		status, reply := env.Upload(t, env.AdminToken, name, []byte("MZ"), nil)
		wantRefusal(t, status, reply, 400, "Files ending in ."+ext+" are not allowed on this server.")
	}
	body, _ := json.Marshal(map[string]any{"filename": "big.EXE", "size": 2})
	status, reply := call(t, env, env.AdminToken, "POST", "/api/uploads", body, nil)
	wantRefusal(t, status, reply, 400, "Files ending in .exe are not allowed on this server.")
	if countFiles(t, env) != 0 {
		t.Fatal("a file was stored")
	}
	assertTmpEmpty(t, env)
	for _, name := range []string{"exe", "a.exe.txt", "notes.bat2"} { // no extension, or another one
		if status, reply := env.Upload(t, env.AdminToken, name, []byte("hi"), nil); status != 200 {
			t.Fatalf("%s: %d %v", name, status, reply)
		}
	}
	startSplit(t, env, env.AdminToken, "big.txt", 2, nil)
}

func TestAssumeMimeOff(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) { d.Thumbs = nil })
	upload := func() string {
		status, reply := env.Upload(t, env.AdminToken, "a.txt", pngBytes, nil)
		if status != 200 {
			t.Fatalf("%d %v", status, reply)
		}
		return fileRow(t, env, nameOf(t, reply)).Kind
	}
	if kind := upload(); kind != "text" {
		t.Fatalf("assume MIME on: kind %q", kind)
	}
	putSettings(t, env, func(in map[string]any) { in["assumeMime"] = false })
	if kind := upload(); kind != "image" {
		t.Fatalf("assume MIME off: kind %q", kind)
	}
	// Off still uses the extension when the content is not recognised.
	status, reply := env.Upload(t, env.AdminToken, "b.mp4", []byte{0, 1, 2, 3}, nil)
	if status != 200 {
		t.Fatalf("%d %v", status, reply)
	}
	if f := fileRow(t, env, nameOf(t, reply)); f.Mime != "video/mp4" {
		t.Fatalf("mime %q", f.Mime)
	}
}
