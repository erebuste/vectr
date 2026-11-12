package vectrimport_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"hash/crc32"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
	"github.com/tagged/vectr/internal/vectrimport"
)

var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")

func userID(t *testing.T, env *testutil.Env, name string) int64 {
	t.Helper()
	u, err := env.Store.UserByName(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

// insert stores body as a file with row nf.
func insert(t *testing.T, env *testutil.Env, nf store.NewFile, body []byte) {
	t.Helper()
	nf.Size = int64(len(body))
	if _, err := env.Store.InsertFile(context.Background(), nf); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(env.Storage.FilePath(nf.Name), body, 0o644); err != nil {
		t.Fatal(err)
	}
}

// exportOf builds the admin's export through the panel route and returns the zip's path.
func exportOf(t *testing.T, env *testutil.Env) string {
	t.Helper()
	c := env.Login(t, "admin", "admin-password")
	res, err := c.Post(env.URL+"/api/exports", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var j store.Job
	if res.StatusCode != http.StatusAccepted || json.NewDecoder(res.Body).Decode(&j) != nil {
		t.Fatalf("start export: %d", res.StatusCode)
	}
	env.Jobs.Wait()
	return env.Storage.ExportPath(j.ID)
}

type entry struct {
	name string
	body []byte
	mode fs.FileMode
	raw  *zip.FileHeader // written with CreateRaw: body is the stored data, sizes as given
}

// makeZip writes entries and then files.json holding meta.
func makeZip(t *testing.T, meta string, entries ...entry) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		var err error
		if e.raw != nil {
			w, err := zw.CreateRaw(e.raw)
			if err == nil {
				_, err = w.Write(e.body)
			}
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		h := &zip.FileHeader{Name: e.name, Method: zip.Store}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(h)
		if err == nil {
			_, err = w.Write(e.body)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	w, err := zw.Create("files.json")
	if err == nil {
		_, err = w.Write([]byte(meta))
	}
	if err == nil {
		err = zw.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "export.zip")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestVectrImportRoundTrip(t *testing.T) {
	ctx := context.Background()
	src := testutil.New(t)
	owner := userID(t, src, "admin")
	created := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	expires := src.Clock.Now().Add(48 * time.Hour)
	hash := "$argon2id$v=19$m=65536,t=1,p=2$c2FsdHNhbHQ$aGFzaGhhc2hoYXNo"
	maxViews := 5
	insert(t, src, store.NewFile{UserID: owner, Name: "locked.txt", OriginalName: "secret notes.txt", Mime: "text/plain",
		Kind: "text", PasswordHash: &hash, MaxViews: &maxViews, Views: 2, KeepName: true, CreatedAt: &created}, []byte("locked"))
	insert(t, src, store.NewFile{UserID: owner, Name: "soon.png", OriginalName: "soon.png", Mime: "image/png",
		Kind: "image", ExpiresAt: &expires, CreatedAt: &created}, pngBytes)
	zipPath := exportOf(t, src)

	dst := testutil.New(t)
	dst.NewUser(t, "restored")
	to := userID(t, dst, "restored")
	settings, err := dst.Store.ServerSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := vectrimport.Import(ctx, zipPath, to, dst.Store, dst.Storage, settings)
	if err != nil {
		t.Fatal(err)
	}
	if want := (vectrimport.Report{Found: 2, Imported: 2, Skipped: []vectrimport.Skip{}}); !reflect.DeepEqual(rep, want) {
		t.Fatalf("report %+v, want %+v", rep, want)
	}
	for _, name := range []string{"locked.txt", "soon.png"} {
		a, err := src.Store.FileByName(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		b, err := dst.Store.FileByName(ctx, name)
		if err != nil {
			t.Fatalf("%s not imported: %v", name, err)
		}
		if b.UserID != to || !b.CreatedAt.Equal(a.CreatedAt) || b.OriginalName != a.OriginalName ||
			b.Size != a.Size || b.Views != a.Views || b.KeepName != a.KeepName ||
			!reflect.DeepEqual(b.PasswordHash, a.PasswordHash) || !reflect.DeepEqual(b.MaxViews, a.MaxViews) ||
			(a.ExpiresAt == nil) != (b.ExpiresAt == nil) || (a.ExpiresAt != nil && !a.ExpiresAt.Equal(*b.ExpiresAt)) {
			t.Errorf("%s: imported %+v, exported %+v", name, b, a)
		}
		got, err := os.ReadFile(dst.Storage.FilePath(name))
		want, _ := os.ReadFile(src.Storage.FilePath(name))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s bytes: %q, want %q (%v)", name, got, want, err)
		}
	}
	if f, _ := dst.Store.FileByName(ctx, "soon.png"); f.ThumbState != "pending" {
		t.Errorf("thumb state %q, want pending for the queue", f.ThumbState)
	}
	if left, _ := os.ReadDir(dst.Storage.TmpDir()); len(left) != 1 { // only uploads/
		t.Errorf("temp folder holds %v", left)
	}
}

func TestVectrImportSkips(t *testing.T) {
	ctx := context.Background()
	env := testutil.New(t)
	other := userID(t, env, "admin")
	env.NewUser(t, "restored")
	to := userID(t, env, "restored")
	insert(t, env, store.NewFile{UserID: other, Name: "taken.txt", Mime: "text/plain", Kind: "text"}, []byte("mine"))
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	meta := `[
		{"name":"ok.txt","originalName":"ok.txt","mime":"text/plain","size":5,"createdAt":"2024-01-01T00:00:00Z"},
		{"name":"taken.txt","originalName":"taken.txt","mime":"text/plain","size":1,"createdAt":"2024-01-01T00:00:00Z"},
		{"name":"big.txt","originalName":"big.txt","mime":"text/plain","size":20,"createdAt":"2024-01-01T00:00:00Z"},
		{"name":"run.exe","originalName":"run.exe","mime":"application/octet-stream","size":2,"createdAt":"2024-01-01T00:00:00Z"},
		{"name":"old.txt","originalName":"old.txt","mime":"text/plain","size":1,"createdAt":"2024-01-01T00:00:00Z","expiresAt":"` + past + `"},
		{"name":"seen.txt","originalName":"seen.txt","mime":"text/plain","size":1,"createdAt":"2024-01-01T00:00:00Z","maxViews":2,"views":2},
		{"name":"../evil.txt","originalName":"evil.txt","mime":"text/plain","size":1,"createdAt":"2024-01-01T00:00:00Z"},
		{"name":"link.txt","originalName":"link.txt","mime":"text/plain","size":1,"createdAt":"2024-01-01T00:00:00Z"},
		{"name":"dup.txt","originalName":"dup.txt","mime":"text/plain","size":1,"createdAt":"2024-01-01T00:00:00Z"},
		{"name":"gone.txt","originalName":"gone.txt","mime":"text/plain","size":1,"createdAt":"2024-01-01T00:00:00Z"},
		{"name":"lost.txt","originalName":"lost.txt","mime":"text/plain","size":1,"createdAt":"2024-01-01T00:00:00Z","missing":true},
		{"name":"bomb.txt","originalName":"bomb.txt","mime":"text/plain","size":5,"createdAt":"2024-01-01T00:00:00Z"}
	]`
	// bomb.txt says it holds 5 bytes but holds 1 MB.
	bomb := bytes.Repeat([]byte{'0'}, 1<<20)
	zipPath := makeZip(t, meta,
		entry{name: "files/ok.txt", body: []byte("hello")},
		entry{name: "files/taken.txt", body: []byte("x")},
		entry{name: "files/big.txt", body: bytes.Repeat([]byte("b"), 20)},
		entry{name: "files/run.exe", body: []byte("MZ")},
		entry{name: "files/old.txt", body: []byte("o")},
		entry{name: "files/seen.txt", body: []byte("s")},
		entry{name: "files/../evil.txt", body: []byte("e")},
		entry{name: "files/link.txt", body: []byte("/etc/passwd"), mode: fs.ModeSymlink | 0o777},
		entry{name: "files/dup.txt", body: []byte("1")},
		entry{name: "files/dup.txt", body: []byte("2")},
		entry{name: "files/bomb.txt", body: bomb, raw: &zip.FileHeader{Name: "files/bomb.txt", Method: zip.Store,
			CRC32: crc32.ChecksumIEEE(bomb), CompressedSize64: uint64(len(bomb)), UncompressedSize64: 5}},
	)
	settings := store.ServerSettings{MaxUploadBytes: 10, DisabledExt: []string{"exe"}, AssumeMime: true}
	rep, err := vectrimport.Import(ctx, zipPath, to, env.Store, env.Storage, settings)
	if err != nil {
		t.Fatal(err)
	}
	want := vectrimport.Report{Found: 12, Imported: 1, Skipped: []vectrimport.Skip{
		{Name: "taken.txt", Reason: "name is already taken"},
		{Name: "big.txt", Reason: "larger than the upload limit"},
		{Name: "run.exe", Reason: "Files ending in .exe are not allowed on this server."},
		{Name: "old.txt", Reason: "already expired"},
		{Name: "seen.txt", Reason: "view limit already reached"},
		{Name: "../evil.txt", Reason: "name is not safe as a file name"},
		{Name: "link.txt", Reason: "not a regular file"},
		{Name: "dup.txt", Reason: "the zip holds this name more than once"},
		{Name: "gone.txt", Reason: "missing from the export"},
		{Name: "lost.txt", Reason: "missing from the export"},
		{Name: "bomb.txt", Reason: "damaged in the zip"},
	}}
	if !reflect.DeepEqual(rep, want) {
		t.Fatalf("report\n%+v\nwant\n%+v", rep, want)
	}
	if f, err := env.Store.FileByName(ctx, "ok.txt"); err != nil || f.UserID != to {
		t.Fatalf("ok.txt: %+v %v", f, err)
	}
	if b, _ := os.ReadFile(env.Storage.FilePath("taken.txt")); string(b) != "mine" {
		t.Errorf("taken.txt overwritten: %q", b)
	}
	var n int
	if err := env.Store.Pool.QueryRow(ctx, "SELECT count(*) FROM files").Scan(&n); err != nil || n != 2 {
		t.Errorf("%d files, want 2 (%v)", n, err)
	}
	if left, _ := os.ReadDir(env.Storage.TmpDir()); len(left) != 1 {
		t.Errorf("temp folder holds %v", left)
	}
}

func TestVectrImportOldZipNoProtections(t *testing.T) {
	ctx := context.Background()
	env := testutil.New(t)
	to := userID(t, env, "admin")
	zipPath := makeZip(t, `[{"name":"old.txt","originalName":"o.txt","mime":"text/plain","size":3,"createdAt":"2023-05-06T07:08:09Z","application":"ShareX"}]`,
		entry{name: "files/old.txt", body: []byte("old")})
	settings, err := env.Store.ServerSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := vectrimport.Import(ctx, zipPath, to, env.Store, env.Storage, settings)
	if err != nil || rep.Imported != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	f, err := env.Store.FileByName(ctx, "old.txt")
	if err != nil {
		t.Fatal(err)
	}
	if f.PasswordHash != nil || f.ExpiresAt != nil || f.MaxViews != nil || f.Views != 0 || f.KeepName ||
		!f.CreatedAt.Equal(time.Date(2023, 5, 6, 7, 8, 9, 0, time.UTC)) || f.OriginalName != "o.txt" ||
		f.Application == nil || *f.Application != "ShareX" || f.Size != 3 {
		t.Fatalf("row %+v", f)
	}
}

func TestVectrImportNotAZip(t *testing.T) {
	env := testutil.New(t)
	path := filepath.Join(t.TempDir(), "x.zip")
	os.WriteFile(path, []byte("not a zip"), 0o600)
	_, err := vectrimport.Import(context.Background(), path, userID(t, env, "admin"), env.Store, env.Storage,
		store.ServerSettings{MaxUploadBytes: 10})
	if err == nil || err.Error() != "This is not a Vectr export zip." {
		t.Fatalf("err %v", err)
	}
}
