package vectrimport_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/jobs"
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

// makeZip writes entries and then files.json holding meta (none when meta is "").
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
	if meta != "" {
		w, err := zw.Create("files.json")
		if err == nil {
			_, err = w.Write([]byte(meta))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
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
	hash, err := httpapi.HashPassword("locked-password")
	if err != nil {
		t.Fatal(err)
	}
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
	rep, err := vectrimport.Import(ctx, zipPath, to, dst.Store, dst.Storage, settings, noLimit)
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
	rep, err := vectrimport.Import(ctx, zipPath, to, env.Store, env.Storage, settings, noLimit)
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
	rep, err := vectrimport.Import(ctx, zipPath, to, env.Store, env.Storage, settings, noLimit)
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
		store.ServerSettings{MaxUploadBytes: 10}, noLimit)
	if err == nil || err.Error() != "This is not a Vectr export zip." {
		t.Fatalf("err %v", err)
	}
}

func importErr(t *testing.T, zipPath string) error {
	t.Helper()
	env := testutil.New(t)
	rep, err := vectrimport.Import(context.Background(), zipPath, userID(t, env, "admin"), env.Store, env.Storage,
		store.ServerSettings{MaxUploadBytes: 1 << 20}, noLimit)
	var safe jobs.SafeError
	if err == nil || !errors.As(err, &safe) {
		t.Fatalf("found %d, imported %d, err %v: want a user-facing error", rep.Found, rep.Imported, err)
	}
	return err
}

// A hash with costly parameters would cost the server that much on every password attempt.
func TestVectrImportRefusesCostlyHash(t *testing.T) {
	ctx := context.Background()
	env := testutil.New(t)
	meta := `[{"name":"a.txt","originalName":"a.txt","size":1,"createdAt":"2024-01-01T00:00:00Z",
		"passwordHash":"$argon2id$v=19$m=4194304,t=1,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g"},
		{"name":"b.txt","originalName":"b.txt","size":1,"createdAt":"2024-01-01T00:00:00Z","passwordHash":"plain"}]`
	zipPath := makeZip(t, meta, entry{name: "files/a.txt", body: []byte("a")}, entry{name: "files/b.txt", body: []byte("b")})
	rep, err := vectrimport.Import(ctx, zipPath, userID(t, env, "admin"), env.Store, env.Storage, store.ServerSettings{MaxUploadBytes: 10}, noLimit)
	want := vectrimport.Report{Found: 2, Skipped: []vectrimport.Skip{
		{Name: "a.txt", Reason: "password in a form Vectr cannot check"},
		{Name: "b.txt", Reason: "password in a form Vectr cannot check"}}}
	if err != nil || !reflect.DeepEqual(rep, want) {
		t.Fatalf("report %+v, %v", rep, err)
	}
	if _, err := env.Store.FileByName(ctx, "a.txt"); err == nil {
		t.Fatal("a.txt imported")
	}
}

func TestVectrImportTooManyEntries(t *testing.T) {
	entries := make([]entry, 100_001)
	for i := range entries {
		entries[i] = entry{name: fmt.Sprintf("files/%d", i)}
	}
	if err := importErr(t, makeZip(t, `[]`, entries...)); err.Error() != "The zip holds too many files (the limit is 100000)." {
		t.Fatal(err)
	}
}

func TestVectrImportTooManyRecords(t *testing.T) {
	meta := "[" + strings.Repeat(`{"name":"x"},`, 100_000) + `{"name":"x"}]`
	if err := importErr(t, makeZip(t, meta)); err.Error() != "files.json lists too many files (the limit is 100000)." {
		t.Fatal(err)
	}
}

func TestVectrImportReportCapped(t *testing.T) {
	env := testutil.New(t)
	meta := "[" + strings.Repeat(`{"name":"x","missing":true},`, 1000) + `{"name":"x","missing":true}]`
	rep, err := vectrimport.Import(context.Background(), makeZip(t, meta), userID(t, env, "admin"), env.Store, env.Storage,
		store.ServerSettings{MaxUploadBytes: 10}, noLimit)
	if err != nil || rep.Found != 1001 || len(rep.Skipped) != 1000 || rep.Unlisted != 1 || rep.Note != "Only the first 1000 skipped files are listed." {
		t.Fatalf("found %d, listed %d, unlisted %d, note %q, %v", rep.Found, len(rep.Skipped), rep.Unlisted, rep.Note, err)
	}
}

func TestVectrImportBadMetadata(t *testing.T) {
	cases := map[string]string{
		"open":     `[`,
		"unclosed": `[{"name":"a.txt","missing":true}`,
		"trailing": `[] []`,
		"garbage":  `[]x`,
		"object":   `{}`,
	}
	for name, meta := range cases {
		t.Run(name, func(t *testing.T) {
			if err := importErr(t, makeZip(t, meta)); err.Error() != "files.json in the zip is not valid." {
				t.Fatal(err)
			}
		})
	}
	t.Run("damaged", func(t *testing.T) {
		body := []byte(`[]`)
		path := makeZip(t, "", entry{body: body, raw: &zip.FileHeader{Name: "files.json", Method: zip.Store,
			CRC32: 1, CompressedSize64: 2, UncompressedSize64: 2}})
		if err := importErr(t, path); err.Error() != "files.json in the zip is damaged." {
			t.Fatal(err)
		}
	})
	t.Run("over the cap", func(t *testing.T) {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		w, _ := zw.Create("files.json")
		w.Write([]byte("["))
		spaces := bytes.Repeat([]byte(" "), 1<<20)
		for range 65 {
			w.Write(spaces)
		}
		w.Write([]byte("]"))
		zw.Close()
		path := filepath.Join(t.TempDir(), "big.zip")
		os.WriteFile(path, buf.Bytes(), 0o600)
		if err := importErr(t, path); err.Error() != "files.json is larger than the limit of 64 MiB." {
			t.Fatal(err)
		}
	})
}

// zip64Directory is an empty zip whose ZIP64 end record declares entries and a directory of
// dirSize bytes, without the directory: only reading the end records can refuse it.
func zip64Directory(t *testing.T, entries, dirSize uint64) string {
	t.Helper()
	le := binary.LittleEndian
	rec := make([]byte, 56)
	copy(rec, "PK\x06\x06")
	le.PutUint64(rec[4:], 44)
	le.PutUint16(rec[12:], 45)
	le.PutUint16(rec[14:], 45)
	le.PutUint64(rec[24:], entries)
	le.PutUint64(rec[32:], entries)
	le.PutUint64(rec[40:], dirSize)
	loc := make([]byte, 20)
	copy(loc, "PK\x06\x07")
	le.PutUint64(loc[8:], 0)
	le.PutUint32(loc[16:], 1)
	end := make([]byte, 22)
	copy(end, "PK\x05\x06")
	le.PutUint16(end[8:], 0xffff)
	le.PutUint16(end[10:], 0xffff)
	le.PutUint32(end[12:], 0xffffffff)
	le.PutUint32(end[16:], 0xffffffff)
	path := filepath.Join(t.TempDir(), "zip64.zip")
	if err := os.WriteFile(path, slices.Concat(rec, loc, end), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// zip.OpenReader would refuse these as malformed ("not a Vectr export zip") after allocating the
// declared entries; the count must be refused before it runs.
func TestVectrImportDirectoryCheckedBeforeOpening(t *testing.T) {
	for name, path := range map[string]string{
		"entries":   zip64Directory(t, 5_000_000, 0),
		"directory": zip64Directory(t, 10, 1<<30),
	} {
		t.Run(name, func(t *testing.T) {
			if err := importErr(t, path); err.Error() != "The zip holds too many files (the limit is 100000)." {
				t.Fatal(err)
			}
		})
	}
}

// archive/zip reads directory headers until a non-header, whatever the end record declares (it
// compares only the count modulo 65536). 131072 headers declared as 0 entries and 0 bytes must be
// counted for real and refused before zip.NewReader allocates them.
func TestVectrImportCountsRealDirectoryHeaders(t *testing.T) {
	defer func(orig func(io.ReaderAt, int64) (*zip.Reader, error)) { *vectrimport.NewZipReader = orig }(*vectrimport.NewZipReader)
	*vectrimport.NewZipReader = func(io.ReaderAt, int64) (*zip.Reader, error) {
		t.Error("zip.NewReader ran")
		return nil, zip.ErrFormat
	}
	le := binary.LittleEndian
	const n = 131072
	dir := make([]byte, 0, n*47+22)
	h := make([]byte, 47)
	le.PutUint32(h, 0x02014b50)
	le.PutUint16(h[28:], 1) // a 1-byte name
	h[46] = 'x'
	for range n {
		dir = append(dir, h...)
	}
	end := make([]byte, 22)
	copy(end, "PK\x05\x06")
	le.PutUint32(end[16:], 0) // directory at offset 0, declared 0 entries of 0 bytes
	path := filepath.Join(t.TempDir(), "many.zip")
	if err := os.WriteFile(path, append(dir, end...), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := importErr(t, path); err.Error() != "The zip holds too many files (the limit is 100000)." {
		t.Fatal(err)
	}
}

// The reviewer's bypass: at offset 0 a header that frames correctly but whose ZIP64 extra is
// malformed, then padding; the real directory starts at 64. The end record says 0 entries at
// offset 0 with the real directory length, so archive/zip rejects the header at 0 and falls back
// to base 64, where it reads all 131072 headers. Both starts must be bounded.
func TestVectrImportBoundsBothDirectoryStarts(t *testing.T) {
	defer func(orig func(io.ReaderAt, int64) (*zip.Reader, error)) { *vectrimport.NewZipReader = orig }(*vectrimport.NewZipReader)
	*vectrimport.NewZipReader = func(io.ReaderAt, int64) (*zip.Reader, error) {
		t.Error("zip.NewReader ran")
		return nil, zip.ErrFormat
	}
	le := binary.LittleEndian
	prefix := make([]byte, 64)
	le.PutUint32(prefix, 0x02014b50)
	le.PutUint32(prefix[24:], 0xffffffff) // uncompressed size in the ZIP64 extra...
	le.PutUint16(prefix[30:], 4)          // ...which is empty: tag 1, size 0
	le.PutUint16(prefix[46:], 1)
	const n = 131072
	dir := make([]byte, 0, n*47)
	h := make([]byte, 47)
	le.PutUint32(h, 0x02014b50)
	le.PutUint16(h[28:], 1)
	h[46] = 'x'
	for range n {
		dir = append(dir, h...)
	}
	end := make([]byte, 22)
	copy(end, "PK\x05\x06")
	le.PutUint32(end[12:], uint32(len(dir)))
	path := filepath.Join(t.TempDir(), "prefixed.zip")
	if err := os.WriteFile(path, slices.Concat(prefix, dir, end), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := importErr(t, path); err.Error() != "The zip holds too many files (the limit is 100000)." {
		t.Fatal(err)
	}
}

const noLimit = 1 << 62

// Each file fits the upload limit, but together they decompress past the free space: the import
// stops before writing more than it was given room for.
func TestVectrImportStopsAtFreeSpace(t *testing.T) {
	ctx := context.Background()
	env := testutil.New(t)
	meta := `[{"name":"a.bin","originalName":"a.bin","size":1000,"createdAt":"2024-01-01T00:00:00Z"},
		{"name":"b.bin","originalName":"b.bin","size":1000,"createdAt":"2024-01-01T00:00:00Z"}]`
	zeros := make([]byte, 1000)
	zipPath := makeZip(t, meta, entry{name: "files/a.bin", body: zeros}, entry{name: "files/b.bin", body: zeros})
	rep, err := vectrimport.Import(ctx, zipPath, userID(t, env, "admin"), env.Store, env.Storage,
		store.ServerSettings{MaxUploadBytes: 1 << 20}, 1500)
	var safe jobs.SafeError
	if !errors.As(err, &safe) || safe.Error() != "There isn't enough free disk space to finish this import." {
		t.Fatalf("err %v", err)
	}
	if rep.Imported != 1 {
		t.Fatalf("imported %d, want 1", rep.Imported)
	}
	if _, err := env.Store.FileByName(ctx, "b.bin"); err == nil {
		t.Fatal("b.bin imported past the free space")
	}
}
